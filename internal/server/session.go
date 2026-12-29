package server

import (
	"sort"

	"acserver/internal/protocol"
)

// broadcastCurrentSession sends the same session and weather updates that the
// original server sends when a session starts or is restarted. The time delta
// is client-specific because it includes the client's clock offset.
func (s *Server) broadcastCurrentSession() {
	s.mu.RLock()
	if len(s.sessions) == 0 {
		s.mu.RUnlock()
		return
	}
	session := s.sessions[s.currentSession]
	grid := s.gridLocked()
	startedAt := s.startedAt
	sessionStarted := s.sessionStarted
	grip := s.dynamicGrip
	if grip == 0 {
		grip = session.DynamicGrip
	}
	if grip == 0 {
		grip = 1
	}
	weatherState := s.weather
	clients := make([]*TCPClient, 0, len(s.clients))
	timeOffsets := make(map[*TCPClient]int64, len(s.clients))
	for client := range s.clients {
		if client.Car == nil {
			continue
		}
		clients = append(clients, client)
		timeOffsets[client] = client.Car.TimeOffset
	}
	s.mu.RUnlock()

	weather := protocol.WeatherMessage{
		Ambient:       temperatureByte(weatherState.Ambient),
		Road:          temperatureByte(weatherState.Road),
		Graphics:      weatherState.Graphics,
		WindSpeed:     weatherState.WindSpeed,
		WindDirection: weatherState.WindDirection,
	}
	for _, client := range clients {
		sessionStart := sessionStarted.Sub(startedAt)
		if startedAt.IsZero() || sessionStarted.IsZero() || sessionStart < 0 {
			sessionStart = 0
		}
		delta := sessionStart.Milliseconds() - timeOffsets[client]
		packet, err := protocol.MarshalSessionInfo(&protocol.SessionInfo{
			Name:        session.Name,
			Index:       byte(session.Index),
			Type:        sessionWireType(session),
			Time:        uint16(session.Time),
			Laps:        uint16(session.Laps),
			DynamicGrip: grip,
			Grid:        append([]byte(nil), grid...),
			TimeDelta:   delta,
		})
		if err != nil {
			s.logError("session broadcast", err)
			continue
		}
		if err := sendTCP(client, packet); err != nil {
			s.logError("session broadcast", err)
			continue
		}
		weatherPacket, err := protocol.MarshalWeatherMessage(&weather)
		if err != nil {
			s.logError("session weather broadcast", err)
			continue
		}
		if err := sendTCP(client, weatherPacket); err != nil {
			s.logError("session weather broadcast", err)
		}
	}
}

// gridLocked returns the entry-list grid in session-ID order. The original
// server limits the grid to MAX_CLIENTS even when a larger entry list is loaded.
func (s *Server) gridLocked() []byte {
	bySession := make(map[byte]struct{})
	maxClients := s.cfg.MaxClients
	if maxClients < 0 {
		maxClients = 0
	}
	for i, entry := range s.entries {
		if i >= maxClients {
			break
		}
		bySession[byte(entry.Index)] = struct{}{}
	}
	for _, car := range s.cars {
		bySession[car.SessionID] = struct{}{}
	}
	sessionIDs := make([]byte, 0, len(bySession))
	for sessionID := range bySession {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Slice(sessionIDs, func(i, j int) bool {
		return sessionIDs[i] < sessionIDs[j]
	})
	limit := maxClients
	if limit > len(sessionIDs) {
		limit = len(sessionIDs)
	}
	grid := make([]byte, 0, limit)
	for _, sessionID := range sessionIDs[:limit] {
		grid = append(grid, sessionID)
	}
	return grid
}
