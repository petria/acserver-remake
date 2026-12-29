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

func (s *Server) runPing(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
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
	targets := make([]target, 0)
	for _, car := range s.cars {
		if !car.PingStarted || car.UDPAddr == "" || car.NextPing.IsZero() || car.NextPing.After(now) {
			continue
		}
		address, err := net.ResolveUDPAddr("udp", car.UDPAddr)
		if err != nil {
			continue
		}
		car.NextPing = now.Add(time.Second)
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
