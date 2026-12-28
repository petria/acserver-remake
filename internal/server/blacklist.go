package server

import (
	"fmt"
	"os"
	"strings"
)

const kickedGUIDMarker = "$#@@!$kicked"

// loadBlacklist reads the original relative blacklist.txt file when it exists.
// A missing or unreadable file leaves the in-memory blacklist empty.
func (s *Server) loadBlacklist() {
	s.mu.RLock()
	path := s.blacklistPath
	s.mu.RUnlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.blacklist == nil {
		s.blacklist = make(map[string]struct{})
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		s.blacklist[line] = struct{}{}
		s.blacklistOrder = append(s.blacklistOrder, line)
	}
}

func (s *Server) isGuidBlacklisted(guid string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, found := s.blacklist[guid]
	return found
}

// addToBlacklistLocked records a GUID in insertion order. The caller holds
// s.mu and performs any file persistence after releasing it.
func (s *Server) addToBlacklistLocked(guid string) {
	if s.blacklist == nil {
		s.blacklist = make(map[string]struct{})
	}
	s.blacklist[guid] = struct{}{}
	s.blacklistOrder = append(s.blacklistOrder, guid)
}

func (s *Server) appendBlacklistFile(guid string) {
	s.mu.RLock()
	path := s.blacklistPath
	s.mu.RUnlock()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0666)
	if err != nil {
		s.logError("blacklist file", err)
		return
	}
	defer file.Close()
	if _, err := fmt.Fprintln(file, guid); err != nil {
		s.logError("blacklist file", err)
	}
}

func (s *Server) findCarByDriverName(name string) *Car {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, car := range s.cars {
		if car.Name == name {
			return car
		}
	}
	return nil
}

// findCarByDriverGUIDLocked looks at the mutable driver GUID rather than the
// internal map key. Kick and ban deliberately change that GUID to the marker.
func (s *Server) findCarByDriverGUIDLocked(guid string) *Car {
	for _, car := range s.cars {
		if car.GUID == guid {
			return car
		}
	}
	return nil
}

func (s *Server) findCarByDriverGUID(guid string) *Car {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.findCarByDriverGUIDLocked(guid)
}
