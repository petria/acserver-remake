package server

import (
	"acserver/internal/protocol"
)

// broadcastHandshakeTCP sends to established game connections. The original
// BroadcastTCP helper skips connections whose car or handshake is incomplete.
func (s *Server) broadcastHandshakeTCP(packet []byte, except *TCPClient) {
	s.mu.RLock()
	clients := make([]*TCPClient, 0, len(s.clients))
	for client := range s.clients {
		if client == except || client.Car == nil || !client.HandshakeDone {
			continue
		}
		clients = append(clients, client)
	}
	s.mu.RUnlock()
	for _, client := range clients {
		_ = sendTCP(client, packet)
	}
}

func (s *Server) handleP2PMessage(client *TCPClient, msg *protocol.P2PMessage) error {
	if client == nil || client.Car == nil || msg == nil {
		return ErrNotConnected
	}
	s.mu.Lock()
	car := client.Car
	sessionID := car.SessionID
	if msg.Count == 0xFFFF {
		count := car.P2PCount
		s.mu.Unlock()
		response, err := protocol.MarshalP2PServerMessage(sessionID, &protocol.P2PMessage{
			Count:   count,
			Control: 0,
		})
		if err != nil {
			return err
		}
		return sendTCP(client, response)
	}
	car.P2PCount = msg.Count
	s.mu.Unlock()

	// Ordinary P2P updates are relayed to established connections. The
	// original includes the sender when its handshake is already complete.
	packet, err := protocol.MarshalP2PServerMessage(sessionID, msg)
	if err != nil {
		return err
	}
	s.broadcastHandshakeTCP(packet, nil)
	return nil
}

func (s *Server) broadcastPickupAnnouncement(car *Car) error {
	if car == nil {
		return ErrCarNotFound
	}
	s.mu.RLock()
	message := protocol.PickupMessage{
		SessionID:  car.SessionID,
		DriverName: car.Name,
		Nation:     car.Nation,
	}
	s.mu.RUnlock()
	packet, err := protocol.MarshalPickupMessage(&message)
	if err != nil {
		return err
	}
	s.broadcastHandshakeTCP(packet, nil)
	return nil
}
