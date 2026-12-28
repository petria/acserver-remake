package server

import "acserver/internal/protocol"

// kickCar applies the original KickUser side effects. The client receives the
// kick packet and the normal connection path remains responsible for closing
// its socket after it reacts to that packet.
func (s *Server) kickCar(car *Car) error {
	return s.kickOrBanCar(car, s.Config().BlacklistMode, false)
}

// banCar applies the original BanUser side effects.
func (s *Server) banCar(car *Car) error {
	return s.kickOrBanCar(car, 2, true)
}

func (s *Server) kickOrBanCar(car *Car, mode int, ban bool) error {
	if car == nil {
		return ErrCarNotFound
	}
	s.mu.RLock()
	name := car.Name
	sessionID := car.SessionID
	guid := car.GUID
	s.mu.RUnlock()

	action := "kicked"
	if ban {
		action = "banned"
	}
	chat, err := protocol.MarshalChatMessage(&protocol.ChatMessage{
		SessionID: 0xFF,
		Text:      name + " " + action + " from the server",
	})
	if err != nil {
		return err
	}
	kick := []byte{protocol.MsgKick, sessionID, byte(mode)}
	s.broadcastTCP(chat, nil)
	s.broadcastTCP(kick, nil)

	s.mu.Lock()
	car.GUID = kickedGUIDMarker
	if ban || mode == 1 || mode == 2 {
		s.addToBlacklistLocked(guid)
	}
	s.mu.Unlock()
	if ban || mode == 2 {
		s.appendBlacklistFile(guid)
	}
	return nil
}
