package server

import (
	"context"
	"fmt"
	"net"
	"time"
)

// EnableCentralLoop switches the network readers to queued mode. It must be
// called before starting the TCP, UDP, and plugin listeners.
func (s *Server) EnableCentralLoop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.centralLoop {
		return
	}
	s.centralLoop = true
	if s.tcpEvents == nil {
		s.tcpEvents = make(chan tcpMessage, 2000)
	}
	s.tcpQueueDone = make(chan struct{})
	s.tcpQueueEnabled = true
	s.udpEvents = make(chan udpMessage, 2000)
	s.udpQueueDone = make(chan struct{})
	s.pluginEvents = make(chan pluginMessage, 2000)
	s.pluginQueueDone = make(chan struct{})
}

// RunServerLoop is the single deterministic server step used by the
// executable. Listener goroutines only read and enqueue network messages.
func (s *Server) RunServerLoop(ctx context.Context) {
	s.EnableCentralLoop()
	s.mu.Lock()
	if s.loopRunning || s.tcpLoopRunning {
		s.mu.Unlock()
		return
	}
	s.loopRunning = true
	tcpEvents := s.tcpEvents
	udpEvents := s.udpEvents
	pluginEvents := s.pluginEvents
	s.mu.Unlock()
	defer s.finishCentralLoop()

	s.runServerLoopStep(s.currentTime(), s.pluginEvents)
	timer := time.NewTimer(s.serverLoopInterval())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		// The original receive step drains UDP first, then TCP, before the
		// session and car steps. Plugin requests are handled after race-start.
		s.drainNetworkQueues(udpEvents, tcpEvents)
		s.runServerLoopStep(s.currentTime(), pluginEvents)
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(s.serverLoopInterval())
	}
}

func (s *Server) finishCentralLoop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loopRunning = false
	s.centralLoop = false
	s.tcpQueueEnabled = false
	for _, done := range []chan struct{}{s.tcpQueueDone, s.udpQueueDone, s.pluginQueueDone} {
		if done != nil {
			close(done)
		}
	}
	s.tcpQueueDone = nil
	s.udpQueueDone = nil
	s.pluginQueueDone = nil
}

func (s *Server) serverLoopInterval() time.Duration {
	if s.ConnectedCarCount() == 0 {
		return 50 * time.Millisecond
	}
	interval := time.Duration(s.Config().SleepTime) * time.Millisecond
	if interval <= 0 {
		return time.Millisecond
	}
	return interval
}

// runServerLoopStep is the original main-loop order after packet reception.
func (s *Server) runServerLoopStep(now time.Time, pluginEvents <-chan pluginMessage) {
	s.sessionStep(now)
	s.stepCarConnections()
	s.sendDuePingsAt(now)
	s.stepSunAngle(now)
	s.broadcastRaceStart(now)
	if s.hasPluginSender() {
		s.drainPluginQueue(pluginEvents)
	}
	s.stepPluginUpdates(now)
	s.StepVote()
}

func (s *Server) drainNetworkQueues(udpEvents <-chan udpMessage, tcpEvents <-chan tcpMessage) {
	s.drainUDPQueue(udpEvents)
	s.drainTCPQueue(tcpEvents)
}

func (s *Server) hasPluginSender() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pluginSender != nil
}

func (s *Server) drainUDPQueue(events <-chan udpMessage) {
	for {
		select {
		case message := <-events:
			s.handleUDPQueueMessage(message)
		default:
			return
		}
	}
}

func (s *Server) handleUDPQueueMessage(message udpMessage) {
	responses, err := s.HandleUDPPacket(message.addr, message.payload)
	if err != nil {
		operation := "udp message"
		if len(message.payload) > 0 && message.addr != nil {
			operation = fmt.Sprintf("udp message from %s id 0x%02X len %d", message.addr, message.payload[0], len(message.payload))
		}
		s.logError(operation, err)
		return
	}
	for _, response := range responses {
		s.sendUDPResponse(message.addr, response)
	}
}

func (s *Server) drainPluginQueue(events <-chan pluginMessage) {
	for {
		select {
		case message := <-events:
			s.handlePluginQueueMessage(message)
		default:
			return
		}
	}
}

func (s *Server) handlePluginQueueMessage(message pluginMessage) {
	if err := s.pluginSourceAllowed(message.addr); err != nil {
		s.logError("plugin source", err)
		return
	}
	responses, err := s.HandlePluginUDPPacket(message.addr, message.payload)
	if err != nil {
		s.logError("plugin message", err)
		s.mu.RLock()
		sender := s.pluginSender
		s.mu.RUnlock()
		s.sendPluginErrorResponseTo(sender, message.addr, err)
		return
	}
	for _, response := range responses {
		s.sendPluginResponse(message.addr, response)
	}
}

func (s *Server) sendPluginResponse(addr *net.UDPAddr, packet []byte) {
	s.mu.RLock()
	sender := s.pluginSender
	s.mu.RUnlock()
	if sender == nil {
		return
	}
	if err := sender(addr, packet); err != nil {
		s.logError("plugin response", err)
	}
}
