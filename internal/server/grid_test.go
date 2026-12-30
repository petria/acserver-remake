package server

import (
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

type gridCompatibilityFixture struct {
	server  *Server
	clients [2]*TCPClient
	now     time.Time
}

func newGridCompatibilityFixture(t *testing.T, carCount int) *gridCompatibilityFixture {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.MaxClients = carCount
	cfg.Sessions = practiceResultSessions()
	entries := make([]config.Entry, carCount)
	for i := range entries {
		entries[i] = config.Entry{
			Index:      i,
			GUID:       fmt.Sprintf("grid-guid-%d", i),
			DriverName: fmt.Sprintf("Grid Player %d", i),
			Model:      "grid_car",
		}
	}
	server := New(cfg, entries)
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fixture := &gridCompatibilityFixture{server: server, now: start}
	server.startedAt = start
	server.sessionStarted = start
	server.resultsDir = t.TempDir()
	server.clock = func() time.Time { return fixture.now }
	server.mu.Lock()
	server.resetSessionStateLocked(start)
	server.mu.Unlock()
	for i := 0; i < 2; i++ {
		car := server.CarByGUID(entries[i].GUID)
		client := &TCPClient{Car: car, HandshakeDone: true}
		client.Send = func([]byte) error { return nil }
		fixture.clients[i] = client
		server.RegisterClient(client)
		car.Connected = true
	}
	return fixture
}

func (f *gridCompatibilityFixture) sendLap(t *testing.T, carIndex int, timestamp, lapTime uint32) {
	t.Helper()
	packet, err := protocol.MarshalLapCompletedClient(&protocol.LapCompletedClient{
		Timestamp: timestamp,
		LapTime:   lapTime,
		Sectors:   []uint32{10000, 20000, 30000},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Second)
	if err := f.server.HandleTCPMessage(f.clients[carIndex], packet); err != nil {
		t.Fatal(err)
	}
}

func TestGridCompatibilityLegacyOrdering(t *testing.T) {
	tests := []struct {
		carCount int
		want     []byte
	}{
		{13, []byte{1, 0, 6, 3, 4, 5, 2, 7, 8, 9, 10, 11, 12}},
		{14, []byte{1, 0, 7, 3, 4, 5, 6, 2, 8, 9, 10, 11, 12, 13}},
		{16, []byte{1, 0, 8, 3, 4, 5, 6, 7, 2, 9, 10, 11, 12, 13, 14, 15}},
		{18, []byte{1, 0, 9, 3, 4, 5, 6, 7, 8, 2, 10, 11, 12, 13, 14, 15, 16, 17}},
	}
	for _, test := range tests {
		t.Run(fmt.Sprintf("cars_%d", test.carCount), func(t *testing.T) {
			fixture := newGridCompatibilityFixture(t, test.carCount)
			fixture.sendLap(t, 0, 1000, 60000)
			fixture.sendLap(t, 1, 2000, 50000)
			if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, test.want) {
				t.Fatalf("result order = %v, want %v", got, test.want)
			}
		})
	}
}

func TestGridCompatibilityLeadChangeRules(t *testing.T) {
	fixture := newGridCompatibilityFixture(t, 18)
	entryOrder := append([]byte(nil), fixture.server.currentResult.order...)
	fixture.sendLap(t, 0, 1000, 60000)
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, entryOrder) {
		t.Fatalf("same-leader lap reordered results = %v", got)
	}
	fixture.sendLap(t, 1, 2000, 70000)
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, entryOrder) {
		t.Fatalf("slower lap reordered results = %v", got)
	}
	fixture.sendLap(t, 1, 3000, 50000)
	want := []byte{1, 0, 9, 3, 4, 5, 6, 7, 8, 2, 10, 11, 12, 13, 14, 15, 16, 17}
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, want) {
		t.Fatalf("lead-changing lap order = %v, want %v", got, want)
	}
	fixture.sendLap(t, 1, 4000, 40000)
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, want) {
		t.Fatalf("same-leader improvement reordered results = %v", got)
	}
	fixture.sendLap(t, 0, 5000, 45000)
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, want) {
		t.Fatalf("slower challenger reordered results = %v", got)
	}
	fixture.sendLap(t, 0, 6000, 30000)
	if got := fixture.server.currentResult.order[0]; got != 0 {
		t.Fatalf("new leader was not moved to the front, order = %v", got)
	}
}

func TestGridCompatibilitySecondCarCanTakeLeadFirst(t *testing.T) {
	fixture := newGridCompatibilityFixture(t, 18)
	fixture.sendLap(t, 1, 1000, 50000)
	want := []byte{1, 0, 9, 3, 4, 5, 6, 7, 8, 2, 10, 11, 12, 13, 14, 15, 16, 17}
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, want) {
		t.Fatalf("second-car lead order = %v, want %v", got, want)
	}
	fixture.sendLap(t, 0, 2000, 60000)
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, want) {
		t.Fatalf("slower second lap changed order = %v", got)
	}
}

func TestGridCompatibilitySnapshotsSurviveSessionReset(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart_%t", restart), func(t *testing.T) {
			fixture := newGridCompatibilityFixture(t, 18)
			fixture.sendLap(t, 0, 1000, 60000)
			fixture.sendLap(t, 1, 2000, 50000)
			want := append([]byte(nil), fixture.server.currentResult.order...)
			if restart {
				// With no previous-result history, the original passes the
				// current result to NewSessionResult and preserves its ranking.
				fixture.server.RestartSession()
			} else {
				fixture.server.NextSession()
			}
			if got := fixture.server.gridLocked(); !reflect.DeepEqual(got, want) {
				t.Fatalf("grid after reset = %v, want %v", got, want)
			}
			if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, want) {
				t.Fatalf("new result ranking = %v, want %v", got, want)
			}
		})
	}
}

func TestRestartUsesPreviousResultRanking(t *testing.T) {
	fixture := newGridCompatibilityFixture(t, 18)
	fixture.sendLap(t, 0, 1000, 60000)
	fixture.sendLap(t, 1, 2000, 50000)
	fixture.server.NextSession()
	if len(fixture.server.previousResults) != 1 {
		t.Fatalf("previous result count = %d, want 1", len(fixture.server.previousResults))
	}
	want := append([]byte(nil), fixture.server.previousResults[0].order...)
	// Change the current ranking so the assertion proves that restart uses
	// previousResults rather than simply retaining the current slice.
	fixture.server.currentResult.setOrder(fixture.server.entryGridLocked())
	fixture.server.RestartSession()
	if got := fixture.server.gridLocked(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restart grid = %v, want previous ranking %v", got, want)
	}
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, want) {
		t.Fatalf("restart result ranking = %v, want %v", got, want)
	}
}

func TestNewSessionResultPreservesOnlyMatchingRanking(t *testing.T) {
	cars := []carListCar{{sessionID: 0}, {sessionID: 1}, {sessionID: 2}}
	old := newSessionResult(cars)
	old.setOrder([]byte{2, 0, 1})
	old.cars[0] = sessionCarResult{bestLap: 1234, lapCount: 4}

	next := newSessionResultFrom(old, cars)
	if !reflect.DeepEqual(next.order, []byte{2, 0, 1}) || !reflect.DeepEqual(next.bestLapRank, next.order) {
		t.Fatalf("copied ranking = %v / %v", next.order, next.bestLapRank)
	}
	if got := next.cars[0].bestLap; got != noLapTime || next.cars[0].lapCount != 0 {
		t.Fatalf("new result retained per-car values = %#v", next.cars[0])
	}

	mismatched := newSessionResultFrom(old, cars[:2])
	if !reflect.DeepEqual(mismatched.order, []byte{0, 1}) {
		t.Fatalf("mismatched ranking was copied = %v", mismatched.order)
	}
}

func TestInvertGridSlots(t *testing.T) {
	for _, test := range []struct {
		name      string
		grid      []byte
		positions int
		want      []byte
	}{
		{name: "two", grid: []byte{0, 1, 2, 3}, positions: 2, want: []byte{1, 0, 2, 3}},
		{name: "three", grid: []byte{0, 1, 2, 3}, positions: 3, want: []byte{2, 1, 0, 3}},
		{name: "one", grid: []byte{0, 1, 2}, positions: 1, want: []byte{0, 1, 2}},
		{name: "clamped", grid: []byte{0, 1, 2}, positions: 9, want: []byte{2, 1, 0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := append([]byte(nil), test.grid...)
			invertGrid(got, test.positions, len(got))
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("grid = %v, want %v", got, test.want)
			}
		})
	}
}

func TestInvertGridFromResultUsesFinishedAndConnectedCars(t *testing.T) {
	for _, test := range []struct {
		name      string
		positions int
		finished  map[byte]bool
		connected map[byte]bool
		want      []byte
	}{
		{
			name: "one_finisher_three_slots", positions: 3,
			finished: map[byte]bool{0: true}, connected: map[byte]bool{0: true, 1: true, 2: true},
			want: []byte{0, 1, 2},
		},
		{
			name: "two_finisher_three_slots", positions: 3,
			finished: map[byte]bool{0: true, 1: true}, connected: map[byte]bool{0: true, 1: true, 2: true},
			want: []byte{2, 1, 0},
		},
		{
			name: "all_finisher_two_slots", positions: 2,
			finished: map[byte]bool{0: true, 1: true, 2: true}, connected: map[byte]bool{0: true, 1: true, 2: true},
			want: []byte{1, 0, 2},
		},
		{
			name: "disconnected_finisher", positions: 3,
			finished: map[byte]bool{0: true, 1: true}, connected: map[byte]bool{0: true, 2: true},
			want: []byte{0, 1, 2},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := &sessionResult{cars: make(map[byte]sessionCarResult)}
			for sessionID := range test.finished {
				result.cars[sessionID] = sessionCarResult{hasCompletedLastLap: true}
			}
			got := invertGridFromResult([]byte{0, 1, 2}, test.positions, result, test.connected)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("grid = %v, want %v", got, test.want)
			}
		})
	}
}

func TestInvertGridOverflowPanicsLikeOriginal(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected an out-of-range grid swap to panic")
		}
	}()
	invertGrid([]byte{0, 1}, 3, 2)
}

func TestBroadcastCarUpdatesUsesRecipientLayout(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxClients = 2
	server := New(cfg, []config.Entry{
		{Index: 0, GUID: "relay-a", Model: "car_a"},
		{Index: 1, GUID: "relay-b", Model: "car_b"},
	})
	sender := server.CarByGUID("relay-a")
	recipient := server.CarByGUID("relay-b")
	sender.SessionID = 0
	sender.Ping = 123
	sender.TimeOffset = 100
	sender.UDPAddr = "127.0.0.1:11000"
	sender.LastUpdate = protocol.CarUpdate{
		PakSequenceID:   7,
		RemoteTimestamp: 1000,
		Pos:             protocol.Vec3f{X: 1, Y: 2, Z: 3},
		NormalizedPos:   0.5,
		Gas:             1,
	}
	recipient.TimeOffset = 40
	recipient.UDPAddr = "127.0.0.1:11001"
	var packets [][]byte
	server.udpSender = func(_ *net.UDPAddr, packet []byte) error {
		packets = append(packets, append([]byte(nil), packet...))
		return nil
	}
	server.broadcastCarUpdates(sender, sender.UDPAddr)
	if len(packets) != 1 {
		t.Fatalf("relay packet count = %d, want 1", len(packets))
	}
	if len(packets[0]) != 61 {
		t.Fatalf("relay packet length = %d, want 61", len(packets[0]))
	}
	packet, err := protocol.NewPacket(packets[0])
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err := packet.Reader.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	sequence, err := packet.Reader.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	timestamp, err := packet.Reader.ReadUint32()
	if err != nil {
		t.Fatal(err)
	}
	ping, err := packet.Reader.ReadUint16()
	if err != nil {
		t.Fatal(err)
	}
	if sessionID != 0 || sequence != 7 || timestamp != 1060 || ping != 123 {
		t.Fatalf("relay header = session=%d sequence=%d timestamp=%d ping=%d", sessionID, sequence, timestamp, ping)
	}
}
