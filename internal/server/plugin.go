package server

import (
	"context"
	"errors"
	"fmt"
	"net"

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
		return s.pluginSessionInfoResponses(index)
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
		return s.pluginAdminCommandResponses(text)
	case 0xC9:
		carID, err := packet.Reader.ReadByte()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		response, err := s.pluginCarInfoResponse(carID)
		if err != nil {
			return nil, err
		}
		return [][]byte{response}, nil
	case 0xCA:
		carID, err := packet.Reader.ReadByte()
		if err != nil {
			return nil, err
		}
		text, err := packet.Reader.ReadStringW()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		return nil, s.sendPluginChatToCar(carID, text)
	case 0xCD:
		index, err := packet.Reader.ReadByte()
		if err != nil {
			return nil, err
		}
		name, err := packet.Reader.ReadStringW()
		if err != nil {
			return nil, err
		}
		sessionType, err := packet.Reader.ReadByte()
		if err != nil {
			return nil, err
		}
		laps, err := packet.Reader.ReadUint32()
		if err != nil {
			return nil, err
		}
		timeValue, err := packet.Reader.ReadUint32()
		if err != nil {
			return nil, err
		}
		waitSeconds, err := packet.Reader.ReadUint32()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		return s.setPluginSessionInfo(index, name, sessionType, laps, timeValue, waitSeconds)
	case 0xCE:
		carID, err := packet.Reader.ReadByte()
		if err != nil {
			return nil, err
		}
		if err := packet.Finish(); err != nil {
			return nil, err
		}
		return nil, s.kickPluginCar(carID)
	default:
		return nil, fmt.Errorf("%w: plugin 0x%02X", ErrUnknownMessage, packet.ID)
	}
}

func (s *Server) RealtimeInterval() uint16 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.realtimeInterval
}

// StallSessionSwitch reports whether a new player connection is still being
// established, which prevents session changes during that handshake.
func (s *Server) StallSessionSwitch() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.connectionInProcess > 0
}

func (s *Server) NextSession() {
	if s.StallSessionSwitch() {
		return
	}
	now := s.currentTime()
	s.mu.Lock()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		return
	}
	resultPath, saveErr := s.finalizeSessionLocked()
	s.currentSession = (s.currentSession + 1) % len(s.sessions)
	s.resetSessionStateLocked(now)
	s.mu.Unlock()
	if saveErr != nil {
		s.logError("save session result", saveErr)
	} else {
		s.sendPluginEndSession(resultPath)
	}
	s.broadcastCurrentSession()
	s.sendPluginNewSession()
}

func (s *Server) RestartSession() {
	if s.StallSessionSwitch() {
		return
	}
	now := s.currentTime()
	s.mu.Lock()
	s.resetSessionStateLocked(now)
	s.mu.Unlock()
	s.broadcastCurrentSession()
	s.sendPluginNewSession()
}

func (s *Server) SetSessionIndex(index int16) error {
	now := s.currentTime()
	s.mu.Lock()
	if index == -1 {
		s.mu.Unlock()
		return nil
	}
	if index < 0 || int(index) >= len(s.sessions) {
		s.mu.Unlock()
		return fmt.Errorf("server: session index %d is out of range", index)
	}
	var resultPath string
	var saveErr error
	if int(index) != s.currentSession {
		resultPath, saveErr = s.finalizeSessionLocked()
	}
	s.currentSession = int(index)
	s.resetSessionStateLocked(now)
	s.mu.Unlock()
	if saveErr != nil {
		s.logError("save session result", saveErr)
	} else {
		s.sendPluginEndSession(resultPath)
	}
	s.broadcastCurrentSession()
	s.sendPluginNewSession()
	return nil
}

func (s *Server) setPluginSessionInfo(index byte, name string, sessionType byte, laps, timeValue, waitSeconds uint32) ([][]byte, error) {
	s.mu.Lock()
	if int(index) >= len(s.sessions) {
		s.mu.Unlock()
		return nil, fmt.Errorf("server: session index %d is out of range", index)
	}
	session := &s.sessions[index]
	session.Name = name
	session.Type = SessionType(sessionType)
	session.Laps = laps
	session.Time = int64(timeValue)
	session.WaitTime = int64(waitSeconds * 1000)
	s.mu.Unlock()
	packet, err := s.pluginSessionPacket(pluginSessionInfo, int(index))
	if err != nil {
		return nil, err
	}
	return [][]byte{packet}, nil
}

func pluginUint16(value uint32) uint16 {
	if value > 65535 {
		return 65535
	}
	return uint16(value)
}

// ServePluginUDP listens for plugin datagrams when a plugin address is configured.
func (s *Server) ServePluginUDP(ctx context.Context, conn *net.UDPConn) error {
	s.SetPluginSender(func(addr *net.UDPAddr, packet []byte) error {
		_, err := conn.WriteToUDP(packet, addr)
		return err
	})
	defer s.SetPluginSender(nil)
	s.mu.Lock()
	s.pluginHelloPending = true
	s.mu.Unlock()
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
		if err := s.pluginSourceAllowed(addr); err != nil {
			s.logError("plugin source", err)
			continue
		}
		s.mu.Lock()
		helloPending := s.pluginHelloPending
		s.pluginHelloPending = false
		s.mu.Unlock()
		if helloPending && n > 0 && buffer[0] != 0x38 {
			s.sendPluginInitialState()
		}
		responses, err := s.HandlePluginUDPPacket(addr, buffer[:n])
		if err != nil {
			s.logError("plugin message", err)
			s.sendPluginErrorResponse(conn, addr, err)
			continue
		}
		for _, response := range responses {
			if _, err := conn.WriteToUDP(response, addr); err != nil {
				s.logError("plugin response", err)
			}
		}
		if helloPending && n > 0 && buffer[0] == 0x38 && err == nil {
			s.sendPluginNewSession()
		}
	}
}

// sendPluginErrorResponse answers a request-scoped plugin failure. The source
// check is repeated because configuration can change between the first
// validation and this response.
func (s *Server) sendPluginErrorResponse(conn *net.UDPConn, addr *net.UDPAddr, cause error) {
	if conn == nil || addr == nil || cause == nil {
		return
	}
	if err := s.pluginSourceAllowed(addr); err != nil {
		return
	}
	packet, err := protocol.MarshalProtocolError(cause.Error())
	if err != nil {
		s.logError("plugin protocol error", err)
		return
	}
	if _, err := conn.WriteToUDP(packet, addr); err != nil {
		s.logError("plugin error response", err)
	}
}
