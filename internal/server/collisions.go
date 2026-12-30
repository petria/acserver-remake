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

	// Validate collision events before producing output. Broadcast and unknown
	// event types have no collision payload and are handled below.
	hasCollision := false
	for _, event := range events {
		if event.Type == protocol.ClientEventCollisionCar {
			hasCollision = true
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
		} else if event.Type == protocol.ClientEventCollisionEnv {
			hasCollision = true
		}
	}

	if hasCollision {
		s.ensureSessionResultLocked()
		if s.jsonResult == nil {
			s.mu.Unlock()
			return fmt.Errorf("server: result state is not initialized")
		}
	}
	senderSnapshot := carFromCar(sender)
	outbound := make([]protocol.ClientEvent, 0, len(events))
	tcpBroadcasts := make([][]byte, 0)
	for _, event := range events {
		if event.Type == protocol.ClientEventBroadcast {
			packet := []byte{protocol.MsgClientEvent, protocol.ClientEventBroadcast, sender.SessionID, 0}
			tcpBroadcasts = append(tcpBroadcasts, packet)
			continue
		}
		if event.Type != protocol.ClientEventCollisionCar && event.Type != protocol.ClientEventCollisionEnv {
			continue
		}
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
		outbound = append(outbound, event)
	}
	s.mu.Unlock()

	for _, packet := range tcpBroadcasts {
		s.broadcastTCP(packet, nil)
	}
	for i := range outbound {
		if err := s.sendPluginCollision(&outbound[i]); err != nil {
			return err
		}
	}
	return nil
}
