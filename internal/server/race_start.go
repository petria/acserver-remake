package server

import (
	"context"
	"net"
	"time"

	"acserver/internal/protocol"
)

const (
	raceStartWindow   = 5 * time.Second
	raceStartInterval = time.Second
)

type raceStartTarget struct {
	address    string
	timeOffset int64
	ping       uint16
}

// broadcastRaceStart sends the original 0x57 timing packet to established
// UDP connections during the session-start window. The original keeps one
// global throttle timestamp, rather than one timestamp per client.
func (s *Server) broadcastRaceStart(now time.Time) {
	s.mu.Lock()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		return
	}
	session := s.sessions[s.currentSession]
	start := session.StartTime
	nowMilliseconds := s.millisecondsAt(now)
	if nowMilliseconds >= start+int64(raceStartWindow/time.Millisecond) {
		s.mu.Unlock()
		return
	}
	if nowMilliseconds-s.lastRaceStart <= int64(raceStartInterval/time.Millisecond) {
		s.mu.Unlock()
		return
	}

	sender := s.udpSender
	targets := make([]raceStartTarget, 0, len(s.cars))
	for _, key := range s.sortedCarKeysLocked() {
		car := s.cars[key]
		if car == nil || car.Conn == nil || !car.Conn.HandshakeDone || car.UDPAddr == "" {
			continue
		}
		targets = append(targets, raceStartTarget{
			address:    car.UDPAddr,
			timeOffset: car.TimeOffset,
			ping:       uint16(car.Ping),
		})
	}
	s.lastRaceStart = nowMilliseconds
	s.mu.Unlock()

	if sender == nil {
		return
	}
	startMilliseconds := start
	for _, target := range targets {
		address, err := net.ResolveUDPAddr("udp", target.address)
		if err != nil {
			continue
		}
		packet, err := protocol.MarshalRaceStartMessage(&protocol.RaceStartMessage{
			SessionStart: int32(startMilliseconds - target.timeOffset),
			Now:          uint32(nowMilliseconds - target.timeOffset),
			Ping:         target.ping,
		})
		if err != nil {
			s.logError("race-start packet", err)
			continue
		}
		if err := sender(address, packet); err != nil {
			s.logError("race-start UDP send", err)
		}
	}
}

func raceStartMilliseconds(base, value time.Time) int64 {
	if base.IsZero() || value.IsZero() {
		return 0
	}
	return value.Sub(base).Milliseconds()
}

// RunSessionStep services the original session-level timers. With connected
// cars it uses SLEEP_TIME; the original idle loop uses a 50 ms sleep.
func (s *Server) RunSessionStep(ctx context.Context) {
	for {
		now := s.currentTime()
		s.sessionStep(now)
		s.stepCarConnections()
		s.broadcastRaceStart(now)
		interval := 50 * time.Millisecond
		if s.ConnectedCarCount() > 0 {
			interval = time.Duration(s.Config().SleepTime) * time.Millisecond
			if interval <= 0 {
				interval = time.Millisecond
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
