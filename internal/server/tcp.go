package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"acserver/internal/protocol"
)

type tcpMessage struct {
	client  *TCPClient
	payload []byte
}

// ServeTCP accepts framed ACP connections until the context is cancelled.
func (s *Server) ServeTCP(ctx context.Context, listener net.Listener) error {
	s.startTCPQueue(ctx)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-done:
		}
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.serveTCPConn(conn)
	}
}

// startTCPQueue starts the single reader-side dispatcher used by TCP listeners.
// Connection goroutines only frame packets and signal EOF; message handling and
// car detachment are serialized here, as in the original receive/Step loop.
func (s *Server) startTCPQueue(ctx context.Context) {
	s.mu.Lock()
	if s.tcpEvents == nil {
		s.tcpEvents = make(chan tcpMessage, 2000)
	}
	s.tcpQueueEnabled = true
	if s.centralLoop || s.tcpLoopRunning {
		s.mu.Unlock()
		return
	}
	s.tcpQueueDone = make(chan struct{})
	done := s.tcpQueueDone
	s.tcpLoopRunning = true
	s.mu.Unlock()
	go s.runTCPQueue(ctx, done)
}

func (s *Server) isTCPQueueEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tcpQueueEnabled
}

func (s *Server) isCentralLoop() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.centralLoop
}

func (s *Server) runTCPQueue(ctx context.Context, done chan struct{}) {
	defer func() {
		close(done)
		s.mu.Lock()
		s.tcpLoopRunning = false
		s.tcpQueueEnabled = false
		s.mu.Unlock()
	}()

	events := s.tcpEvents
	timer := time.NewTimer(time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case message := <-events:
			s.handleTCPQueueMessage(message)
			s.drainTCPQueue(events)
			s.stepCarConnections()
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(time.Millisecond)
		case <-timer.C:
			s.stepCarConnections()
			timer.Reset(time.Millisecond)
		}
	}
}

func (s *Server) drainTCPQueue(events <-chan tcpMessage) {
	for {
		select {
		case message := <-events:
			s.handleTCPQueueMessage(message)
		default:
			return
		}
	}
}

func (s *Server) handleTCPQueueMessage(message tcpMessage) {
	if message.client == nil {
		return
	}
	if err := s.HandleTCPMessage(message.client, message.payload); err != nil {
		if errors.Is(err, ErrConnectionRejected) || errors.Is(err, ErrAuthenticationDenied) {
			if message.client.Close != nil {
				_ = message.client.Close()
			}
			s.signalTCPClose(message.client)
			return
		}
		operation := "tcp message"
		if len(message.payload) > 0 {
			operation = fmt.Sprintf("tcp message from %s id 0x%02X len %d", message.client.RemoteAddr, message.payload[0], len(message.payload))
		}
		s.logError(operation, err)
	}
}

func (s *Server) enqueueTCPMessage(client *TCPClient, payload []byte) {
	s.mu.RLock()
	events := s.tcpEvents
	done := s.tcpQueueDone
	enabled := s.tcpQueueEnabled
	s.mu.RUnlock()
	if !enabled || events == nil {
		return
	}
	message := tcpMessage{client: client, payload: append([]byte(nil), payload...)}
	select {
	case events <- message:
	case <-done:
	}
}

func (s *Server) signalTCPClose(client *TCPClient) {
	if client == nil || client.closeChan == nil {
		return
	}
	select {
	case client.closeChan <- true:
	default:
	}
}

// stepCarConnections consumes per-connection EOF signals. A new connection may
// already have replaced the car connection; in that case only the stale client
// is removed and the replacement car connection is preserved.
func (s *Server) stepCarConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range s.sortedCarKeysLocked() {
		car := s.cars[key]
		if car == nil || car.Conn == nil || car.Conn.closeChan == nil {
			continue
		}
		select {
		case <-car.Conn.closeChan:
			s.removeClosedClientLocked(car.Conn)
		default:
		}
	}
	for client := range s.clients {
		if client.closeChan == nil {
			continue
		}
		select {
		case <-client.closeChan:
			s.removeClosedClientLocked(client)
		default:
		}
	}
}

func (s *Server) removeClosedClientLocked(client *TCPClient) {
	if client == nil {
		return
	}
	delete(s.clients, client)
	delete(s.initialStateSent, client)
	if client.Car != nil && client.Car.Conn == client {
		client.Car.Conn = nil
		client.Car.Connected = false
	}
}

func (s *Server) newTCPClient(conn net.Conn) *TCPClient {
	queued := s.isTCPQueueEnabled()
	return &TCPClient{
		RemoteAddr:   conn.RemoteAddr().String(),
		queueTCP:     queued,
		closeChan:    make(chan bool, 1),
		lastPingTime: s.millisecondsAt(s.currentTime()),
	}
}

func (s *Server) serveTCPConn(conn net.Conn) {
	client := s.newTCPClient(conn)
	queued := client.queueTCP
	client.Send = func(payload []byte) error {
		frame, err := protocol.MarshalTCPFrame(payload)
		if err != nil {
			return err
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return writeFull(conn, frame)
	}
	client.Close = func() error { return conn.Close() }
	s.RegisterClient(client)
	if !queued {
		defer func() {
			s.UnregisterClient(client)
			_ = conn.Close()
		}()
	}
	for {
		payload, err := protocol.ReadTCPFrame(conn)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.logError("tcp read", err)
			}
			if queued {
				_ = conn.Close()
				s.signalTCPClose(client)
			}
			return
		}
		if queued {
			s.enqueueTCPMessage(client, payload)
			continue
		}
		if err := s.HandleTCPMessage(client, payload); err != nil {
			if errors.Is(err, ErrConnectionRejected) || errors.Is(err, ErrAuthenticationDenied) {
				return
			}
			operation := "tcp message"
			if len(payload) > 0 {
				operation = fmt.Sprintf("tcp message from %s id 0x%02X len %d", conn.RemoteAddr(), payload[0], len(payload))
			}
			s.logError(operation, err)
		}
	}
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func (s *Server) logError(operation string, err error) {
	s.mu.RLock()
	logger := s.logger
	s.mu.RUnlock()
	if logger != nil {
		logger.Printf("%s: %v", operation, err)
	}
}
