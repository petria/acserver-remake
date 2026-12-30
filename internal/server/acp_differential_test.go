package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"acserver/internal/config"
	"acserver/internal/testutil/acp"
)

type differentialScenario struct {
	name          string
	clients       int
	entryListCars int
	configValues  map[string]map[string]string
}

func TestACPDifferential(t *testing.T) {
	originalBinary := os.Getenv("AC_ORIGINAL_BINARY")
	remakeBinary := os.Getenv("AC_REMAKE_BINARY")
	configPath := os.Getenv("AC_TEST_CONFIG")
	entryListPath := os.Getenv("AC_TEST_ENTRY_LIST")
	if originalBinary == "" || remakeBinary == "" || configPath == "" || entryListPath == "" {
		t.Skip("differential test requires AC_ORIGINAL_BINARY, AC_REMAKE_BINARY, AC_TEST_CONFIG, and AC_TEST_ENTRY_LIST")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	scenarios := []differentialScenario{
		{name: acp.ScenarioJoin, clients: 1},
		{name: acp.ScenarioUpdates, clients: 1},
		{name: acp.ScenarioChat, clients: 1},
		{name: acp.ScenarioReconnect, clients: 1},
		{name: acp.ScenarioReconnectImmediate, clients: 1},
		{name: acp.ScenarioMulti, clients: 2},
		{name: acp.ScenarioGrid, clients: 2},
		{name: acp.ScenarioCarLists, clients: 1},
		{name: acp.ScenarioSession, clients: 1},
		{name: acp.ScenarioLaps, clients: 1},
		{name: acp.ScenarioKick, clients: 2},
		{name: acp.ScenarioDisconnect, clients: 2},
		{name: acp.ScenarioTimeSync, clients: 1},
		{name: acp.ScenarioExpiration, clients: 1, configValues: map[string]map[string]string{
			"PRACTICE": {"TIME": "0"},
		}},
		{name: acp.ScenarioRaceStart, clients: 1, configValues: map[string]map[string]string{
			"RACE": {"WAIT_TIME": "20", "LAPS": "1"},
		}},
		{name: acp.ScenarioSingleRace, clients: 2, configValues: map[string]map[string]string{
			"SERVER":   {"LOOP_MODE": "0", "REVERSED_GRID_RACE_POSITIONS": "2"},
			"PRACTICE": {"TIME": "0"},
			"QUALIFY":  {"TIME": "0"},
			"RACE":     {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGrid, clients: 2, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "2"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGridMulti, clients: 3, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "2", "MAX_CLIENTS": "3"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGridMultiPartial, clients: 3, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "3", "MAX_CLIENTS": "3"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGridMultiTwoPartial, clients: 3, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "3", "MAX_CLIENTS": "3"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGridMultiFullSlots, clients: 3, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "3", "MAX_CLIENTS": "3"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGridSingleSlot, clients: 2, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "1"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGridOverSlots, clients: 2, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "MAX_CLIENTS": "2", "REVERSED_GRID_RACE_POSITIONS": "3"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}, entryListCars: 2},
		{name: acp.ScenarioReversedGridDisconnect, clients: 2, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "2"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioReversedGridPartial, clients: 2, configValues: map[string]map[string]string{
			"SERVER": {"LOOP_MODE": "1", "REVERSED_GRID_RACE_POSITIONS": "2"},
			"RACE":   {"WAIT_TIME": "20", "LAPS": "1", "RESULT_SCREEN_TIME": "100"},
		}},
		{name: acp.ScenarioRestartRanking, clients: 2},
	}
	if filter := os.Getenv("AC_TEST_SCENARIOS"); filter != "" {
		allowed := make(map[string]bool)
		for _, name := range strings.Split(filter, ",") {
			allowed[name] = true
		}
		filtered := make([]differentialScenario, 0, len(scenarios))
		for _, scenario := range scenarios {
			if allowed[scenario.name] {
				filtered = append(filtered, scenario)
			}
		}
		scenarios = filtered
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
			if report.Scenario == acp.ScenarioReconnectImmediate {
				t.Logf("scenario %s has %d immediate-EOF diagnostic differences; report %s", report.Scenario, len(report.Differences), reportPath)
				continue
			}
			t.Errorf("scenario %s has %d differences; report %s", report.Scenario, len(report.Differences), reportPath)
		}
	}
}

func runDifferentialScenario(ctx context.Context, scenario differentialScenario, originalBinary, remakeBinary, configPath, entryListPath string) (acp.Report, error) {
	scenarioEntryListPath := entryListPath
	entryListCars := scenario.entryListCars
	if entryListCars == 0 && scenario.clients > 2 {
		entryListCars = scenario.clients
	}
	if entryListCars > 0 {
		var err error
		scenarioEntryListPath, err = writeEntryListForClients(entryListPath, entryListCars)
		if err != nil {
			return acp.Report{}, fmt.Errorf("create entry list for %s: %w", scenario.name, err)
		}
		defer os.Remove(scenarioEntryListPath)
	}
	assetDirectory, err := filepath.Abs(filepath.Dir(originalBinary))
	if err != nil {
		return acp.Report{}, fmt.Errorf("resolve original asset directory: %w", err)
	}
	originalRuntime, err := acp.PrepareRuntimeDirectory(assetDirectory)
	if err != nil {
		return acp.Report{}, err
	}
	defer os.RemoveAll(originalRuntime)
	remakeRuntime, err := acp.PrepareRuntimeDirectory(assetDirectory)
	if err != nil {
		return acp.Report{}, err
	}
	defer os.RemoveAll(remakeRuntime)

	originalPorts, err := acp.AllocatePorts()
	if err != nil {
		return acp.Report{}, err
	}
	original, err := acp.StartServer(ctx, acp.ProcessSpec{
		Binary:           originalBinary,
		ConfigPath:       configPath,
		EntryListPath:    scenarioEntryListPath,
		WorkingDirectory: originalRuntime,
		ConfigValues:     scenario.configValues,
	}, originalPorts)
	if err != nil {
		return acp.Report{}, fmt.Errorf("start original server: %w", err)
	}
	defer original.Close()

	// Run each server only for its own scenario. Starting both upfront lets
	// the second server age during the first scenario and creates false
	// ping and race-start timing differences.
	originalResult, _ := acp.RunScenario(ctx, scenario.name, runningServerDialer(original), scenario.clients)
	if strings.Contains(originalResult.Error, "EOF") {
		// Let the original runtime flush a panic before stopping the process.
		time.Sleep(250 * time.Millisecond)
	}
	_ = original.Close()

	remakePorts, err := acp.AllocatePorts()
	if err != nil {
		return acp.Report{}, err
	}
	remake, err := acp.StartServer(ctx, acp.ProcessSpec{
		Binary:           remakeBinary,
		ConfigPath:       configPath,
		EntryListPath:    scenarioEntryListPath,
		WorkingDirectory: remakeRuntime,
		ConfigValues:     scenario.configValues,
	}, remakePorts)
	if err != nil {
		return acp.Report{}, fmt.Errorf("start remake server: %w", err)
	}
	defer remake.Close()

	remakeResult, _ := acp.RunScenario(ctx, scenario.name, runningServerDialer(remake), scenario.clients)
	if strings.Contains(remakeResult.Error, "EOF") {
		// Let the remake runtime flush a panic before stopping the process.
		time.Sleep(250 * time.Millisecond)
	}
	_ = remake.Close()
	if scenario.name == acp.ScenarioRaceStart {
		for _, result := range []acp.Result{originalResult, remakeResult} {
			found := false
			for _, event := range result.Events {
				if event.Direction == "server-to-client" && event.Transport == "UDP" && event.ID == 0x57 {
					found = true
					break
				}
			}
			if !found {
				return acp.Report{}, fmt.Errorf("scenario %s did not receive a race-start packet", scenario.name)
			}
		}
	}
	if scenario.name == acp.ScenarioTimeSync {
		for _, result := range []acp.Result{originalResult, remakeResult} {
			pings, syncs := 0, 0
			for _, event := range result.Events {
				if event.Transport != "UDP" {
					continue
				}
				if event.Direction == "server-to-client" && event.ID == 0xF9 {
					pings++
				}
				if event.Direction == "client-to-server" && event.ID == 0xF8 {
					syncs++
				}
			}
			if pings < 2 || syncs < 2 {
				return acp.Report{}, fmt.Errorf("scenario %s received %d pings and %d time-sync responses", scenario.name, pings, syncs)
			}
		}
	}
	report := acp.CompareResults(originalResult, remakeResult)
	return report, nil
}

func writeEntryListForClients(path string, count int) (string, error) {
	entries, err := config.LoadEntryList(path)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", fmt.Errorf("entry list %s has no cars", path)
	}
	file, err := os.CreateTemp("", "acp-entry-list-*.ini")
	if err != nil {
		return "", err
	}
	name := file.Name()
	failed := true
	defer func() {
		_ = file.Close()
		if failed {
			_ = os.Remove(name)
		}
	}()
	for i := 0; i < count; i++ {
		entry := entries[i%len(entries)]
		spectator := 0
		if entry.SpectatorMode {
			spectator = 1
		}
		if _, err := fmt.Fprintf(file, "[CAR_%d]\nMODEL=%s\nSKIN=%s\nSPECTATOR_MODE=%d\nDRIVERNAME=\nTEAM=\nGUID=\nBALLAST=%g\nRESTRICTOR=%g\n", i, entry.Model, entry.Skin, spectator, entry.Ballast, entry.Restrictor); err != nil {
			return "", err
		}
		if entry.FixedSetup != "" {
			if _, err := fmt.Fprintf(file, "FIXED_SETUP=%s\n", entry.FixedSetup); err != nil {
				return "", err
			}
		}
		if _, err := fmt.Fprintln(file); err != nil {
			return "", err
		}
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	failed = false
	return name, nil
}

func runningServerDialer(server *acp.RunningServer) acp.DialFunc {
	return func(ctx context.Context) (*acp.Client, error) {
		return acp.DialContext(ctx, server.TCPAddress, server.UDPAddress)
	}
}
