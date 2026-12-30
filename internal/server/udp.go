package server

import (
	"context"
	"errors"
	"fmt"
	"net"

	"acserver/internal/protocol"
)

type udpMessage struct {
	addr    *net.UDPAddr
	payload []byte
}

// ServeUDP receives one ACP datagram per read and writes optional responses.
func (s *Server) ServeUDP(ctx context.Context, conn *net.UDPConn) error {
	s.SetUDPSender(func(addr *net.UDPAddr, packet []byte) error {
		_, err := conn.WriteToUDP(packet, addr)
		return err
	})
	defer s.SetUDPSender(nil)
	if s.isCentralLoop() {
		return s.serveUDPQueued(ctx, conn)
	}
	go s.runPing(ctx)
	return s.serveUDPDirect(ctx, conn)
}

func (s *Server) serveUDPDirect(ctx context.Context, conn *net.UDPConn) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	buffer := make([]byte, protocol.MaxPacketSize)
	for {
		n, addr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		responses, err := s.HandleUDPPacket(addr, buffer[:n])
		if err != nil {
			operation := "udp message"
			if n > 0 {
				operation = fmt.Sprintf("udp message from %s id 0x%02X len %d", addr, buffer[0], n)
			}
			s.logError(operation, err)
			continue
		}
		for _, response := range responses {
			if _, err := conn.WriteToUDP(response, addr); err != nil {
				s.logError("udp response", err)
			}
		}
	}
}

// serveUDPQueued only reads and frames datagrams in central-loop mode. The
// server loop consumes them in the same order as the original receive step.
func (s *Server) serveUDPQueued(ctx context.Context, conn *net.UDPConn) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	buffer := make([]byte, protocol.MaxPacketSize)
	for {
		n, addr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.enqueueUDPMessage(addr, buffer[:n])
	}
}

func (s *Server) enqueueUDPMessage(addr *net.UDPAddr, payload []byte) {
	s.mu.RLock()
	events := s.udpEvents
	done := s.udpQueueDone
	central := s.centralLoop
	s.mu.RUnlock()
	if !central || events == nil {
		return
	}
	message := udpMessage{addr: cloneUDPAddr(addr), payload: append([]byte(nil), payload...)}
	select {
	case events <- message:
	case <-done:
	}
}

func cloneUDPAddr(addr *net.UDPAddr) *net.UDPAddr {
	if addr == nil {
		return nil
	}
	clone := *addr
	clone.IP = append(net.IP(nil), addr.IP...)
	return &clone
}

func (s *Server) sendUDPResponse(addr *net.UDPAddr, packet []byte) {
	s.mu.RLock()
	sender := s.udpSender
	s.mu.RUnlock()
	if sender == nil {
		return
	}
	if err := sender(addr, packet); err != nil {
		s.logError("udp response", err)
	}
}
