package server

import (
	"fmt"
	"os"
	"sort"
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

// sortedCarKeysLocked returns car map keys in session order. Duplicate GUIDs
// can temporarily exist while two pickup connections are active, so map
// iteration must not decide which connection is resumed or looked up.
func (s *Server) sortedCarKeysLocked() []string {
	keys := make([]string, 0, len(s.cars))
	for key := range s.cars {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left := s.cars[keys[i]]
		right := s.cars[keys[j]]
		if left == nil || right == nil {
			return keys[i] < keys[j]
		}
		if left.SessionID != right.SessionID {
			return left.SessionID < right.SessionID
		}
		return keys[i] < keys[j]
	})
	return keys
}

// findCarByDriverGUIDLocked looks at the mutable driver GUID rather than the
// internal map key. Kick and ban deliberately change that GUID to the marker.
func (s *Server) findCarByDriverGUIDLocked(guid string) *Car {
	for _, key := range s.sortedCarKeysLocked() {
		car := s.cars[key]
		if car.GUID == guid {
			return car
		}
	}
	return nil
}

// findReusableCarByDriverGUIDLocked returns a disconnected car that can be
// resumed by a pickup connection. A car with an active TCP connection is not
// reused; the original allocates another pickup slot for that request.
func (s *Server) findReusableCarByDriverGUIDLocked(guid string) *Car {
	for _, key := range s.sortedCarKeysLocked() {
		car := s.cars[key]
		if car.GUID == guid && !car.Connected {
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
