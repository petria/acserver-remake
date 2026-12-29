package server

import (
	"fmt"
	"net/http"
	"strings"

	"acserver/internal/config"
)

type httpSubscribeRequest struct {
	car      string
	skin     string
	name     string
	team     string
	guid     string
	password string
}

func isHTTPRoute(path, route string) bool {
	return path == route || strings.HasPrefix(path, route+"|")
}

func currentSessionIsBooking(s *Server) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.sessions) == 0 {
		return false
	}
	session := s.sessions[s.currentSession]
	return sessionType(session) == SessionBook || session.Name == "BOOK"
}

func serveHTTPSubscribe(w http.ResponseWriter, r *http.Request, s *Server) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = fmt.Fprint(w, s.subscribeHTTP(r.URL.Path))
}

func serveHTTPUnsubscribe(w http.ResponseWriter, r *http.Request, s *Server) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = fmt.Fprint(w, s.unsubscribeHTTP(r.URL.Path))
}

func serveHTTPCanJoin(w http.ResponseWriter, r *http.Request, s *Server) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	parts := strings.Split(r.URL.Path, "|")
	if len(parts) != 2 || parts[0] != "/CANJOIN" {
		return
	}
	_, _ = fmt.Fprint(w, s.canJoinHTTP(parts[1]))
}

func (s *Server) subscribeHTTP(path string) string {
	cfg := s.Config()
	if cfg.PickupModeEnabled {
		return "FAILED_PICKUP"
	}
	if !currentSessionIsBooking(s) {
		return "CLOSED"
	}
	parts := strings.Split(path, "|")
	if len(parts) < 6 || len(parts) > 7 || parts[0] != "/SUB" {
		return "SYNTAX_ERROR"
	}
	req := httpSubscribeRequest{
		car:  parts[1],
		skin: parts[2],
		name: parts[3],
		team: parts[4],
		guid: parts[5],
	}
	if len(parts) == 7 {
		req.password = parts[6]
	}
	if cfg.Password != "" && req.password != cfg.Password {
		return "INCORRECT PASSWORD"
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.httpCarLegalLocked(cfg, req.car) {
		return fmt.Sprintf("ILLEGAL CAR,%d", s.timeLeftSecondsLocked())
	}
	car := s.findCarByDriverGUIDLocked(req.guid)
	if car == nil {
		if cfg.MaxClients >= 0 && s.httpCarCountLocked() >= cfg.MaxClients {
			return "SERVER FULL"
		}
		sessionID, err := s.nextSessionIDLocked()
		if err != nil {
			return "SERVER FULL"
		}
		car = &Car{
			SessionID: sessionID,
			GUID:      req.guid,
			Name:      req.name,
			Team:      req.team,
			Model:     req.car,
			Skin:      req.skin,
			P2PCount:  0xFFFF,
			Booked:    true,
		}
		s.cars[req.guid] = car
	} else {
		car.Model = req.car
		car.Skin = req.skin
		car.Name = req.name
		car.Team = req.team
	}
	return fmt.Sprintf("OK,%d", s.timeLeftSecondsLocked())
}

func (s *Server) unsubscribeHTTP(path string) string {
	cfg := s.Config()
	if cfg.PickupModeEnabled {
		return "FAILED_PICKUP"
	}
	if !currentSessionIsBooking(s) {
		return "CLOSED"
	}
	parts := strings.Split(path, "|")
	if len(parts) != 2 || parts[0] != "/UNSUB" {
		return "SYNTAX_ERROR"
	}
	guid := parts[1]

	s.mu.Lock()
	defer s.mu.Unlock()
	for key, car := range s.cars {
		if car.GUID != guid {
			continue
		}
		for _, entry := range s.entries {
			if entry.GUID == guid {
				if s.removedEntries == nil {
					s.removedEntries = make(map[string]struct{})
				}
				s.removedEntries[guid] = struct{}{}
				break
			}
		}
		delete(s.cars, key)
		return "OK"
	}
	return "UNKNOWN GUID"
}

func (s *Server) canJoinHTTP(guid string) string {
	if currentSessionIsBooking(s) {
		return "NO"
	}
	s.mu.RLock()
	car := s.findCarByDriverGUIDLocked(guid)
	s.mu.RUnlock()
	if car != nil {
		return "YES"
	}
	return "NO"
}

func (s *Server) httpCarLegalLocked(cfg config.Config, model string) bool {
	if model == "" {
		return false
	}
	allowed := configuredCars(cfg)
	if cfg.Cars != "" {
		for _, candidate := range allowed {
			if candidate == model {
				return true
			}
		}
		return false
	}
	for _, entry := range s.entries {
		if entry.Model == model {
			return true
		}
	}
	// With no configured car restriction, the original accepts a car model
	// supplied by the booking client when no entry-list restriction exists.
	return len(s.entries) == 0
}

// httpCarCountLocked counts the visible entry-list and booked cars. An
// unsubscribed entry remains suppressed when its GUID is booked again.
func (s *Server) httpCarCountLocked() int {
	count := 0
	entryGUIDs := make(map[string]struct{})
	for _, entry := range s.entries {
		if entry.GUID != "" {
			entryGUIDs[entry.GUID] = struct{}{}
			if _, removed := s.removedEntries[entry.GUID]; removed {
				continue
			}
		}
		count++
	}
	for _, car := range s.cars {
		if car.GUID == "" {
			continue
		}
		if _, isEntry := entryGUIDs[car.GUID]; isEntry {
			if _, removed := s.removedEntries[car.GUID]; !removed {
				continue
			}
		}
		count++
	}
	return count
}
