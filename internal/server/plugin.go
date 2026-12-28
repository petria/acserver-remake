package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"acserver/internal/protocol"
)

var (
	ErrPluginNotConfigured = errors.New("server: UDP plugin is not configured")
	ErrPluginSource        = errors.New("server: UDP plugin source does not match configuration")
)

const PluginProtocolVersion byte = 0x04

func (s *Server) pluginSourceAllowed(addr *net.UDPAddr) error {
	cfg := s.Config()
	if cfg.UDPPluginAddress == "" {
		return ErrPluginNotConfigured
	}
	expected, err := net.ResolveUDPAddr("udp", cfg.UDPPluginAddress)
	if err != nil {
		return fmt.Errorf("server: invalid UDP plugin address: %w", err)
	}
	if expected.Port != addr.Port || !expected.IP.Equal(addr.IP) {
		return ErrPluginSource
	}
	return nil
}

// HandlePluginUDPPacket handles the recovered plugin control messages.
func (s *Server) HandlePluginUDPPacket(addr *net.UDPAddr, data []byte) ([][]byte, error) {
	if err := s.pluginSourceAllowed(addr); err != nil {
		return nil, err
	}
	packet, err := protocol.NewPacket(data)
	if err != nil {
		return nil, err
	}
	switch packet.ID {
	case 0x38:
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		response, err := protocol.MarshalUDPPacket(0x38, []byte{PluginProtocolVersion})
		if err != nil {
			return nil, err
		}
		return [][]byte{response}, nil
	case 0xC8:
		interval, err := packet.Reader.ReadUint16()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.realtimeInterval = interval
		s.mu.Unlock()
		return nil, nil
	case 0xCC:
		index, err := packet.Reader.ReadInt16()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		return nil, s.SetSessionIndex(index)
	case 0xCF:
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		s.NextSession()
		return nil, nil
	case 0xD0:
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		s.RestartSession()
		return nil, nil
	case 0xCB:
		text, err := packet.Reader.ReadStringW()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		message, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0xFF, Text: text})
		if err != nil {
			return nil, err
		}
		s.broadcastTCP(message, nil)
		return nil, nil
	case 0xD1:
		text, err := packet.Reader.ReadStringW()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		return nil, s.onPluginAdminCommand(text)
	case 0xC9, 0xCA, 0xCD, 0xCE:
		return nil, ErrPartialMessage
	default:
		return nil, fmt.Errorf("%w: plugin 0x%02X", ErrUnknownMessage, packet.ID)
	}
}

func (s *Server) RealtimeInterval() uint16 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.realtimeInterval
}

func (s *Server) NextSession() {
	s.mu.Lock()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		return
	}
	s.currentSession = (s.currentSession + 1) % len(s.sessions)
	s.sessionStarted = time.Now()
	for _, car := range s.cars {
		car.Ready = false
	}
	s.mu.Unlock()
	s.broadcastCurrentSession()
}

func (s *Server) RestartSession() {
	s.mu.Lock()
	s.sessionStarted = time.Now()
	for _, car := range s.cars {
		car.Ready = false
		car.BestLap = 0
		car.BestLapCuts = 0
		car.BestLapFlag = 0
		car.HasLap = false
	}
	s.mu.Unlock()
	s.broadcastCurrentSession()
}

func (s *Server) SetSessionIndex(index int16) error {
	s.mu.Lock()
	if index == -1 {
		s.mu.Unlock()
		return nil
	}
	if index < 0 || int(index) >= len(s.sessions) {
		s.mu.Unlock()
		return fmt.Errorf("server: session index %d is out of range", index)
	}
	s.currentSession = int(index)
	s.sessionStarted = time.Now()
	for _, car := range s.cars {
		car.Ready = false
	}
	s.mu.Unlock()
	s.broadcastCurrentSession()
	return nil
}

// ServePluginUDP listens for plugin datagrams when a plugin address is configured.
func (s *Server) ServePluginUDP(ctx context.Context, conn *net.UDPConn) error {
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
		responses, err := s.HandlePluginUDPPacket(addr, buffer[:n])
		if err != nil {
			s.logError("plugin message", err)
			continue
		}
		for _, response := range responses {
			if _, err := conn.WriteToUDP(response, addr); err != nil {
				s.logError("plugin response", err)
			}
		}
	}
}
