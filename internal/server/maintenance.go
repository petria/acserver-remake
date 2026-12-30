package server

import (
	"context"
	"time"

	"acserver/internal/protocol"
)

const sunAngleUpdateInterval = time.Minute

// RunSunAngle sends the periodic 0x54 update observed from the original server.
func (s *Server) RunSunAngle(ctx context.Context) {
	ticker := time.NewTicker(sunAngleUpdateInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.stepSunAngle(s.currentTime())
		}
	}
}

// stepSunAngle performs the original per-step angle calculation and the
// strict one-minute broadcast threshold on the server-relative clock.
func (s *Server) stepSunAngle(now time.Time) {
	s.mu.Lock()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		return
	}
	session := s.sessions[s.currentSession]
	start := session.StartTime
	nowMilliseconds := s.millisecondsAt(now)
	elapsedMilliseconds := nowMilliseconds - start
	multiplier := s.cfg.TimeOfDayMult
	if multiplier <= 0 {
		multiplier = 1
	}
	elapsedSeconds := float32(elapsedMilliseconds) / 1000
	angle := s.cfg.SunAngle + elapsedSeconds*sunAnglePerSecond*multiplier
	if angle > 100 {
		angle = 100
	} else if angle < -100 {
		angle = -100
	}
	s.currentSunAngle = angle
	due := nowMilliseconds-s.lastSunAngleUpdate > int64(sunAngleUpdateInterval/time.Millisecond)
	if due {
		s.lastSunAngleUpdate = nowMilliseconds
	}
	s.mu.Unlock()
	if !due {
		return
	}
	packet, err := protocol.MarshalSunAngleMessage(&protocol.SunAngleMessage{Angle: angle})
	if err != nil {
		s.logError("sun angle", err)
		return
	}
	s.broadcastTCP(packet, nil)
}
