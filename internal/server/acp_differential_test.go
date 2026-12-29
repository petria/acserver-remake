package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"acserver/internal/testutil/acp"
)

type differentialScenario struct {
	name    string
	clients int
}

func TestACPDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	configPath := os.Getenv("AC_TEST_CONFIG")
	entryListPath := os.Getenv("AC_TEST_ENTRY_LIST")
	if originalBinary == "" || remakeBinary == "" || configPath == "" || entryListPath == "" {
		t.Skip("differential test requires AC_ORIGINAL_BINARY, AC_REMAKE_BINARY, AC_TEST_CONFIG, and AC_TEST_ENTRY_LIST")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	scenarios := []differentialScenario{
		{name: acp.ScenarioJoin, clients: 1},
		{name: acp.ScenarioUpdates, clients: 1},
		{name: acp.ScenarioChat, clients: 1},
		{name: acp.ScenarioReconnect, clients: 1},
		{name: acp.ScenarioMulti, clients: 2},
	}
	reports := make([]acp.Report, 0, len(scenarios))
	for _, scenario := range scenarios {
		report, err := runDifferentialScenario(ctx, scenario, originalBinary, remakeBinary, configPath, entryListPath)
		if err != nil {
			t.Fatal(err)
		}
		reports = append(reports, report)
	}
	reportPath := os.Getenv("AC_TEST_REPORT")
	if reportPath == "" {
		_, filename, _, _ := runtime.Caller(0)
		repositoryRoot := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
		reportPath = filepath.Join(repositoryRoot, "test-results", "acp-differential.json")
	}
	if err := acp.WriteReport(reportPath, reports); err != nil {
		t.Fatal(err)
	}
	for _, report := range reports {
		if len(report.Differences) > 0 {
			t.Errorf("scenario %s has %d differences; report %s", report.Scenario, len(report.Differences), reportPath)
		}
	}
}

func runDifferentialScenario(ctx context.Context, scenario differentialScenario, originalBinary, remakeBinary, configPath, entryListPath string) (acp.Report, error) {
	originalPorts, err := acp.AllocatePorts()
	if err != nil {
		return acp.Report{}, err
	}
	original, err := acp.StartServer(ctx, acp.ProcessSpec{
		Binary:        originalBinary,
		ConfigPath:    configPath,
		EntryListPath: entryListPath,
	}, originalPorts)
	if err != nil {
		return acp.Report{}, fmt.Errorf("start original server: %w", err)
	}
	defer original.Close()

	remakePorts, err := acp.AllocatePorts()
	if err != nil {
		return acp.Report{}, err
	}
	remake, err := acp.StartServer(ctx, acp.ProcessSpec{
		Binary:        remakeBinary,
		ConfigPath:    configPath,
		EntryListPath: entryListPath,
	}, remakePorts)
	if err != nil {
		return acp.Report{}, fmt.Errorf("start remake server: %w", err)
	}
	defer remake.Close()

	originalResult, _ := acp.RunScenario(ctx, scenario.name, runningServerDialer(original), scenario.clients)
	remakeResult, _ := acp.RunScenario(ctx, scenario.name, runningServerDialer(remake), scenario.clients)
	return acp.CompareResults(originalResult, remakeResult), nil
}

func runningServerDialer(server *acp.RunningServer) acp.DialFunc {
	return func(ctx context.Context) (*acp.Client, error) {
		return acp.DialContext(ctx, server.TCPAddress, server.UDPAddress)
	}
}
