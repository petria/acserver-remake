package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

type resultTestFixture struct {
	server  *Server
	cars    [2]*Car
	clients [2]*TCPClient
	sent    [2][][]byte
	now     time.Time
}

func newResultTestFixture(t *testing.T, sessions map[string]config.SessionConfig) *resultTestFixture {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.MaxClients = 2
	cfg.Sessions = sessions
	server := New(cfg, []config.Entry{
		{Index: 0, GUID: "guid-a", DriverName: "Player", Team: "Team A", Model: "car_a", Skin: "skin_a", Ballast: 12.5, Restrictor: 2.5},
		{Index: 1, GUID: "guid-b", DriverName: "Other", Team: "Team B", Model: "car_b", Skin: "skin_b", Ballast: 5, Restrictor: 1.5},
	})
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fixture := &resultTestFixture{server: server, now: start}
	server.startedAt = start
	server.sessionStarted = start
	server.resultsDir = t.TempDir()
	server.clock = func() time.Time { return fixture.now }
	server.mu.Lock()
	server.resetSessionStateLocked(start)
	server.mu.Unlock()
	for i, guid := range []string{"guid-a", "guid-b"} {
		i := i
		car := server.CarByGUID(guid)
		fixture.cars[i] = car
		client := &TCPClient{Car: car, HandshakeDone: true}
		client.Send = func(packet []byte) error {
			fixture.sent[i] = append(fixture.sent[i], append([]byte(nil), packet...))
			return nil
		}
		fixture.clients[i] = client
		server.RegisterClient(client)
		car.Connected = true
	}
	return fixture
}

func practiceResultSessions() map[string]config.SessionConfig {
	return map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
	}
}

func (f *resultTestFixture) sendLap(t *testing.T, carIndex int, timestamp, lapTime uint32, cuts byte) {
	t.Helper()
	packet, err := protocol.MarshalLapCompletedClient(&protocol.LapCompletedClient{
		Timestamp: timestamp,
		LapTime:   lapTime,
		Sectors:   []uint32{10000, 20000, 30000},
		Cuts:      cuts,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.server.HandleTCPMessage(f.clients[carIndex], packet); err != nil {
		t.Fatal(err)
	}
}

func (f *resultTestFixture) clearSent() {
	f.sent[0] = nil
	f.sent[1] = nil
}

func (f *resultTestFixture) saveResult(t *testing.T) string {
	t.Helper()
	f.server.mu.Lock()
	path, err := f.server.finalizeSessionLocked()
	f.server.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func readResultJSON(t *testing.T, path string) *jsonResult {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var result jsonResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return &result
}

func TestLapResultRejectsTimestampsAndPreservesCutLapState(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	fixture.now = fixture.server.startedAt.Add(5 * time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	if len(fixture.sent[0]) != 1 || len(fixture.sent[1]) != 1 {
		t.Fatalf("valid lap broadcasts = %d, %d", len(fixture.sent[0]), len(fixture.sent[1]))
	}
	fixture.clearSent()
	fixture.sendLap(t, 0, 1000, 50000, 0)
	fixture.sendLap(t, 0, 900, 40000, 0)
	if len(fixture.sent[0]) != 0 || len(fixture.sent[1]) != 0 {
		t.Fatal("repeated or decreasing timestamps produced a broadcast")
	}
	state := fixture.server.currentResult.cars[0]
	if state.bestLap != 60000 || state.lapCount != 1 || len(fixture.server.jsonResult.Laps) != 1 {
		t.Fatalf("rejected timestamp changed result = %#v, laps=%d", state, len(fixture.server.jsonResult.Laps))
	}

	fixture.sendLap(t, 0, 2000, 50000, 1)
	state = fixture.server.currentResult.cars[0]
	if state.bestLap != 60000 || state.lapCount != 1 || state.totalTime != 5000 {
		t.Fatalf("cut lap changed valid result = %#v", state)
	}
	if len(fixture.server.jsonResult.Laps) != 2 || fixture.server.jsonResult.Laps[1].Cuts != 1 {
		t.Fatalf("cut lap was not recorded = %#v", fixture.server.jsonResult.Laps)
	}
	fixture.now = fixture.server.startedAt.Add(6 * time.Second)
	fixture.sendLap(t, 0, 3000, 40000, 0)
	state = fixture.server.currentResult.cars[0]
	if state.bestLap != 40000 || state.lapCount != 2 || state.totalTime != 6000 {
		t.Fatalf("valid lap result = %#v", state)
	}
}

func TestCutOnlyLapIsSavedWithoutImprovingResult(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 50000, 1)
	path := fixture.saveResult(t)
	result := readResultJSON(t, path)
	if len(result.Laps) != 1 || result.Laps[0].Cuts != 1 {
		t.Fatalf("cut-only laps = %#v", result.Laps)
	}
	if len(result.Result) != 2 || result.Result[0].BestLap != noLapTime || result.Result[0].TotalTime != 0 {
		t.Fatalf("cut-only result = %#v", result.Result)
	}
	if fixture.server.currentResult.cars[0].lapCount != 0 {
		t.Fatal("cut-only lap incremented the lap counter")
	}
}

func TestLapResultTimingAndJSONMetadata(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	car := fixture.cars[0]
	car.Ping = 200
	car.Ballast = 25.5
	car.Restrictor = 80
	car.TyreCompound = "SV"
	fixture.now = fixture.server.startedAt.Add(10 * time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	state := fixture.server.currentResult.cars[0]
	if state.totalTime != 9900 {
		t.Fatalf("total time = %d, want 9900", state.totalTime)
	}
	if len(fixture.server.jsonResult.Laps) != 1 || fixture.server.jsonResult.Laps[0].Timestamp != 10000 {
		t.Fatalf("JSON timestamp/laps = %#v", fixture.server.jsonResult.Laps)
	}
	path := fixture.saveResult(t)
	result := readResultJSON(t, path)
	if result.DurationSecs != 0 || result.Events != nil {
		t.Fatalf("JSON session metadata = duration=%d events=%#v", result.DurationSecs, result.Events)
	}
	if len(result.Cars) != 2 || !reflect.DeepEqual(result.Cars[0].Driver.GuidsList, []string{""}) {
		t.Fatalf("JSON car metadata = %#v", result.Cars)
	}
	if len(result.Result) != 2 || result.Result[0].BestLap != 60000 || result.Result[0].TotalTime != 9900 {
		t.Fatalf("JSON result = %#v", result.Result)
	}
	if len(result.Laps) != 1 || result.Laps[0].BallastKG != 25.5 || result.Laps[0].Restrictor != 80 || result.Laps[0].Tyre != "SV" {
		t.Fatalf("JSON lap metadata = %#v", result.Laps)
	}
}

func TestRestartDoesNotSaveAndNextSessionSaves(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	fixture.server.RestartSession()
	if fixture.server.currentSession != 0 || fixture.server.currentResult.cars[0].lapCount != 0 || len(fixture.server.jsonResult.Laps) != 0 {
		t.Fatal("restart did not reset the current result")
	}
	if files, err := filepath.Glob(filepath.Join(fixture.server.resultsDir, "*.json")); err != nil || len(files) != 0 {
		t.Fatalf("restart saved a result: %v, %v", files, err)
	}

	fixture.now = fixture.server.startedAt.Add(2 * time.Second)
	fixture.sendLap(t, 0, 2000, 50000, 0)
	fixture.server.NextSession()
	if fixture.server.currentSession != 1 {
		t.Fatalf("next session index = %d", fixture.server.currentSession)
	}
	files, err := filepath.Glob(filepath.Join(fixture.server.resultsDir, "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("next session result files = %v, %v", files, err)
	}
	if result := readResultJSON(t, files[0]); result.Type != "PRACTICE" || len(result.Laps) != 1 {
		t.Fatalf("saved next-session result = %#v", result)
	}
}

func TestInitialStateUsesRankedResultEntries(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	fixture.now = fixture.server.startedAt.Add(time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	fixture.now = fixture.server.startedAt.Add(2 * time.Second)
	fixture.sendLap(t, 1, 1100, 55000, 0)
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, []byte{1, 0}) {
		t.Fatalf("ranking after second car = %v", got)
	}
	fixture.now = fixture.server.startedAt.Add(3 * time.Second)
	fixture.sendLap(t, 0, 2000, 50000, 0)
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, []byte{0, 1}) {
		t.Fatalf("ranking after improved lap = %v", got)
	}

	fixture.clearSent()
	if err := fixture.server.sendInitialState(fixture.clients[0]); err != nil {
		t.Fatal(err)
	}
	if len(fixture.sent[0]) != 9 {
		t.Fatalf("initial state messages = %d", len(fixture.sent[0]))
	}
	packet, err := protocol.NewPacket(fixture.sent[0][2])
	if err != nil {
		t.Fatal(err)
	}
	leaderboard, err := protocol.ReadLapCompletedServer(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if leaderboard.SessionID != 0xff || len(leaderboard.Entries) != 2 {
		t.Fatalf("initial leaderboard = %#v", leaderboard)
	}
	if leaderboard.Entries[0].SessionID != 0 || leaderboard.Entries[0].EntryU32 != 50000 || leaderboard.Entries[0].EntryU16 != 2 ||
		leaderboard.Entries[1].SessionID != 1 || leaderboard.Entries[1].EntryU32 != 55000 || leaderboard.Entries[1].EntryU16 != 1 {
		t.Fatalf("initial leaderboard entries = %#v", leaderboard.Entries)
	}
}

func TestRaceOnlySessionUsesRaceWireTypeAndOrdering(t *testing.T) {
	fixture := newResultTestFixture(t, map[string]config.SessionConfig{
		"RACE": {Name: "Race", Laps: 5, WaitTime: 0},
	})
	if got := sessionWireType(fixture.server.sessions[0]); got != resultSessionRace {
		t.Fatalf("race-only wire type = %d", got)
	}
	if fixture.server.sessions[0].WaitTime != 20000 || fixture.server.sessions[0].StartTime != 20000 {
		t.Fatalf("race wait/start = %d, %v", fixture.server.sessions[0].WaitTime, fixture.server.sessions[0].StartTime)
	}
	fixture.server.currentResult.cars[0] = sessionCarResult{bestLap: noLapTime, lapCount: 1, totalTime: 5000}
	fixture.server.currentResult.cars[1] = sessionCarResult{bestLap: noLapTime, lapCount: 2, totalTime: 9000}
	fixture.server.currentResult.sort(resultSessionRace, fixture.server.carListCars())
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, []byte{1, 0}) {
		t.Fatalf("race lap-count ordering = %v", got)
	}
	fixture.server.currentResult.cars[0] = sessionCarResult{bestLap: noLapTime, lapCount: 2, totalTime: 8000}
	fixture.server.currentResult.sort(resultSessionRace, fixture.server.carListCars())
	if got := fixture.server.currentResult.order; !reflect.DeepEqual(got, []byte{0, 1}) {
		t.Fatalf("race total-time ordering = %v", got)
	}
}

func TestRaceFinalLapCompletesCarsAndBroadcastsRaceOverOnce(t *testing.T) {
	fixture := newResultTestFixture(t, map[string]config.SessionConfig{
		"RACE": {Name: "Race", Laps: 1, WaitTime: 0},
	})
	fixture.now = fixture.server.startedAt.Add(21 * time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	if !fixture.server.currentResult.cars[0].hasCompletedLastLap || fixture.server.currentResult.cars[1].hasCompletedLastLap {
		t.Fatalf("first finisher flags = %#v, %#v", fixture.server.currentResult.cars[0], fixture.server.currentResult.cars[1])
	}
	if len(fixture.sent[0]) != 1 || len(fixture.sent[1]) != 1 || fixture.sent[0][0][0] != protocol.MsgLapCompleted {
		t.Fatalf("first finisher packets = %#v, %#v", fixture.sent[0], fixture.sent[1])
	}
	fixture.clearSent()
	fixture.sendLap(t, 0, 2000, 50000, 0)
	if len(fixture.sent[0]) != 0 || len(fixture.sent[1]) != 0 || len(fixture.server.jsonResult.Laps) != 1 {
		t.Fatal("finished car was allowed to complete another lap")
	}

	fixture.now = fixture.server.startedAt.Add(22 * time.Second)
	fixture.sendLap(t, 1, 1100, 55000, 0)
	fixture.now = fixture.server.startedAt.Add(22*time.Second + time.Millisecond)
	fixture.server.sessionStep(fixture.now)
	for clientIndex := 0; clientIndex < 2; clientIndex++ {
		packets := fixture.sent[clientIndex]
		if len(packets) != 2 || packets[0][0] != protocol.MsgLapCompleted || packets[1][0] != protocol.MsgRaceOver {
			t.Fatalf("final race packets for client %d = %#v", clientIndex, packets)
		}
		packet, err := protocol.NewPacket(packets[1])
		if err != nil {
			t.Fatal(err)
		}
		raceOver, err := protocol.ReadRaceOverServer(packet.Reader, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(raceOver.Entries) != 2 || raceOver.Entries[0].SessionID != 0 || raceOver.Entries[1].SessionID != 1 || raceOver.TrailingFlag != 0 {
			t.Fatalf("race-over packet = %#v", raceOver)
		}
	}
	if !fixture.server.hasSentRaceOverPacket || fixture.server.leaderHasCompletedLastLap {
		t.Fatal("race-over state was not retained")
	}
	fixture.clearSent()
	fixture.sendLap(t, 1, 2200, 40000, 0)
	if len(fixture.sent[0]) != 0 || len(fixture.sent[1]) != 0 {
		t.Fatal("race-over was repeated or a finished car sent another lap")
	}
}
