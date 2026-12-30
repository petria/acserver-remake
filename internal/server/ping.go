package server

import (
	"context"
	"fmt"
	"net"
	"time"

	"acserver/internal/protocol"
)

func (s *Server) makePingPacket(car *Car) ([]byte, error) {
	if car == nil {
		return nil, ErrCarNotFound
	}
	s.mu.RLock()
	currentPing := car.Ping
	startedAt := s.startedAt
	s.mu.RUnlock()
	return protocol.MarshalPingMessage(&protocol.PingMessage{
		Time:        s.millisecondsSince(startedAt),
		CurrentPing: uint16(currentPing),
	})
}

// pingDue applies the original server-relative one-second ping threshold.
// LastPingTime is zero for a new car, so a car joining after server startup
// can be eligible immediately instead of waiting one second from its update.
func pingDue(nowMilliseconds, lastPingTime int64) bool {
	return nowMilliseconds-lastPingTime > 1000
}

func (s *Server) runPing(ctx context.Context) {
	hz := s.Config().ClientSendIntervalHz
	if hz <= 0 {
		hz = 18
	}
	interval := time.Second / time.Duration(hz)
	if interval <= 0 {
		interval = time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sendDuePings()
		}
	}
}

func (s *Server) sendDuePings() {
	now := s.currentTime()
	type target struct {
		address *net.UDPAddr
		car     *Car
	}
	s.mu.Lock()
	if s.udpSender == nil {
		s.mu.Unlock()
		return
	}
	sender := s.udpSender
	nowMilliseconds := s.millisecondsAt(now)
	targets := make([]target, 0)
	for _, car := range s.cars {
		if !car.PingStarted || car.UDPAddr == "" || !pingDue(nowMilliseconds, car.LastPingTime) {
			continue
		}
		address, err := net.ResolveUDPAddr("udp", car.UDPAddr)
		if err != nil {
			continue
		}
		car.LastPingTime = nowMilliseconds
		targets = append(targets, target{address: address, car: car})
	}
	s.mu.Unlock()
	for _, item := range targets {
		packet, err := s.makePingPacket(item.car)
		if err != nil {
			continue
		}
		if err := sender(item.address, packet); err != nil {
			s.logError(fmt.Sprintf("udp ping to %s", item.address), err)
		}
	}
}
