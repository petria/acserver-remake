package server

import (
	"reflect"
	"testing"
	"time"

	"acserver/internal/config"
)

func transitionSessions() map[string]config.SessionConfig {
	return map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
		"RACE":     {Name: "Race", Laps: 1, WaitTime: 20},
	}
}

func newTransitionFixture(t *testing.T, sessions map[string]config.SessionConfig, loop bool, inverted int) *resultTestFixture {
	t.Helper()
	fixture := newResultTestFixture(t, sessions)
	fixture.server.cfg.LoopMode = loop
	fixture.server.cfg.ReversedGridPositions = inverted
	fixture.server.currentResult.setOrder([]byte{0, 1})
	return fixture
}

func markTransitionCarsFinished(fixture *resultTestFixture) {
	for sessionID := range fixture.server.currentResult.cars {
		state := fixture.server.currentResult.cars[sessionID]
		state.hasCompletedLastLap = true
		fixture.server.currentResult.cars[sessionID] = state
	}
}

func TestNextSessionInvertedRaceThenPractice(t *testing.T) {
	fixture := newTransitionFixture(t, transitionSessions(), true, 2)
	fixture.server.currentSession = 2
	markTransitionCarsFinished(fixture)

	fixture.server.NextSession()
	if fixture.server.currentSession != 2 {
		t.Fatalf("first transition session = %d, want another race", fixture.server.currentSession)
	}
	if !fixture.server.mustInvertGrid || !fixture.server.isLastRaceInverted {
		t.Fatalf("inversion state = must=%t last=%t", fixture.server.mustInvertGrid, fixture.server.isLastRaceInverted)
	}
	if got := fixture.server.gridLocked(); !reflect.DeepEqual(got, []byte{1, 0}) {
		t.Fatalf("inverted grid = %v, want [1 0]", got)
	}

	fixture.server.NextSession()
	if fixture.server.currentSession != 0 {
		t.Fatalf("second transition session = %d, want Practice", fixture.server.currentSession)
	}
	if fixture.server.mustInvertGrid || fixture.server.isLastRaceInverted {
		t.Fatalf("state did not clear on Practice: must=%t last=%t", fixture.server.mustInvertGrid, fixture.server.isLastRaceInverted)
	}
	if got := fixture.server.gridLocked(); !reflect.DeepEqual(got, []byte{0, 1}) {
		t.Fatalf("Practice grid = %v, want [0 1]", got)
	}
}

func TestNextSessionNonLoopingStopsAfterInvertedRace(t *testing.T) {
	fixture := newTransitionFixture(t, transitionSessions(), false, 2)
	fixture.server.currentSession = 2
	stops := 0
	fixture.server.SetStopFunc(func() { stops++ })

	fixture.server.NextSession()
	if stops != 0 || fixture.server.StopRequested() {
		t.Fatalf("first inverted race requested stop: stops=%d requested=%t", stops, fixture.server.StopRequested())
	}
	if fixture.server.currentSession != 2 || !fixture.server.isLastRaceInverted {
		t.Fatalf("first transition did not select inverted race: session=%d last=%t", fixture.server.currentSession, fixture.server.isLastRaceInverted)
	}

	fixture.server.NextSession()
	if stops != 1 || !fixture.server.StopRequested() {
		t.Fatalf("final transition stop = %d/%t, want 1/true", stops, fixture.server.StopRequested())
	}
	if fixture.server.currentSession != 2 {
		t.Fatalf("stop changed session to %d", fixture.server.currentSession)
	}
}

func TestNextSessionNonLoopingNonRaceStopsImmediately(t *testing.T) {
	fixture := newTransitionFixture(t, map[string]config.SessionConfig{
		"PRACTICE": {Name: "Practice", Time: 10},
		"QUALIFY":  {Name: "Qualify", Time: 10},
	}, false, 0)
	fixture.server.currentSession = 1
	stops := 0
	fixture.server.SetStopFunc(func() { stops++ })

	fixture.server.NextSession()
	if stops != 1 || !fixture.server.StopRequested() || fixture.server.currentSession != 1 {
		t.Fatalf("non-race final transition = stops=%d requested=%t session=%d", stops, fixture.server.StopRequested(), fixture.server.currentSession)
	}
}

func TestSingleSessionRaceInversionState(t *testing.T) {
	fixture := newTransitionFixture(t, map[string]config.SessionConfig{
		"RACE": {Name: "Race", Laps: 1, WaitTime: 20},
	}, true, 2)
	markTransitionCarsFinished(fixture)

	fixture.server.NextSession()
	if fixture.server.currentSession != 0 || !fixture.server.mustInvertGrid {
		t.Fatalf("single race transition = session=%d must=%t", fixture.server.currentSession, fixture.server.mustInvertGrid)
	}
	if fixture.server.isLastRaceInverted {
		t.Fatal("single-session path unexpectedly set IsLastRaceInverted")
	}
	if got := fixture.server.gridLocked(); !reflect.DeepEqual(got, []byte{1, 0}) {
		t.Fatalf("single race grid = %v, want [1 0]", got)
	}

	// The original single-session path leaves IsLastRaceInverted false. Set
	// it explicitly to exercise the non-looping stop branch without an
	// unbounded test loop.
	fixture.server.cfg.LoopMode = false
	fixture.server.isLastRaceInverted = true
	fixture.server.NextSession()
	if !fixture.server.StopRequested() {
		t.Fatal("single race did not honor an already inverted final race")
	}
}

func TestNextSessionOverflowPanicReleasesServerLock(t *testing.T) {
	fixture := newTransitionFixture(t, transitionSessions(), true, 3)
	fixture.server.currentSession = 2
	markTransitionCarsFinished(fixture)

	panicked := false
	func() {
		defer func() {
			panicked = recover() != nil
		}()
		fixture.server.NextSession()
	}()
	if !panicked {
		t.Fatal("oversized reversed grid did not panic like the original")
	}

	unlocked := make(chan struct{})
	go func() {
		fixture.server.mu.Lock()
		fixture.server.mu.Unlock()
		close(unlocked)
	}()
	select {
	case <-unlocked:
	case <-time.After(time.Second):
		t.Fatal("server mutex remained locked after the grid panic")
	}
}

func TestRestartKeepsInversionRequest(t *testing.T) {
	fixture := newTransitionFixture(t, transitionSessions(), true, 2)
	fixture.server.currentSession = 2
	fixture.server.mustInvertGrid = true
	fixture.server.previousResults = []*sessionResult{fixture.server.currentResult}

	fixture.server.RestartSession()
	if !fixture.server.mustInvertGrid {
		t.Fatal("restart cleared MustInvertGrid")
	}
	// Restart installs a fresh result before broadcasting. Its per-car finish
	// flags are reset, so the original connected-finisher bound performs no swap.
	if got := fixture.server.gridLocked(); !reflect.DeepEqual(got, []byte{0, 1}) {
		t.Fatalf("restart grid = %v, want [0 1]", got)
	}
}
