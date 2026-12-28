package acp

import (
	"context"
	"strings"
	"testing"

	"acserver/internal/config"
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
	original := Result{Scenario: ScenarioJoin, Events: []Event{
		{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x40, Length: 4, Payload: "40000201"},
		{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x3E, Length: 20, Payload: "3e01"},
	}}
	remake := Result{Scenario: ScenarioJoin, Events: []Event{
		{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x3E, Length: 20, Payload: "3e02"},
		{Client: 0, Direction: "server-to-client", Transport: "TCP", ID: 0x40, Length: 4, Payload: "40000201"},
	}}
	if report := CompareResults(original, remake); len(report.Differences) != 0 {
		t.Fatalf("unexpected differences = %#v", report.Differences)
	}
	remake.Events[0].Length++
	if report := CompareResults(original, remake); len(report.Differences) == 0 {
		t.Fatal("expected dynamic length difference")
	}
}

func TestCompareResultsNormalizesErrorAddresses(t *testing.T) {
	original := Result{Scenario: ScenarioJoin, Error: "read tcp 127.0.0.1:10001->127.0.0.1:10002: i/o timeout"}
	remake := Result{Scenario: ScenarioJoin, Error: "read tcp 127.0.0.1:20001->127.0.0.1:20002: i/o timeout"}
	if report := CompareResults(original, remake); len(report.Differences) != 0 {
		t.Fatalf("unexpected error differences = %#v", report.Differences)
	}
}
