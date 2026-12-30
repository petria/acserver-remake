package acp

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestLiveServerScenarios runs the synthetic ACP client against an already
// running server. It is skipped unless ACP_LIVE_TCP and ACP_LIVE_UDP are set.
func TestLiveServerScenarios(t *testing.T) {
	tcpAddress := os.Getenv("ACP_LIVE_TCP")
	udpPortText := os.Getenv("ACP_LIVE_UDP")
	if tcpAddress == "" && udpPortText == "" {
		t.Skip("set ACP_LIVE_TCP and ACP_LIVE_UDP to run against a live server")
	}
	if tcpAddress == "" || udpPortText == "" {
		t.Fatal("ACP_LIVE_TCP and ACP_LIVE_UDP must be set together")
	}
	udpPort, err := strconv.Atoi(udpPortText)
	if err != nil || udpPort < 1 || udpPort > 65535 {
		t.Fatalf("invalid ACP_LIVE_UDP %q", udpPortText)
	}
	udpServer := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: udpPort}
	dial := func(ctx context.Context) (*Client, error) {
		return DialContext(ctx, tcpAddress, udpServer)
	}

	for _, scenario := range ScenarioNames() {
		switch scenario {
		case ScenarioReconnectImmediate, ScenarioExpiration, ScenarioRaceStart, ScenarioSingleRace,
			ScenarioReversedGrid, ScenarioReversedGridMulti, ScenarioReversedGridMultiPartial,
			ScenarioReversedGridMultiTwoPartial, ScenarioReversedGridMultiFullSlots,
			ScenarioReversedGridSingleSlot, ScenarioReversedGridOverSlots, ScenarioReversedGridDisconnect,
			ScenarioReversedGridPartial:
			// These probes require isolated configuration or are timing diagnostics.
			continue
		}
		t.Run(scenario, func(t *testing.T) {
			clientCount := 1
			if scenario == ScenarioMulti || scenario == ScenarioGrid || scenario == ScenarioKick || scenario == ScenarioDisconnect || scenario == ScenarioRestartRanking {
				clientCount = 2
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			result, err := RunScenario(ctx, scenario, dial, clientCount)
			if err != nil {
				t.Fatalf("scenario %s failed: %v; transcript = %#v", scenario, err, result.Events)
			}
			if len(result.Events) == 0 {
				t.Fatalf("scenario %s produced no transcript events", scenario)
			}
		})
	}
}
