package server

import (
	"errors"
	"strings"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestHandshakeValidationAndRawSettings(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	if _, err := s.marshalHandshake(nil); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("nil handshake car error = %v", err)
	}
	if err := s.sendHandshake(&TCPClient{}); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("nil handshake client error = %v", err)
	}
	if _, ok := rawSetting(config.Config{}, "NAME"); ok {
		t.Fatal("nil raw document unexpectedly returned a setting")
	}
	if value := rawIntSetting(config.Config{}, "MAX_CLIENTS", 7); value != 7 {
		t.Fatalf("raw integer fallback = %d", value)
	}
	if value := rawBoolSetting(config.Config{}, "PICKUP_MODE_ENABLED", true); !value {
		t.Fatal("raw boolean fallback was not preserved")
	}
	if value := rawPercentSetting(config.Config{}, "FUEL_RATE"); value != 0 {
		t.Fatalf("raw percent fallback = %v", value)
	}
	if value := rawPercentSettingWithFallback(config.Config{}, "QUALIFY_MAX_WAIT_PERC", 0); value != 0 {
		t.Fatalf("raw percent zero fallback = %v", value)
	}

	doc, err := config.ParseINI(strings.NewReader("[SERVER]\nINT=bad\nBOOL=bad\nPCT=bad\nVALID_INT=12\nVALID_BOOL=yes\nVALID_PCT=50\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Raw: doc}
	if value := rawIntSetting(cfg, "INT", 7); value != 7 {
		t.Fatalf("invalid raw integer = %d", value)
	}
	if value := rawIntSetting(cfg, "VALID_INT", 7); value != 12 {
		t.Fatalf("valid raw integer = %d", value)
	}
	if value := rawBoolSetting(cfg, "BOOL", true); !value {
		t.Fatal("invalid raw boolean fallback was not preserved")
	}
	if value := rawBoolSetting(cfg, "VALID_BOOL", false); !value {
		t.Fatal("valid raw boolean was not parsed")
	}
	if value := rawPercentSetting(cfg, "PCT"); value != 0 {
		t.Fatalf("invalid raw percent = %v", value)
	}
	if value := rawPercentSetting(cfg, "VALID_PCT"); value != 0.5 {
		t.Fatalf("valid raw percent = %v", value)
	}
	if value := millisecondsSince(time.Time{}); value != 0 {
		t.Fatalf("zero start milliseconds = %d", value)
	}
	if value := millisecondsSince(time.Now().Add(time.Hour)); value != 0 {
		t.Fatalf("future start milliseconds = %d", value)
	}
	if value := signedMillisecondsSince(time.Time{}); value != 0 {
		t.Fatalf("zero signed start milliseconds = %d", value)
	}
}

func TestHandshakeUsesOriginalOptionalSettingDefaults(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid", Model: "car"}})
	payload, err := s.marshalHandshake(s.CarByGUID("guid"))
	if err != nil {
		t.Fatal(err)
	}
	packet, err := protocol.NewPacket(payload)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := protocol.ReadHandshakeMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if msg.AllowedTyresOutCount != 0 || msg.MechanicalDamageRate != 0 ||
		msg.FuelConsumptionRate != 0 || msg.TyreConsumptionRate != 0 || msg.IsVirtualMirrorForced != 0 {
		t.Fatalf("optional handshake defaults = %#v", msg)
	}
}

func TestHandshakeUsesRecoveredSessionSpawnAndClockFields(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s := New(config.DefaultConfig(), []config.Entry{
		{Index: 0, GUID: "guid-a", Model: "car_a"},
		{Index: 1, GUID: "guid-b", Model: "car_b"},
	})
	s.startedAt = base
	s.sessionStarted = base.Add(5 * time.Second)
	s.clock = func() time.Time { return base.Add(10 * time.Second) }
	s.sessions = []Session{
		{Name: "Book", Type: SessionBook, Time: 1},
		{Name: "Practice", Type: SessionPractice, Time: 10, StartTime: 2000},
		{Name: "Race", Type: SessionRace, Time: 20, Laps: 3},
	}
	s.currentSession = 1
	s.currentResult = &sessionResult{
		order:       []byte{1, 0},
		bestLapRank: []byte{1, 0},
	}

	car := s.CarByGUID("guid-a")
	if car == nil {
		t.Fatal("test car was not initialized")
	}
	payload, err := s.marshalHandshake(car)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := protocol.NewPacket(payload)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := protocol.ReadHandshakeMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Sessions) != 2 || msg.Sessions[0].Type != 1 || msg.Sessions[1].Type != 3 {
		t.Fatalf("handshake sessions = %#v, want BOOK omitted", msg.Sessions)
	}
	if msg.SpawnPosition != 1 {
		t.Fatalf("spawn position = %d, want ranked position 1 (cars=%d rank=%v car=%#v)", msg.SpawnPosition, len(s.cars), s.currentResult.bestLapRank, car)
	}
	if msg.SessionTime != 8000 || msg.CurrentTime != 10000 {
		t.Fatalf("handshake clocks = session %d current %d, want 8000 and 10000", msg.SessionTime, msg.CurrentTime)
	}
}

func TestHandshakeSpawnFallsBackToSessionIDWhenRankingDoesNotCoverCars(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 7, GUID: "guid", Model: "car"}})
	s.currentResult = &sessionResult{bestLapRank: []byte{0, 1}}
	car := s.CarByGUID("guid")
	if car == nil {
		t.Fatal("test car was not initialized")
	}
	if got := s.spawnPosition(car); got != 7 {
		t.Fatalf("spawn position = %d, want session ID 7 (cars=%d rank=%v car=%#v)", got, len(s.cars), s.currentResult.bestLapRank, car)
	}
}

func TestInitialStateAndSessionValidation(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a", Model: "car_a"}})
	if err := s.sendInitialState(nil); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("nil initial state client error = %v", err)
	}
	if client := s.claimInitialState(s.CarByGUID("guid-a")); client != nil {
		t.Fatal("unexpected client without a registered connection")
	}
	car := s.CarByGUID("guid-a")
	client := &TCPClient{Car: car, Send: func([]byte) error { return errors.New("send failed") }}
	s.RegisterClient(client)
	if claimed := s.claimInitialState(car); claimed != client {
		t.Fatal("registered client was not claimed")
	}
	if claimed := s.claimInitialState(car); claimed != nil {
		t.Fatal("initial state was claimed twice")
	}
	if err := s.sendInitialState(client); err == nil {
		t.Fatal("expected initial state send error")
	}

	s.sessions = nil
	s.broadcastCurrentSession()
	s.cfg.MaxClients = -1
	if grid := s.gridLocked(); len(grid) != 0 {
		t.Fatalf("negative max clients grid = %v", grid)
	}
}

func TestTimeLeftAndCarAccessors(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.startedAt = now
	s.sessionStarted = now
	s.clock = func() time.Time { return now }
	s.sessions = []Session{{Name: "Practice", Type: SessionPractice, Time: 1}}
	s.currentSession = 0
	if got := s.TimeLeft(); got != 60000 {
		t.Fatalf("active session time left = %d, want 60000", got)
	}
	s.sessions[0].Time = 0
	if s.TimeLeft() != 0 {
		t.Fatal("timeless session has time left")
	}
	s.sessions[0].Time = 1
	now = now.Add(2 * time.Minute)
	expiredMilliseconds := int64(-60000)
	if got, want := s.TimeLeft(), uint32(expiredMilliseconds); got != want {
		t.Fatalf("expired session time left = %d, want wrapped %d", got, want)
	}
	if len(s.Cars()) != 1 || s.CarByGUID("missing") != nil || s.ConnectedCarCount() != 0 {
		t.Fatal("car accessors returned unexpected state")
	}
}
