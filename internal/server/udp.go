package server

import (
	"context"
	"errors"
	"fmt"
	"net"

	"acserver/internal/protocol"
)

// ServeUDP receives one ACP datagram per read and writes optional responses.
func (s *Server) ServeUDP(ctx context.Context, conn *net.UDPConn) error {
	s.SetUDPSender(func(addr *net.UDPAddr, packet []byte) error {
		_, err := conn.WriteToUDP(packet, addr)
		return err
	})
	defer s.SetUDPSender(nil)
	go s.runPing(ctx)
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
