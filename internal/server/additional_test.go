package server

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestSendCarListAndValidation(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxClients = 20
	entries := make([]config.Entry, 12)
	for i := range entries {
		entries[i] = config.Entry{Index: i, Model: "car", Skin: "skin", DriverName: "Driver"}
	}
	s := New(cfg, entries)
	var sent [][]byte
	client := &TCPClient{Send: func(packet []byte) error {
		sent = append(sent, append([]byte(nil), packet...))
		return nil
	}}
	if err := s.sendCarList(client, 0); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("sent packets = %d", len(sent))
	}
	packet, err := protocol.NewPacket(sent[0])
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != 0x40 {
		t.Fatalf("packet ID = %x", packet.ID)
	}
	start, err := packet.Reader.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	count, err := packet.Reader.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	if start != 0 || count != 10 {
		t.Fatalf("car list start/count = %d/%d", start, count)
	}

	sent = nil
	if err := s.sendCarList(client, 99); err != nil {
		t.Fatal(err)
	}
	packet, _ = protocol.NewPacket(sent[0])
	_, _ = packet.Reader.ReadByte()
	count, err = packet.Reader.ReadByte()
	wantCount := byte(len(entries) - 99)
	if err != nil || count != wantCount {
		t.Fatalf("out-of-range car list count = %d, %v; want %d", count, err, wantCount)
	}
	if packet.Reader.Remaining() != 0 {
		t.Fatalf("out-of-range car list contains entries: %d bytes", packet.Reader.Remaining())
	}
	if err := s.sendCarList(nil, 0); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("nil client error = %v", err)
	}

	longModel := New(config.DefaultConfig(), []config.Entry{{Index: 0, Model: strings.Repeat("x", 256)}})
	if err := longModel.sendCarList(client, 0); err == nil {
		t.Fatal("expected long model error")
	}
}

func TestNextSessionID(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	s.cars["a"] = &Car{SessionID: 0}
	s.cars["b"] = &Car{SessionID: 1}
	id, err := s.nextSessionID()
	if err != nil || id != 2 {
		t.Fatalf("next session ID = %d, %v", id, err)
	}
	s.cars = make(map[string]*Car)
	for i := 0; i < 256; i++ {
		s.cars[string(rune(i))] = &Car{SessionID: byte(i)}
	}
	if _, err := s.nextSessionID(); !errors.Is(err, ErrServerFull) {
		t.Fatalf("full server error = %v", err)
	}
}

func TestStateHelpersAndDRSParsing(t *testing.T) {
	doc, err := config.ParseINI(strings.NewReader("[SERVER]\nVALUE=1.25\nEMPTY=\nBAD=no\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Raw: doc}
	if value := sectionFloat(cfg, "SERVER", "VALUE", 9); value != 1.25 {
		t.Fatalf("section float = %v", value)
	}
	if value := sectionFloat(cfg, "SERVER", "EMPTY", 9); value != 9 {
		t.Fatalf("empty section float = %v", value)
	}
	if value := sectionFloat(cfg, "SERVER", "BAD", 9); value != 9 {
		t.Fatalf("invalid section float = %v", value)
	}
	if value := sectionFloat(cfg, "SERVER", "MISSING", 9); value != 9 {
		t.Fatalf("missing section float = %v", value)
	}
	if value, ok := numberedSection("WEATHER_12"); !ok || value != 12 {
		t.Fatalf("numbered section = %d, %t", value, ok)
	}
	for _, name := range []string{"WEATHER", "WEATHER_", "WEATHER_x", "WEATHER_1_extra"} {
		if _, ok := numberedSection(name); ok {
			t.Fatalf("unexpected numbered section %q", name)
		}
	}
	if value := sectionValueOr(cfg, "SERVER", "VALUE", "fallback"); value != "1.25" {
		t.Fatalf("section value = %q", value)
	}
	if value := sectionValueOr(cfg, "SERVER", "EMPTY", "fallback"); value != "fallback" {
		t.Fatalf("empty section value = %q", value)
	}
	if value := sectionValueOr(cfg, "SERVER", "MISSING", "fallback"); value != "fallback" {
		t.Fatalf("missing section value = %q", value)
	}

	drsDoc, err := config.ParseINI(strings.NewReader(`
[ZONE_2]
START=2
END=3
[ZONE_1]
START=1
END=2
[ZONE_bad]
START=bad
END=4
[ZONE_3]
START=3
[ZONE_4]
START=4
END=bad
`))
	if err != nil {
		t.Fatal(err)
	}
	zones := parseDRSZones(drsDoc)
	if len(zones) != 2 || zones[0].First != 1 || zones[0].Second != 2 || zones[1].First != 2 || zones[1].Second != 3 {
		t.Fatalf("DRS zones = %#v", zones)
	}
}

func TestLoadDRSZonesFromContent(t *testing.T) {
	if zones := loadDRSZones(config.Config{}); zones != nil {
		t.Fatalf("empty track zones = %#v", zones)
	}
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "content", "tracks", "test", "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "drs_zones.ini"), []byte("[ZONE_1]\nSTART=1.5\nEND=2.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	zones := loadDRSZones(config.Config{Track: "test"})
	if len(zones) != 1 || zones[0].First != 1.5 || zones[0].Second != 2.5 {
		t.Fatalf("loaded DRS zones = %#v", zones)
	}
}

func TestLoggerAndSunAngleCancellation(t *testing.T) {
	s := New(config.DefaultConfig(), nil)
	var output bytes.Buffer
	s.SetLogger(log.New(&output, "", 0))
	s.logError("test operation", errors.New("boom"))
	if !strings.Contains(output.String(), "test operation: boom") {
		t.Fatalf("log output = %q", output.String())
	}
	s.SetLogger(nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.RunSunAngle(ctx)
}

func TestSendDuePings(t *testing.T) {
	now := time.Unix(1000, 0)
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, GUID: "guid-a"}})
	s.startedAt = now
	s.clock = func() time.Time { return now }
	car := s.CarByGUID("guid-a")
	car.Ping = 42
	car.UDPAddr = "127.0.0.1:12000"
	client := &TCPClient{Car: car, HandshakeDone: true}
	s.RegisterClient(client)
	var packets [][]byte
	var addresses []string
	s.SetUDPSender(func(addr *net.UDPAddr, packet []byte) error {
		addresses = append(addresses, addr.String())
		packets = append(packets, append([]byte(nil), packet...))
		return nil
	})
	s.sendDuePings()
	if len(packets) != 0 {
		t.Fatalf("ping sent before the server one-second boundary: %#v", packets)
	}
	now = now.Add(1001 * time.Millisecond)
	s.sendDuePings()
	if len(packets) != 1 || len(addresses) != 1 || addresses[0] != car.UDPAddr {
		t.Fatalf("ping targets = %v, packets = %d", addresses, len(packets))
	}
	packet, err := protocol.NewPacket(packets[0])
	if err != nil || packet.ID != protocol.MsgPing {
		t.Fatalf("ping packet = %#v, %v", packet, err)
	}
	if _, err := protocol.ReadPingMessage(packet.Reader); err != nil {
		t.Fatal(err)
	}
	if client.lastPingTime != 1001 {
		t.Fatalf("last ping timestamp = %d, want 1001", client.lastPingTime)
	}

	car.UDPAddr = "not-an-address"
	now = now.Add(1001 * time.Millisecond)
	s.sendDuePings()
	if len(packets) != 1 {
		t.Fatal("invalid UDP address produced a ping")
	}
}
