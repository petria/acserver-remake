package server

import (
	"acserver/internal/protocol"
)

const noLapTime uint32 = 999999999

// claimInitialState marks a TCP client for the one initial burst sent after
// its first valid UDP car update.
func (s *Server) claimInitialState(car *Car) *TCPClient {
	s.mu.Lock()
	defer s.mu.Unlock()
	for client := range s.clients {
		if client.Car != car {
			continue
		}
		if _, sent := s.initialStateSent[client]; sent {
			return nil
		}
		s.initialStateSent[client] = struct{}{}
		return client
	}
	return nil
}

func (s *Server) sendInitialState(client *TCPClient) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	s.mu.Lock()
	cars := s.ensureSessionResultLocked()
	entries := s.leaderboardEntriesLocked(cars)
	grip := s.dynamicGripValueLocked()
	s.mu.Unlock()

	drivers := &protocol.DriverListMessage{Entries: make([]protocol.DriverListEntry, 0, len(cars))}
	settings := &protocol.CarSettingsMessage{Entries: make([]protocol.CarSettingsEntry, 0, len(cars))}
	leaderboard := &protocol.LapCompletedServer{
		SessionID:     0xFF,
		Count:         byte(len(cars)),
		Entries:       entries,
		TrailingFloat: grip,
	}
	for _, car := range cars {
		drivers.Entries = append(drivers.Entries, protocol.DriverListEntry{
			SessionID: car.sessionID,
			Name:      car.name,
		})
		settings.Entries = append(settings.Entries, protocol.CarSettingsEntry{
			SessionID:  car.sessionID,
			Ballast:    car.ballast,
			Restrictor: car.restrictor,
		})
	}
	leaderboard.Count = byte(len(cars))

	messages := make([][]byte, 0, 5+len(cars)*2)
	packet, err := protocol.MarshalDriverListMessage(drivers)
	if err != nil {
		return err
	}
	messages = append(messages, packet)
	weather := s.weatherValue()
	packet, err = protocol.MarshalWeatherMessage(&weather)
	if err != nil {
		return err
	}
	messages = append(messages, packet)
	packet, err = protocol.MarshalLapCompletedServer(leaderboard)
	if err != nil {
		return err
	}
	messages = append(messages, packet)
	for _, car := range cars {
		packet, err = protocol.MarshalP2PServerMessage(car.sessionID, &protocol.P2PMessage{
			Count:   car.p2pCount,
			Control: 0,
		})
		if err != nil {
			return err
		}
		messages = append(messages, packet)
		packet, err = protocol.MarshalMandatoryPitServerMessage(car.sessionID, &protocol.MandatoryPitMessage{State: car.mandatoryPit})
		if err != nil {
			return err
		}
		messages = append(messages, packet)
	}
	packet, err = protocol.MarshalCarSettingsMessage(settings)
	if err != nil {
		return err
	}
	messages = append(messages, packet)
	drs := s.drsValue()
	if len(drs.Zones) > 0 {
		packet, err = protocol.MarshalDRSMessage(&drs)
		if err != nil {
			return err
		}
		messages = append(messages, packet)
	}

	for _, message := range messages {
		if err := sendTCP(client, message); err != nil {
			return err
		}
	}
	return nil
}
