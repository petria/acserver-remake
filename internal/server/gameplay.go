package server

import "acserver/internal/protocol"

func (s *Server) handleDamageMessage(client *TCPClient, msg *protocol.DamageMessage) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	s.mu.Lock()
	car := client.Car
	copy(car.Damage[:], msg.Values[:])
	sessionID := car.SessionID
	s.mu.Unlock()
	packet, err := protocol.MarshalDamageServerMessage(sessionID, msg)
	if err != nil {
		return err
	}
	s.broadcastHandshakeTCP(packet, client)
	return nil
}

func (s *Server) handleTyreCompoundMessage(client *TCPClient, msg *protocol.TyreCompoundMessage) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	s.mu.Lock()
	car := client.Car
	car.TyreCompound = msg.Compound
	sessionID := car.SessionID
	s.mu.Unlock()
	packet, err := protocol.MarshalTyreCompoundServerMessage(sessionID, msg)
	if err != nil {
		return err
	}
	s.broadcastHandshakeTCP(packet, client)
	return nil
}

func (s *Server) handleMandatoryPitMessage(client *TCPClient, msg *protocol.MandatoryPitMessage) error {
	if client == nil || client.Car == nil || msg == nil {
		return ErrNotConnected
	}
	s.mu.Lock()
	client.Car.MandatoryPit = msg.State
	sessionID := client.Car.SessionID
	s.mu.Unlock()
	packet, err := protocol.MarshalMandatoryPitServerMessage(sessionID, msg)
	if err != nil {
		return err
	}
	s.broadcastHandshakeTCP(packet, nil)
	return nil
}
