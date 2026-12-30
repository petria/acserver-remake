package server

import (
	"context"
	"fmt"
	"net"
	"time"

	"acserver/internal/protocol"
)

func (s *Server) makePingPacketAt(car *Car, now time.Time) ([]byte, error) {
	if car == nil {
		return nil, ErrCarNotFound
	}
	s.mu.RLock()
	currentPing := car.Ping
	s.mu.RUnlock()
	return protocol.MarshalPingMessage(&protocol.PingMessage{
		Time:        uint32(s.millisecondsAt(now)),
		CurrentPing: uint16(currentPing),
	})
}

// pingDue applies the original strict server-relative one-second threshold.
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
	s.sendDuePingsAt(s.currentTime())
}

func (s *Server) sendDuePingsAt(now time.Time) {
	type target struct {
		address  *net.UDPAddr
		car      *Car
		client   *TCPClient
		previous int64
	}
	s.mu.Lock()
	if s.udpSender == nil {
		s.mu.Unlock()
		return
	}
	sender := s.udpSender
	nowMilliseconds := s.millisecondsAt(now)
	targets := make([]target, 0)
	for _, key := range s.sortedCarKeysLocked() {
		car := s.cars[key]
		if car == nil || car.Conn == nil || !car.Conn.HandshakeDone || car.UDPAddr == "" {
			continue
		}
		client := car.Conn
		if !pingDue(nowMilliseconds, client.lastPingTime) {
			continue
		}
		address, err := net.ResolveUDPAddr("udp", car.UDPAddr)
		if err != nil {
			continue
		}
		targets = append(targets, target{address: address, car: car, client: client, previous: client.lastPingTime})
	}
	s.mu.Unlock()
	for _, item := range targets {
		packet, err := s.makePingPacketAt(item.car, now)
		if err != nil {
			continue
		}
		if err := sender(item.address, packet); err != nil {
			s.logError(fmt.Sprintf("udp ping to %s", item.address), err)
		}
		s.mu.Lock()
		if item.client.lastPingTime == item.previous {
			item.client.lastPingTime = nowMilliseconds
		}
		s.mu.Unlock()
	}
}
