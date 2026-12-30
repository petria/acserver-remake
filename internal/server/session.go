package server

import (
	"sort"

	"acserver/internal/protocol"
)

func (s *Server) currentSessionWireType() (byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.sessions) == 0 {
		return 0, ErrNoSession
	}
	return sessionWireType(s.sessions[s.currentSession]), nil
}

// currentSessionPacket builds the targeted 0x4A response used by a UDP
// session request. The grid and clock delta are client-specific.
func (s *Server) currentSessionPacket(client *TCPClient) ([]byte, error) {
	if client == nil || client.Car == nil {
		return nil, ErrNotConnected
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.sessions) == 0 {
		return nil, ErrNoSession
	}
	session := s.sessions[s.currentSession]
	sessionStart := s.sessionStarted.Sub(s.startedAt)
	if s.startedAt.IsZero() || s.sessionStarted.IsZero() || sessionStart < 0 {
		sessionStart = 0
	}
	return protocol.MarshalSessionInfo(&protocol.SessionInfo{
		Name:        session.Name,
		Index:       byte(session.Index),
		Type:        sessionWireType(session),
		Time:        uint16(session.Time),
		Laps:        uint16(session.Laps),
		DynamicGrip: s.dynamicGripValueLocked(),
		Grid:        s.gridLocked(),
		TimeDelta:   sessionStart.Milliseconds() - client.Car.TimeOffset,
	})
}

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
	grip := s.dynamicGripValueLocked()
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
		WindSpeed:     int16(weatherState.WindSpeed),
		WindDirection: int16(weatherState.WindDirection),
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

// gridLocked returns the grid captured for the current session. Before the
// first transition, the original uses entry-list order.
func (s *Server) gridLocked() []byte {
	if len(s.sessions) > 0 && s.sessions[s.currentSession].Grid != nil {
		return append([]byte(nil), s.sessions[s.currentSession].Grid...)
	}
	return s.entryGridLocked()
}

// gridFromResultLocked snapshots the current best-lap ranking before a session
// reset. NewSessionResult preserves this ranking when the car count is unchanged.
func (s *Server) gridFromResultLocked() []byte {
	if s.currentResult == nil || len(s.currentResult.order) == 0 {
		return s.entryGridLocked()
	}
	cars := s.carListCarsLocked()
	if len(s.currentResult.order) != len(cars) {
		return s.entryGridLocked()
	}
	grid := make([]byte, len(cars))
	for i, sessionID := range s.currentResult.order {
		if _, ok := carListCarBySessionID(cars, sessionID); !ok {
			return s.entryGridLocked()
		}
		grid[i] = sessionID
	}
	if s.cfg.ReversedGridPositions > 0 && s.mustInvertGrid {
		connected := make(map[byte]bool, len(s.cars))
		for _, car := range s.cars {
			if car != nil && car.Conn != nil {
				connected[car.SessionID] = true
			}
		}
		grid = invertGridFromResult(grid, s.cfg.ReversedGridPositions, s.currentResult, connected)
	}
	return grid
}

// invertGridFromResult compacts finished cars before unfinished cars, then
// applies the original connected-finisher-aware inversion bounds.
func invertGridFromResult(grid []byte, positions int, result *sessionResult, connected map[byte]bool) []byte {
	finished := make([]byte, 0, len(grid))
	unfinished := make([]byte, 0, len(grid))
	connectedFinished := 0
	for _, sessionID := range grid {
		if result.cars[sessionID].hasCompletedLastLap {
			finished = append(finished, sessionID)
			if connected[sessionID] {
				connectedFinished++
			}
		} else {
			unfinished = append(unfinished, sessionID)
		}
	}
	grid = append(finished, unfinished...)
	invertGrid(grid, positions, connectedFinished)
	return grid
}

// invertGrid applies the original swap-end calculation. The original does
// not clamp an invalid slot count to the grid length, so an out-of-range swap
// intentionally remains a panic for compatibility.
func invertGrid(grid []byte, positions, connectedFinished int) {
	if positions <= 0 {
		return
	}
	posEnd := positions - 1
	if connectedFinished < posEnd {
		posEnd = connectedFinished - 1
	}
	for index := 0; index < posEnd; index++ {
		other := posEnd - index
		if index < other {
			grid[index], grid[other] = grid[other], grid[index]
		}
	}
}

// entryGridLocked returns the entry-list grid in session-ID order. The
// original limits the grid to MAX_CLIENTS even when a larger entry list is loaded.
func (s *Server) entryGridLocked() []byte {
	bySession := s.gridCarIDsLocked()
	sessionIDs := make([]byte, 0, len(bySession))
	for sessionID := range bySession {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Slice(sessionIDs, func(i, j int) bool {
		return sessionIDs[i] < sessionIDs[j]
	})
	limit := s.cfg.MaxClients
	if limit < 0 {
		limit = 0
	}
	if limit > len(sessionIDs) {
		limit = len(sessionIDs)
	}
	grid := make([]byte, 0, limit)
	for _, sessionID := range sessionIDs[:limit] {
		grid = append(grid, sessionID)
	}
	return grid
}

func (s *Server) gridCarIDsLocked() map[byte]struct{} {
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
	return bySession
}
