package acp

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

func TestRunScenarioValidation(t *testing.T) {
	if _, err := RunScenario(context.Background(), ScenarioJoin, nil, 1); err == nil {
		t.Fatal("expected nil dial error")
	}
	if _, err := RunScenario(context.Background(), ScenarioJoin, func(context.Context) (*Client, error) {
		return nil, nil
	}, 0); err == nil {
		t.Fatal("expected client count error")
	}
	if _, err := RunScenario(context.Background(), "unknown", func(context.Context) (*Client, error) {
		return nil, nil
	}, 1); err == nil {
		t.Fatal("expected unknown scenario error")
	}
	if _, err := RunScenario(context.Background(), ScenarioSingleRace, func(context.Context) (*Client, error) {
		return nil, nil
	}, 1); err == nil {
		t.Fatal("expected single-race client count error")
	}
}

func TestScenarioNamesAreRecognized(t *testing.T) {
	for _, scenario := range ScenarioNames() {
		recognized := false
		for _, clientCount := range []int{1, 2, 3} {
			_, err := RunScenario(context.Background(), scenario, func(context.Context) (*Client, error) {
				return nil, errors.New("dial called")
			}, clientCount)
			if err == nil {
				t.Fatalf("scenario %s with %d clients unexpectedly succeeded", scenario, clientCount)
			}
			if !strings.Contains(err.Error(), "unknown scenario") {
				recognized = true
				break
			}
		}
		if !recognized {
			t.Errorf("scenario %s is not recognized by RunScenario", scenario)
		}
	}
}

func TestRewriteINI(t *testing.T) {
	input := []byte("[SERVER]\nTCP_PORT=9600\nNAME=Test\n[PRACTICE]\nTIME=10\n")
	output, err := rewriteINI(input, map[string]string{
		"TCP_PORT":       "12000",
		"UDP_PORT":       "12001",
		"ADMIN_PASSWORD": TestAdminPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	document, err := config.ParseINI(strings.NewReader(string(output)))
	if err != nil {
		t.Fatal(err)
	}
	for key, expected := range map[string]string{
		"TCP_PORT":       "12000",
		"UDP_PORT":       "12001",
		"ADMIN_PASSWORD": TestAdminPassword,
		"NAME":           "Test",
	} {
		if value, ok := document.Get("SERVER", key); !ok || value != expected {
			t.Errorf("%s = %q, %t; want %q", key, value, ok, expected)
		}
	}
	if value, _ := document.Get("PRACTICE", "TIME"); value != "10" {
		t.Fatalf("practice time = %q", value)
	}
}

func TestCompareResultsNormalizesDynamicPayloads(t *testing.T) {
	weather := func(ambient byte, graphics string) Event {
		payload, err := protocol.MarshalWeatherMessage(&protocol.WeatherMessage{
			Ambient: ambient, Road: ambient + 1, Graphics: graphics, WindSpeed: 4, WindDirection: -2,
		})
		if err != nil {
			t.Fatal(err)
		}
		return Event{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: payload[0], Length: len(payload), Payload: hex.EncodeToString(payload)}
	}
	original := Result{Scenario: ScenarioJoin, Events: []Event{
		{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x40, Length: 4, Payload: "40000201"},
		weather(15, "3_clear"),
	}}
	remake := Result{Scenario: ScenarioJoin, Events: []Event{
		{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x40, Length: 4, Payload: "40000201"},
		weather(20, "7_heavy_clouds"),
	}}
	if report := CompareResults(original, remake); len(report.Differences) != 0 {
		t.Fatalf("unexpected differences = %#v", report.Differences)
	}
	remake.Events[0].Payload = "40000202"
	if report := CompareResults(original, remake); len(report.Differences) == 0 {
		t.Fatal("expected fixed-payload difference")
	}
}

func TestCompareResultsKeepsMalformedDynamicPayloadVisible(t *testing.T) {
	original := Result{Scenario: ScenarioJoin, Events: []Event{{
		Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x3E, Length: 2, Payload: "3e01",
	}}}
	remake := Result{Scenario: ScenarioJoin, Events: []Event{{
		Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x3E, Length: 2, Payload: "3e02",
	}}}
	if report := CompareResults(original, remake); len(report.Differences) == 0 {
		t.Fatal("malformed dynamic payloads were hidden")
	}
}

func TestCompareResultsSeparatesRaceStartTimingDifferences(t *testing.T) {
	packet, err := protocol.MarshalRaceStartMessage(&protocol.RaceStartMessage{SessionStart: 10, Now: 20, Ping: 3})
	if err != nil {
		t.Fatal(err)
	}
	event := Event{Client: 0, Direction: "server-to-client", Transport: "UDP", ID: packet[0], Length: len(packet), Payload: hex.EncodeToString(packet)}
	original := Result{Scenario: ScenarioUpdates, Events: []Event{event}}
	remake := Result{Scenario: ScenarioUpdates}
	report := CompareResults(original, remake)
	if len(report.Differences) != 0 {
		t.Fatalf("timing packet became a semantic difference: %#v", report.Differences)
	}
	if len(report.TimingDifferences) != 1 {
		t.Fatalf("timing differences = %#v", report.TimingDifferences)
	}
}

func TestCompareResultsSeparatesPingAndTimeSyncTimingDifferences(t *testing.T) {
	ping, err := protocol.MarshalPingMessage(&protocol.PingMessage{Time: 10, CurrentPing: 2})
	if err != nil {
		t.Fatal(err)
	}
	sync, err := protocol.MarshalTimeSyncMessage(&protocol.TimeSyncMessage{ServerTime: 10, ClientTime: 20})
	if err != nil {
		t.Fatal(err)
	}
	original := Result{Scenario: ScenarioTimeSync, Events: []Event{
		{Client: 0, Direction: "server-to-client", Transport: "UDP", ID: ping[0], Length: len(ping), Payload: hex.EncodeToString(ping)},
		{Client: 0, Direction: "client-to-server", Transport: "UDP", ID: sync[0], Length: len(sync), Payload: hex.EncodeToString(sync)},
	}}
	report := CompareResults(original, Result{Scenario: ScenarioTimeSync})
	if len(report.Differences) != 0 {
		t.Fatalf("asynchronous synchronization became a semantic difference: %#v", report.Differences)
	}
	if len(report.TimingDifferences) != 2 {
		t.Fatalf("timing differences = %#v, want two", report.TimingDifferences)
	}
}

func TestCompareResultsNormalizesErrorAddresses(t *testing.T) {
	original := Result{Scenario: ScenarioJoin, Error: "read tcp 127.0.0.1:10001->127.0.0.1:10002: i/o timeout"}
	remake := Result{Scenario: ScenarioJoin, Error: "read tcp 127.0.0.1:20001->127.0.0.1:20002: i/o timeout"}
	if report := CompareResults(original, remake); len(report.Differences) != 0 {
		t.Fatalf("unexpected error differences = %#v", report.Differences)
	}
}

func TestCompareResultsDetectsCausalOrdering(t *testing.T) {
	first := Event{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x47, Length: 2, Payload: "4701"}
	second := Event{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x47, Length: 2, Payload: "4702"}
	original := Result{Scenario: ScenarioChat, Events: []Event{first, second}}
	remake := Result{Scenario: ScenarioChat, Events: []Event{second, first}}
	if report := CompareResults(original, remake); len(report.Differences) == 0 {
		t.Fatal("reordered packets were hidden by multiset comparison")
	}
}

func TestCompareResultsIgnoresCrossClientSchedulingOrder(t *testing.T) {
	first := Event{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x47, Length: 2, Payload: "4701"}
	second := Event{Client: 1, Direction: "server-to-client", Transport: "TCP", ID: 0x47, Length: 2, Payload: "4702"}
	original := Result{Scenario: ScenarioMulti, Events: []Event{first, second}}
	remake := Result{Scenario: ScenarioMulti, Events: []Event{second, first}}
	if report := CompareResults(original, remake); len(report.Differences) != 0 {
		t.Fatalf("cross-client scheduling caused differences: %#v", report.Differences)
	}
}

func TestCompareResultsHandshakeNormalizationKeepsSemanticFields(t *testing.T) {
	original := Result{Scenario: ScenarioJoin, Events: []Event{comparisonHandshakeEvent(t, 0, 0.5)}}
	dynamicOnly := Result{Scenario: ScenarioJoin, Events: []Event{comparisonHandshakeEvent(t, 0, 0.9)}}
	if report := CompareResults(original, dynamicOnly); len(report.Differences) != 0 {
		t.Fatalf("dynamic handshake fields caused differences: %#v", report.Differences)
	}
	semanticChange := Result{Scenario: ScenarioJoin, Events: []Event{comparisonHandshakeEvent(t, 1, 0.9)}}
	if report := CompareResults(original, semanticChange); len(report.Differences) == 0 {
		t.Fatal("spawn-position change was hidden")
	}
}

func TestCompareResultsSessionAndLapNormalization(t *testing.T) {
	session := func(grip float32, delta int64, grid []byte) Event {
		payload, err := protocol.MarshalSessionInfo(&protocol.SessionInfo{
			Name: "Practice", Index: 0, Type: 1, Time: 10, DynamicGrip: grip,
			Grid: grid, TimeDelta: delta,
		})
		if err != nil {
			t.Fatal(err)
		}
		return Event{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: payload[0], Length: len(payload), Payload: hex.EncodeToString(payload)}
	}
	originalSession := Result{Scenario: ScenarioSession, Events: []Event{session(0.5, 100, []byte{0, 1})}}
	dynamicSession := Result{Scenario: ScenarioSession, Events: []Event{session(0.9, 200, []byte{0, 1})}}
	if report := CompareResults(originalSession, dynamicSession); len(report.Differences) != 0 {
		t.Fatalf("dynamic session fields caused differences: %#v", report.Differences)
	}
	changedGrid := Result{Scenario: ScenarioSession, Events: []Event{session(0.9, 200, []byte{0, 2})}}
	if report := CompareResults(originalSession, changedGrid); len(report.Differences) == 0 {
		t.Fatal("session-grid change was hidden")
	}

	lap := func(lapTime uint32, trailing float32) Event {
		payload, err := protocol.MarshalLapCompletedServer(&protocol.LapCompletedServer{
			SessionID: 0, LapTime: lapTime, Count: 1,
			Entries:       []protocol.LapResultEntry{{SessionID: 0, EntryU32: lapTime}},
			TrailingFloat: trailing,
		})
		if err != nil {
			t.Fatal(err)
		}
		return Event{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: payload[0], Length: len(payload), Payload: hex.EncodeToString(payload)}
	}
	originalLap := Result{Scenario: ScenarioLaps, Events: []Event{lap(60000, 0.5)}}
	dynamicLap := Result{Scenario: ScenarioLaps, Events: []Event{lap(60000, 0.9)}}
	if report := CompareResults(originalLap, dynamicLap); len(report.Differences) != 0 {
		t.Fatalf("dynamic lap fields caused differences: %#v", report.Differences)
	}
	changedLap := Result{Scenario: ScenarioLaps, Events: []Event{lap(50000, 0.9)}}
	if report := CompareResults(originalLap, changedLap); len(report.Differences) == 0 {
		t.Fatal("lap-time change was hidden")
	}
}

func TestCompareResultsNormalizesRaceTotalTimeOnly(t *testing.T) {
	lapEvent := func(sessionType byte, totalTime uint32) Event {
		packet, err := protocol.MarshalLapCompletedServer(&protocol.LapCompletedServer{
			SessionID: 0,
			LapTime:   60000,
			Count:     1,
			Entries: []protocol.LapResultEntry{{
				SessionID: 0,
				EntryU32:  totalTime,
				EntryU16:  1,
				EntryFlag: 1,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return Event{
			Client: 0, Direction: "server-to-client", Transport: "TCP", ID: packet[0],
			Length: len(packet), Payload: hex.EncodeToString(packet),
			SessionType: sessionType, SessionTypeSet: true,
		}
	}

	original := Result{Scenario: ScenarioReversedGrid, Events: []Event{lapEvent(3, 1000)}}
	remake := Result{Scenario: ScenarioReversedGrid, Events: []Event{lapEvent(3, 2000)}}
	if report := CompareResults(original, remake); len(report.Differences) != 0 {
		t.Fatalf("race clock difference became semantic: %#v", report.Differences)
	}

	original = Result{Scenario: ScenarioGrid, Events: []Event{lapEvent(1, 1000)}}
	remake = Result{Scenario: ScenarioGrid, Events: []Event{lapEvent(1, 2000)}}
	if report := CompareResults(original, remake); len(report.Differences) == 0 {
		t.Fatal("practice best-lap difference was hidden")
	}

	raceOverEvent := func(sessionType byte, totalTime uint32, lapCount uint16) Event {
		packet, err := protocol.MarshalRaceOverServer(&protocol.RaceOverServer{
			Entries: []protocol.RaceOverEntry{{
				SessionID: 0, EntryU32: totalTime, EntryU16: lapCount,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return Event{
			Client: 0, Direction: "server-to-client", Transport: "TCP", ID: packet[0],
			Length: len(packet), Payload: hex.EncodeToString(packet),
			SessionType: sessionType, SessionTypeSet: true,
		}
	}

	original = Result{Scenario: ScenarioReversedGrid, Events: []Event{raceOverEvent(3, 1000, 1)}}
	remake = Result{Scenario: ScenarioReversedGrid, Events: []Event{raceOverEvent(3, 2000, 1)}}
	if report := CompareResults(original, remake); len(report.Differences) != 0 {
		t.Fatalf("race-over clock difference became semantic: %#v", report.Differences)
	}
	remake = Result{Scenario: ScenarioReversedGrid, Events: []Event{raceOverEvent(3, 2000, 2)}}
	if report := CompareResults(original, remake); len(report.Differences) == 0 {
		t.Fatal("race-over lap-count difference was hidden")
	}
	original = Result{Scenario: ScenarioGrid, Events: []Event{raceOverEvent(1, 1000, 1)}}
	remake = Result{Scenario: ScenarioGrid, Events: []Event{raceOverEvent(1, 2000, 1)}}
	if report := CompareResults(original, remake); len(report.Differences) == 0 {
		t.Fatal("non-race race-over value difference was hidden")
	}
}

func comparisonHandshakeEvent(t *testing.T, spawn byte, grip float32) Event {
	t.Helper()
	w := protocol.NewWriter()
	_ = w.WriteByte(protocol.MsgHandshake)
	if err := w.WriteStringW("server"); err != nil {
		t.Fatal(err)
	}
	w.WriteUint16(9600)
	_ = w.WriteByte(18)
	for _, value := range []string{"track", "", "car", "skin"} {
		if err := w.WriteString(value); err != nil {
			t.Fatal(err)
		}
	}
	w.WriteFloat32(48)
	w.WriteInt16(2)
	for range 6 {
		_ = w.WriteByte(0)
	}
	for range 3 {
		w.WriteFloat32(1)
	}
	_ = w.WriteByte(0)
	_ = w.WriteByte(5)
	w.WriteUint32(0)
	w.WriteUint32(0)
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	w.WriteInt16(0)
	w.WriteInt16(0)
	w.WriteInt16(0)
	_ = w.WriteByte(0)
	_ = w.WriteByte(0)
	if err := w.WriteString("Practice"); err != nil {
		t.Fatal(err)
	}
	_ = w.WriteByte(0)
	_ = w.WriteByte(1)
	w.WriteUint16(10)
	w.WriteUint16(0)
	w.WriteFloat32(grip)
	_ = w.WriteByte(spawn)
	w.WriteInt64(0)
	_ = w.WriteByte(0)
	if err := w.WriteString("SV"); err != nil {
		t.Fatal(err)
	}
	w.WriteUint32(1)
	w.WriteUint32(2)
	payload := w.Bytes()
	return Event{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: payload[0], Length: len(payload), Payload: hex.EncodeToString(payload)}
}
