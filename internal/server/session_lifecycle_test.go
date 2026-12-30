package server

import (
	"strings"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func setLifecycleRawSettings(t *testing.T, s *Server, input string) {
	t.Helper()
	document, err := config.ParseINI(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	s.cfg.Raw = document
}

func setLifecycleBestLap(s *Server, sessionID byte, bestLap uint32) {
	state := s.currentResult.cars[sessionID]
	state.bestLap = bestLap
	s.currentResult.cars[sessionID] = state
}

func TestSessionIsOverUsesHandshakeAndStartTime(t *testing.T) {
	fixture := newResultTestFixture(t, map[string]config.SessionConfig{
		"RACE": {Name: "Race", Time: 60, Laps: 1, WaitTime: 0, IsOpen: OpenEntryListOpenAfterStart},
	})
	s := fixture.server
	s.sessions[0].StartTime = 60000

	fixture.clients[0].HandshakeDone = false
	fixture.now = s.startedAt.Add(30 * time.Second)
	if s.sessionIsOverLocked(fixture.now) {
		t.Fatal("race ended before its start with one incomplete connection")
	}

	fixture.now = s.startedAt.Add(time.Minute)
	if !s.sessionIsOverLocked(fixture.now) {
		t.Fatal("race did not end at its start with fewer than two active cars")
	}

	fixture.clients[0].HandshakeDone = true
	if s.sessionIsOverLocked(fixture.now) {
		t.Fatal("race ended with two handshake-complete cars")
	}

	fixture.clients[1].HandshakeDone = false
	if !s.sessionIsOverLocked(fixture.now) {
		t.Fatal("handshake-incomplete car was counted as active")
	}

	empty := New(config.DefaultConfig(), nil)
	if !empty.sessionIsOverLocked(empty.startedAt) {
		t.Fatal("empty practice entry list was not considered over")
	}
	empty.sessions[0].Type = SessionQualify
	if empty.sessionIsOverLocked(empty.startedAt) {
		t.Fatal("qualify was ended by the practice empty-list rule")
	}
}

func TestPracticeExpirationDynamicDelayAndResultScreen(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	s := fixture.server
	s.sessions[0].Time = 1
	setLifecycleRawSettings(t, s, "[SERVER]\nQUALIFY_MAX_WAIT_PERC=50\nRESULT_SCREEN_TIME=10\n")
	setLifecycleBestLap(s, 0, 60000)
	setLifecycleBestLap(s, 1, 50000)
	s.currentResult.sort(resultSessionPractice, s.carListCars())
	fixture.cars[0].LastUpdate.Pos.X = 10
	s.dynOverTime = 40000

	fixture.now = s.startedAt.Add(time.Minute)
	s.sessionStep(fixture.now)
	if !s.sessions[0].sessionOverFlag || s.sessions[0].EndTime != 60000 {
		t.Fatalf("practice expiration = %#v", s.sessions[0])
	}
	if s.dynOverTime != 25000 {
		t.Fatalf("dynamic delay = %d, want 25000", s.dynOverTime)
	}
	if s.hasSentRaceOverPacket {
		t.Fatal("race-over was sent before the dynamic delay")
	}

	fixture.now = s.startedAt.Add(85*time.Second - time.Millisecond)
	s.sessionStep(fixture.now)
	if s.hasSentRaceOverPacket {
		t.Fatal("race-over was sent one millisecond early")
	}

	fixture.now = s.startedAt.Add(85 * time.Second)
	s.sessionStep(fixture.now)
	if !s.hasSentRaceOverPacket {
		t.Fatal("race-over was not sent at the dynamic delay")
	}
	for clientIndex := 0; clientIndex < 2; clientIndex++ {
		packets := fixture.sent[clientIndex]
		if len(packets) == 0 || packets[len(packets)-1][0] != protocol.MsgRaceOver {
			t.Fatalf("race-over packets for client %d = %#v", clientIndex, packets)
		}
	}

	fixture.now = s.timeAtMilliseconds(95000)
	s.sessionStep(fixture.now)
	if s.currentSession != 1 {
		t.Fatalf("session after result screen = %d, want 1", s.currentSession)
	}
}

func TestQualifyStationaryCarsShortenDelay(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	s := fixture.server
	s.sessions[0].Type = SessionQualify
	s.sessions[0].Time = 1
	setLifecycleRawSettings(t, s, "[SERVER]\nQUALIFY_MAX_WAIT_PERC=50\n")
	setLifecycleBestLap(s, 0, 60000)
	setLifecycleBestLap(s, 1, 50000)
	s.currentResult.sort(resultSessionQualify, s.carListCars())
	s.dynOverTime = 40000

	fixture.now = s.startedAt.Add(time.Minute)
	s.sessionStep(fixture.now)
	if s.dynOverTime != 1 {
		t.Fatalf("stationary delay = %d, want 1", s.dynOverTime)
	}
	fixture.now = fixture.now.Add(time.Millisecond)
	s.sessionStep(fixture.now)
	if !s.hasSentRaceOverPacket {
		t.Fatal("stationary qualify did not send race-over")
	}
}

func TestRaceWaitRejectsLapBeforeStart(t *testing.T) {
	fixture := newResultTestFixture(t, map[string]config.SessionConfig{
		"RACE": {Name: "Race", Laps: 1, WaitTime: 30},
	})
	s := fixture.server
	fixture.now = s.startedAt.Add(10 * time.Second)
	fixture.sendLap(t, 0, 1000, 60000, 0)
	if len(fixture.sent[0]) != 0 || len(fixture.sent[1]) != 0 || s.currentResult.cars[0].lapCount != 0 {
		t.Fatal("lap was accepted before the Race wait elapsed")
	}

	fixture.now = s.startedAt.Add(30 * time.Second)
	fixture.sendLap(t, 0, 2000, 60000, 0)
	if s.currentResult.cars[0].lapCount != 1 || len(fixture.sent[0]) != 1 || len(fixture.sent[1]) != 1 {
		t.Fatal("lap was not accepted when the Race start arrived")
	}
}

func TestQualifyExpirationWithEmptyEntryList(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sessions = map[string]config.SessionConfig{
		"QUALIFY": {Name: "Qualify", Time: 1},
	}
	s := New(cfg, nil)
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.startedAt = start
	s.sessionStarted = start
	s.clock = func() time.Time { return start }
	s.resultsDir = t.TempDir()
	s.resetSessionStateLocked(start)

	s.sessionStep(start.Add(time.Minute))
	if !s.sessions[0].sessionOverFlag || s.dynOverTime != 1 {
		t.Fatalf("empty qualify expiration = %#v delay=%d", s.sessions[0], s.dynOverTime)
	}
}

func TestMakeSessionsOmitsZeroTimePracticeAndQualify(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sessions = map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 0},
		"QUALIFY":  {Name: "Qualify", Time: 0},
		"RACE":     {Name: "Race", Laps: 5},
	}
	sessions := makeSessions(cfg.Sessions)
	if len(sessions) != 1 || sessions[0].Type != SessionRace || sessions[0].Laps != 5 {
		t.Fatalf("sessions = %#v, want only lap-based Race", sessions)
	}

	cfg.Sessions["PRACTICE"] = config.SessionConfig{Name: "Practice", Time: 10}
	sessions = makeSessions(cfg.Sessions)
	if len(sessions) != 2 || sessions[0].Type != SessionPractice || sessions[1].Type != SessionRace {
		t.Fatalf("sessions with nonzero Practice = %#v", sessions)
	}
}

func TestResultScreenTimeZeroUsesDefault(t *testing.T) {
	for _, test := range []struct {
		value string
		want  int
	}{
		{value: "0", want: 10},
		{value: "20", want: 20},
		{value: "60", want: 60},
	} {
		document, err := config.ParseINI(strings.NewReader("[SERVER]\nRESULT_SCREEN_TIME=" + test.value + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.DefaultConfig()
		cfg.Raw = document
		if got := resultScreenTimeSeconds(cfg); got != test.want {
			t.Errorf("RESULT_SCREEN_TIME=%s produced %d, want %d", test.value, got, test.want)
		}
	}
}

func newTimedRaceLifecycleFixture(t *testing.T, extraLap bool) *resultTestFixture {
	t.Helper()
	fixture := newResultTestFixture(t, map[string]config.SessionConfig{
		"RACE": {Name: "Race", Time: 1, Laps: 0, WaitTime: 0},
	})
	fixture.server.cfg.HasExtraLap = extraLap
	fixture.now = fixture.server.startedAt.Add(80 * time.Second)
	fixture.server.sessionStep(fixture.now)
	if !fixture.server.sessions[0].sessionOverFlag || fixture.server.sessions[0].EndTime != 0 {
		t.Fatalf("timed race expiration = %#v", fixture.server.sessions[0])
	}
	return fixture
}

func TestTimedRaceCompletionWithoutExtraLap(t *testing.T) {
	fixture := newTimedRaceLifecycleFixture(t, false)
	s := fixture.server
	fixture.sendLap(t, 0, 1000, 60000, 0)
	if !s.leaderHasCompletedLastLap || !s.currentResult.cars[0].hasCompletedLastLap || s.sessions[0].EndTime == 0 {
		t.Fatalf("first timed-race finisher = global=%t cars=%#v end=%d", s.leaderHasCompletedLastLap, s.currentResult.cars, s.sessions[0].EndTime)
	}

	fixture.sendLap(t, 1, 1100, 55000, 0)
	if !s.currentResult.cars[1].hasCompletedLastLap {
		t.Fatal("second timed-race car was rejected after the first finisher")
	}
	fixture.now = fixture.now.Add(time.Millisecond)
	s.sessionStep(fixture.now)
	if !s.hasSentRaceOverPacket {
		t.Fatal("timed race did not send race-over after all cars finished")
	}
}

func TestTimedRaceCompletionWithExtraLap(t *testing.T) {
	fixture := newTimedRaceLifecycleFixture(t, true)
	s := fixture.server
	fixture.sendLap(t, 0, 1000, 60000, 0)
	if s.targetLap != 2 || s.leaderHasCompletedLastLap || s.sessions[0].EndTime != 0 {
		t.Fatalf("extra-lap target = %d global=%t end=%d", s.targetLap, s.leaderHasCompletedLastLap, s.sessions[0].EndTime)
	}

	fixture.sendLap(t, 1, 1100, 55000, 0)
	if s.leaderHasCompletedLastLap || s.sessions[0].EndTime != 0 {
		t.Fatal("extra-lap race ended before the target lap")
	}

	fixture.now = fixture.now.Add(time.Millisecond)
	fixture.sendLap(t, 0, 2000, 50000, 0)
	if !s.leaderHasCompletedLastLap || !s.currentResult.cars[0].hasCompletedLastLap || s.sessions[0].EndTime == 0 {
		t.Fatal("target lap did not complete the timed race")
	}

	fixture.sendLap(t, 1, 2200, 40000, 0)
	if !s.currentResult.cars[1].hasCompletedLastLap {
		t.Fatal("second car did not inherit the completed leader state")
	}
	fixture.now = fixture.now.Add(time.Millisecond)
	s.sessionStep(fixture.now)
	if !s.hasSentRaceOverPacket {
		t.Fatal("extra-lap timed race did not send race-over")
	}
}

func TestPracticeCutLapAfterEndTimeIsRejected(t *testing.T) {
	fixture := newResultTestFixture(t, practiceResultSessions())
	s := fixture.server
	s.sessions[0].EndTime = 1000
	fixture.now = s.startedAt.Add(2 * time.Second)
	fixture.sendLap(t, 0, 1000, 50000, 1)
	if len(fixture.sent[0]) != 0 || len(fixture.sent[1]) != 0 || len(s.jsonResult.Laps) != 0 {
		t.Fatal("cut lap after EndTime was broadcast or saved")
	}
	if !s.currentResult.cars[0].hasCompletedLastLap {
		t.Fatal("cut lap after EndTime did not mark the car completed")
	}
}

func TestRaceOverBroadcastDoesNotHoldServerLock(t *testing.T) {
	fixture := newTimedRaceLifecycleFixture(t, false)
	s := fixture.server
	fixture.sendLap(t, 0, 1000, 60000, 0)
	fixture.sendLap(t, 1, 1100, 55000, 0)
	for _, client := range fixture.clients {
		client.Send = func([]byte) error {
			_ = s.CurrentSession()
			_ = s.ConnectedCarCount()
			return nil
		}
	}
	fixture.now = fixture.now.Add(time.Millisecond)
	done := make(chan struct{})
	go func() {
		s.sessionStep(fixture.now)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("race-over callback deadlocked on the server lock")
	}
}

func TestResultCarsHonorMaxClientsAndBlankGUID(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MaxClients = 1
	cfg.Sessions = practiceResultSessions()
	s := New(cfg, []config.Entry{
		{Index: 0, GUID: "", DriverName: "Blank"},
		{Index: 1, GUID: "guid-b", DriverName: "Other"},
	})
	cars := s.carListCars()
	if len(cars) != 1 || cars[0].sessionID != 0 {
		t.Fatalf("car list beyond MAX_CLIENTS = %#v", cars)
	}
	if _, ok := s.cars["\x00entry-0"]; !ok {
		t.Fatal("blank GUID did not receive a stable internal key")
	}
	if _, ok := s.currentResult.cars[0]; !ok {
		t.Fatal("blank-GUID car is missing from the result")
	}
	if _, ok := s.currentResult.cars[1]; ok {
		t.Fatal("car beyond MAX_CLIENTS was added to the result")
	}
}
