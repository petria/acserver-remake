package server

import (
	"math"
	"time"
)

// sessionStartMillisecondsLocked returns the session start on the same
// server-relative clock as the original Session.StartTime field.
func (s *Server) sessionStartMillisecondsLocked() int64 {
	if len(s.sessions) == 0 {
		return s.millisecondsAt(s.sessionStarted)
	}
	session := s.sessions[s.currentSession]
	if session.StartTime == 0 && !s.sessionStarted.IsZero() {
		return s.millisecondsAt(s.sessionStarted)
	}
	return session.StartTime
}

// sessionIsOverLocked implements the original Session.IsOver decision. It
// deliberately uses different populations for practice and race.
func (s *Server) sessionIsOverLocked(now time.Time) bool {
	if len(s.sessions) == 0 {
		return false
	}
	session := s.sessions[s.currentSession]
	nowMilliseconds := s.millisecondsAt(now)
	start := s.sessionStartMillisecondsLocked()
	switch sessionType(session) {
	case SessionBook:
		return nowMilliseconds >= start+session.Time*60000
	case SessionPractice:
		return len(s.cars) == 0
	case SessionQualify:
		return false
	case SessionRace:
		connected := len(s.connectedCarsLocked())
		if session.IsEntryListOpen == OpenEntryListClosed && connected < 2 {
			return true
		}
		if session.IsEntryListOpen == OpenEntryListOpenAfterStart &&
			nowMilliseconds >= start && connected < 2 {
			return true
		}
		return connected == 0 && nowMilliseconds >= start
	default:
		return false
	}
}

func (s *Server) raceOverTimeMillisecondsLocked() int64 {
	return int64(s.cfg.RaceOverTime) * 1000
}

func (s *Server) resultScreenTimeMillisecondsLocked() int64 {
	return int64(rawIntSetting(s.cfg, "RESULT_SCREEN_TIME", 10)) * 1000
}

// allConnectedCarsFinishedLocked reports whether every handshake-complete car
// has completed its last lap. Disconnected and incomplete connections do not
// hold the race-over delay open.
func (s *Server) allConnectedCarsFinishedLocked() bool {
	if s.currentResult == nil {
		return false
	}
	for _, car := range s.connectedCarsLocked() {
		if !s.currentResult.cars[car.SessionID].hasCompletedLastLap {
			return false
		}
	}
	return true
}

// updateTimedSessionLocked applies the distinct Practice/Qualify and timed
// Race expiration rules. Race StartTime already includes the race wait time.
func (s *Server) updateTimedSessionLocked(nowMilliseconds int64) {
	if len(s.sessions) == 0 {
		return
	}
	session := &s.sessions[s.currentSession]
	start := s.sessionStartMillisecondsLocked()
	switch sessionType(*session) {
	case SessionPractice, SessionQualify:
		if nowMilliseconds < start {
			session.sessionOverFlag = false
			return
		}
		session.sessionOverFlag = nowMilliseconds >= start+session.Time*60000
	case SessionRace:
		if isTimedRace(s.cfg) && nowMilliseconds >= start+session.Time*60000 && session.EndTime == 0 {
			session.sessionOverFlag = true
		}
	}
}

// updateQualifyDynamicDelayLocked shortens the Practice/Qualify delay using
// the leading ranked car's best lap and QUALIFY_MAX_WAIT_PERC.
func (s *Server) updateQualifyDynamicDelayLocked() {
	if s.currentResult == nil || len(s.currentResult.order) == 0 {
		return
	}
	leader := s.currentResult.order[0]
	state, ok := s.currentResult.cars[leader]
	if !ok {
		return
	}
	candidate := int64(float32(state.bestLap) * rawPercentSettingWithFallback(s.cfg, "QUALIFY_MAX_WAIT_PERC", 0))
	if s.dynOverTime == 0 || candidate < s.dynOverTime {
		s.dynOverTime = candidate
	}
}

// hasMovingConnectedCarLocked mirrors the original stationary-car check. It
// only considers handshake-complete, unfinished cars with a position update.
func (s *Server) hasMovingConnectedCarLocked() bool {
	for _, car := range s.connectedCarsLocked() {
		if s.currentResult != nil && s.currentResult.cars[car.SessionID].hasCompletedLastLap {
			continue
		}
		pos := car.LastUpdate.Pos
		length := float32(math.Sqrt(float64(pos.X*pos.X + pos.Y*pos.Y + pos.Z*pos.Z)))
		if length > 5 {
			return true
		}
	}
	return false
}

// raceOverPacketIfDueLocked sends the race-over packet once its delay has
// elapsed. The caller holds s.mu and performs the broadcast after unlocking.
func (s *Server) raceOverPacketIfDueLocked(nowMilliseconds int64) ([]byte, error) {
	if len(s.sessions) == 0 || s.hasSentRaceOverPacket {
		return nil, nil
	}
	session := s.sessions[s.currentSession]
	if session.EndTime == 0 || nowMilliseconds-session.EndTime < s.dynOverTime {
		return nil, nil
	}
	packet, err := s.raceOverPacketLocked(s.carListCarsLocked())
	if err == nil && packet != nil {
		s.hasSentRaceOverPacket = true
		s.dynOverTime = nowMilliseconds
	}
	return packet, err
}

// sessionStep performs one deterministic session-lifecycle iteration. Network
// actions are returned to the caller only after s.mu has been released.
func (s *Server) sessionStep(now time.Time) {
	nowMilliseconds := s.millisecondsAt(now)
	var raceOver []byte
	var raceOverErr error
	advance := false

	s.mu.Lock()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		return
	}
	if s.sessionIsOverLocked(now) {
		advance = true
	} else {
		s.updateTimedSessionLocked(nowMilliseconds)
		session := &s.sessions[s.currentSession]
		typeOfSession := sessionType(*session)

		if (typeOfSession == SessionPractice || typeOfSession == SessionQualify) &&
			session.sessionOverFlag && !s.hasSentRaceOverPacket {
			session.EndTime = s.sessionStartMillisecondsLocked() + session.Time*60000
			s.updateQualifyDynamicDelayLocked()
			if !s.hasMovingConnectedCarLocked() {
				s.dynOverTime = 1
			}
		}

		if typeOfSession == SessionRace && session.EndTime != 0 && !s.hasSentRaceOverPacket {
			raceOverTime := s.raceOverTimeMillisecondsLocked()
			if s.dynOverTime == 0 {
				s.dynOverTime = raceOverTime
			}
			if s.dynOverTime == raceOverTime && s.allConnectedCarsFinishedLocked() {
				s.dynOverTime = 1
			}
		}

		if (typeOfSession == SessionPractice || typeOfSession == SessionQualify || typeOfSession == SessionRace) &&
			session.EndTime != 0 && !s.hasSentRaceOverPacket {
			raceOver, raceOverErr = s.raceOverPacketIfDueLocked(nowMilliseconds)
		}
		if s.hasSentRaceOverPacket &&
			nowMilliseconds >= s.dynOverTime+s.resultScreenTimeMillisecondsLocked() {
			advance = true
		}
	}
	s.mu.Unlock()

	if raceOverErr != nil {
		s.logError("race-over packet", raceOverErr)
	}
	if raceOver != nil {
		s.broadcastTCP(raceOver, nil)
	}
	if advance {
		s.NextSession()
	}
}
