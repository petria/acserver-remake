package server

import (
	"fmt"

	"acserver/internal/protocol"
)

// handleClientEvents validates a complete TCP event batch before changing
// result state or performing network I/O. The reporting car comes from the
// TCP connection; only the other car ID is present in a car-collision event.
func (s *Server) handleClientEvents(client *TCPClient, events []protocol.ClientEvent) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	if len(events) == 0 {
		return nil
	}

	s.mu.Lock()
	sender := client.Car
	foundSender := false
	for _, candidate := range s.cars {
		if candidate == sender {
			foundSender = true
			break
		}
	}
	if !foundSender {
		s.mu.Unlock()
		return ErrCarNotFound
	}

	// Validate every event before appending any of them. This prevents a
	// malformed batch from producing a partially recorded collision history.
	for _, event := range events {
		if event.Type != protocol.ClientEventCollisionCar && event.Type != protocol.ClientEventCollisionEnv {
			s.mu.Unlock()
			return fmt.Errorf("protocol: unknown client event type 0x%02X", event.Type)
		}
		if event.Type == protocol.ClientEventCollisionCar {
			found := false
			for _, candidate := range s.cars {
				if candidate != nil && candidate.SessionID == event.OtherCarID {
					found = true
					break
				}
			}
			if !found {
				s.mu.Unlock()
				return ErrCarNotFound
			}
		}
	}

	s.ensureSessionResultLocked()
	if s.jsonResult == nil {
		s.mu.Unlock()
		return fmt.Errorf("server: result state is not initialized")
	}
	senderSnapshot := carFromCar(sender)
	outbound := make([]protocol.ClientEvent, len(events))
	for i := range events {
		event := events[i]
		event.CarID = sender.SessionID
		var otherSnapshot carListCar
		if event.Type == protocol.ClientEventCollisionCar {
			for _, candidate := range s.cars {
				if candidate != nil && candidate.SessionID == event.OtherCarID {
					otherSnapshot = carFromCar(candidate)
					break
				}
			}
		}
		s.jsonResult.addCollisionEvent(senderSnapshot, otherSnapshot, &event)
		outbound[i] = event
	}
	s.mu.Unlock()

	for i := range outbound {
		if err := s.sendPluginCollision(&outbound[i]); err != nil {
			return err
		}
	}
	return nil
}
