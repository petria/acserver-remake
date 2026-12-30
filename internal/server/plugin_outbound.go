package server

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"acserver/internal/protocol"
)

const (
	pluginNewSession      = 0x32
	pluginNewConnection   = 0x33
	pluginConnectionClose = 0x34
	pluginCarUpdate       = 0x35
	pluginCarInfo         = 0x36
	pluginChat            = 0x39
	pluginClientLoaded    = 0x3A
	pluginSessionInfo     = 0x3B
)

func pluginWaitTimeMilliseconds(seconds int) int {
	if seconds <= 0 {
		return 0
	}
	if seconds > 65 {
		return 65535
	}
	return seconds * 1000
}

func pluginWaitTimeMillisecondsUint32(seconds uint32) uint32 {
	if seconds == 0 {
		return 0
	}
	if seconds > 65 {
		return 65535
	}
	return seconds * 1000
}

// pluginSessionPacket encodes both NewSession (0x32) and SessionInfo (0x3B).
// A negative index selects the current session.
func (s *Server) pluginSessionPacket(id byte, index int) ([]byte, error) {
	s.mu.RLock()
	if len(s.sessions) == 0 {
		s.mu.RUnlock()
		return nil, fmt.Errorf("server: no sessions")
	}
	if index < -1 {
		s.mu.RUnlock()
		return nil, fmt.Errorf("server: session index %d is out of range", index)
	}
	if index < 0 {
		index = s.currentSession
	}
	if index >= len(s.sessions) {
		s.mu.RUnlock()
		return nil, fmt.Errorf("server: session index %d is out of range", index)
	}
	session := s.sessions[index]
	current := s.currentSession
	cfg := s.cfg
	weather := s.weather
	elapsed := s.millisecondsAt(s.currentTime()) - s.millisecondsAt(s.sessionStarted)
	s.mu.RUnlock()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > 2147483647 {
		elapsed = 2147483647
	}

	w := protocol.NewWriter()
	_ = w.WriteByte(id)
	_ = w.WriteByte(PluginProtocolVersion)
	_ = w.WriteByte(byte(index))
	_ = w.WriteByte(byte(current))
	_ = w.WriteByte(byte(len(s.sessions)))
	if err := w.WriteStringW(cfg.Name); err != nil {
		return nil, err
	}
	if err := w.WriteString(cfg.Track); err != nil {
		return nil, err
	}
	if err := w.WriteString(cfg.ConfigTrack); err != nil {
		return nil, err
	}
	if err := w.WriteString(session.Name); err != nil {
		return nil, err
	}
	_ = w.WriteByte(sessionWireType(session))
	w.WriteUint16(uint16(session.Time))
	w.WriteUint16(uint16(session.Laps))
	w.WriteUint16(uint16(session.WaitTime))
	_ = w.WriteByte(temperatureByte(weather.Ambient))
	_ = w.WriteByte(temperatureByte(weather.Road))
	if err := w.WriteString(weather.Graphics); err != nil {
		return nil, err
	}
	w.WriteInt32(int32(elapsed))
	return w.Bytes(), nil
}

func (s *Server) pluginSessionInfoResponses(index int16) ([][]byte, error) {
	packet, err := s.pluginSessionPacket(pluginSessionInfo, int(index))
	if err != nil {
		return nil, err
	}
	return [][]byte{packet}, nil
}

func (s *Server) sendPluginNewSession() {
	packet, err := s.pluginSessionPacket(pluginNewSession, -1)
	if err != nil {
		s.logError("plugin new session", err)
		return
	}
	s.sendPluginPacket(packet)
}

func (s *Server) sendPluginInitialState() {
	s.sendPluginPacket([]byte{0x38, PluginProtocolVersion})
	s.sendPluginNewSession()
}

func (s *Server) pluginCarSnapshot(car *Car) (Car, bool) {
	if car == nil {
		return Car{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return *car, true
}

func pluginConnectionPacket(id byte, car Car) ([]byte, error) {
	w := protocol.NewWriter()
	_ = w.WriteByte(id)
	if err := w.WriteStringW(car.Name); err != nil {
		return nil, err
	}
	if err := w.WriteStringW(car.GUID); err != nil {
		return nil, err
	}
	_ = w.WriteByte(car.SessionID)
	if err := w.WriteString(car.Model); err != nil {
		return nil, err
	}
	if err := w.WriteString(car.Skin); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

func (s *Server) sendPluginConnection(id byte, car *Car) {
	snapshot, ok := s.pluginCarSnapshot(car)
	if !ok {
		return
	}
	packet, err := pluginConnectionPacket(id, snapshot)
	if err != nil {
		s.logError("plugin connection", err)
		return
	}
	s.sendPluginPacket(packet)
}

func pluginCarInfoPacket(car Car) ([]byte, error) {
	w := protocol.NewWriter()
	_ = w.WriteByte(pluginCarInfo)
	_ = w.WriteByte(car.SessionID)
	_ = w.WriteByte(boolByte(car.Connected))
	for _, value := range []string{car.Model, car.Skin, car.Name, car.Team, car.GUID} {
		if err := w.WriteStringW(value); err != nil {
			return nil, err
		}
	}
	return w.Bytes(), nil
}

func (s *Server) pluginCarInfoResponse(carID byte) ([]byte, error) {
	s.mu.RLock()
	var car *Car
	for _, candidate := range s.cars {
		if candidate.SessionID == carID {
			car = candidate
			break
		}
	}
	s.mu.RUnlock()
	if car == nil {
		return nil, ErrCarNotFound
	}
	snapshot, ok := s.pluginCarSnapshot(car)
	if !ok {
		return nil, ErrCarNotFound
	}
	return pluginCarInfoPacket(snapshot)
}

func (s *Server) sendPluginClientLoaded(car *Car) {
	if car == nil {
		return
	}
	s.sendPluginPacket([]byte{pluginClientLoaded, car.SessionID})
}

func (s *Server) sendPluginCarUpdate(car *Car) {
	if car == nil {
		return
	}
	now := s.currentTime()
	s.mu.Lock()
	interval := s.realtimeInterval
	if interval == 0 || (!car.PluginLastUpdate.IsZero() && now.Sub(car.PluginLastUpdate) < time.Duration(interval)*time.Millisecond) {
		s.mu.Unlock()
		return
	}
	car.PluginLastUpdate = now
	snapshot := *car
	s.mu.Unlock()

	update := snapshot.LastUpdate
	w := protocol.NewWriter()
	_ = w.WriteByte(pluginCarUpdate)
	_ = w.WriteByte(snapshot.SessionID)
	w.WriteVec3f(update.Pos)
	w.WriteVec3f(update.Velocity)
	_ = w.WriteByte(update.Gear)
	w.WriteUint16(update.EngineRPM)
	w.WriteFloat32(update.NormalizedPos)
	s.sendPluginPacket(w.Bytes())
}

func (s *Server) sendPluginChat(car *Car, text string) {
	if car == nil {
		return
	}
	w := protocol.NewWriter()
	_ = w.WriteByte(pluginChat)
	_ = w.WriteByte(car.SessionID)
	if err := w.WriteStringW(text); err != nil {
		s.logError("plugin chat", err)
		return
	}
	s.sendPluginPacket(w.Bytes())
}

// sendPluginEndSession tells stracker which result file was completely
// written. The result path is kept relative to the server working directory
// in normal operation and is always sent with forward slashes.
func (s *Server) sendPluginEndSession(path string) {
	if path == "" {
		return
	}
	packet, err := protocol.MarshalEndSession(pluginResultPath(path))
	if err != nil {
		s.logError("plugin end session", err)
		return
	}
	s.sendPluginPacket(packet)
}

func pluginResultPath(path string) string {
	if !filepath.IsAbs(path) {
		return filepath.ToSlash(path)
	}
	workingDirectory, err := os.Getwd()
	if err == nil {
		if relative, err := filepath.Rel(workingDirectory, path); err == nil {
			return filepath.ToSlash(relative)
		}
	}
	return filepath.ToSlash(path)
}

// sendPluginLapCompleted relays the already encoded 0x49 packet to UDP
// plugins. The game TCP and plugin wire layouts are the same.
func (s *Server) sendPluginLapCompleted(packet []byte) {
	if len(packet) == 0 || packet[0] != protocol.MsgLapCompleted {
		s.logError("plugin lap completed", fmt.Errorf("invalid lap packet"))
		return
	}
	s.sendPluginPacket(packet)
}

func (s *Server) sendPluginCollision(event *protocol.ClientEvent) error {
	packet, err := protocol.MarshalUDPCollisionEvent(event)
	if err != nil {
		return err
	}
	s.sendPluginPacket(packet)
	return nil
}

func (s *Server) sendPluginPacket(packet []byte) {
	s.mu.RLock()
	sender := s.pluginSender
	s.mu.RUnlock()
	if sender == nil {
		return
	}
	cfg := s.Config()
	if cfg.UDPPluginAddress == "" {
		return
	}
	address, err := net.ResolveUDPAddr("udp", cfg.UDPPluginAddress)
	if err != nil {
		s.logError("plugin address", err)
		return
	}
	if err := sender(address, packet); err != nil {
		s.logError("plugin send", err)
	}
}

func (s *Server) sendPluginChatToCar(carID byte, text string) error {
	s.mu.RLock()
	var car *Car
	for candidate := range s.clients {
		if candidate.Car != nil && candidate.Car.SessionID == carID {
			car = candidate.Car
			break
		}
	}
	if car == nil {
		for _, candidate := range s.cars {
			if candidate != nil && candidate.SessionID == carID {
				car = candidate
				break
			}
		}
	}
	var client *TCPClient
	if car != nil {
		client = car.Conn
	}
	s.mu.RUnlock()
	if car == nil {
		return ErrCarNotFound
	}
	if client == nil {
		return nil
	}
	packet, err := protocol.MarshalChatMessage(&protocol.ChatMessage{SessionID: 0xFF, Text: text})
	if err != nil {
		return err
	}
	return sendTCP(client, packet)
}

func (s *Server) kickPluginCar(carID byte) error {
	car := s.findCarBySessionID(carID)
	if car == nil {
		return fmt.Errorf("ERROR: ACSP_KICK_USER index %d out of bound", carID)
	}
	return s.kickCar(car)
}
