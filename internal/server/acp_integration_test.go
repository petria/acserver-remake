package server

import (
	"context"
	"testing"

	"acserver/internal/config"
	"acserver/internal/testutil/acp"
)

func newACPScenarioNetwork(t *testing.T) *loopbackTestServer {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Name = "ACP Test Server"
	cfg.AdminPassword = acp.TestAdminPassword
	cfg.PickupModeEnabled = true
	cfg.MaxClients = 18
	entries := []config.Entry{
		{Index: 0, Model: "bmw_m3_e30", Skin: "test_skin"},
		{Index: 1, Model: "bmw_m3_e30", Skin: "test_skin"},
	}
	return startLoopbackTestServer(t, New(cfg, entries))
}

func acpScenarioDialer(network *loopbackTestServer) acp.DialFunc {
	return func(ctx context.Context) (*acp.Client, error) {
		return acp.DialContext(ctx, network.tcpAddr, network.udpAddr)
	}
}

func TestACPScenarios(t *testing.T) {
	tests := []struct {
		name    string
		clients int
	}{
		{name: acp.ScenarioJoin, clients: 1},
		{name: acp.ScenarioUpdates, clients: 1},
		{name: acp.ScenarioChat, clients: 1},
		{name: acp.ScenarioReconnect, clients: 1},
		{name: acp.ScenarioMulti, clients: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			network := newACPScenarioNetwork(t)
			result, err := acp.RunScenario(context.Background(), test.name, acpScenarioDialer(network), test.clients)
			if err != nil {
				t.Fatalf("scenario failed: %v; transcript = %#v", err, result)
			}
			if result.Error != "" {
				t.Fatalf("scenario error = %q", result.Error)
			}
			if len(result.Events) == 0 {
				t.Fatal("scenario produced no transcript events")
			}
		})
	}
}
