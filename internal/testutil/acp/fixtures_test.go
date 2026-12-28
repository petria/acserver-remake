package acp

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"acserver/internal/protocol"
)

func TestSanitizedFixturesMatchDefaults(t *testing.T) {
	data, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		ConnectionRequest string `json:"connection_request"`
		CarUpdate         string `json:"car_update"`
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	request, err := protocol.MarshalConnectionRequest(DefaultConnectionRequest(0))
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(request) != fixtures.ConnectionRequest {
		t.Fatal("connection request fixture does not match DefaultConnectionRequest")
	}
	update := DefaultCarUpdate(0)
	updatePayload, err := protocol.MarshalCarUpdate(&update)
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(updatePayload) != fixtures.CarUpdate {
		t.Fatal("car update fixture does not match DefaultCarUpdate")
	}
}

func TestWriteReportRedactsPayloads(t *testing.T) {
	report := Report{
		Scenario: ScenarioJoin,
		Original: Result{Scenario: ScenarioJoin, Events: []Event{{
			Client: 0, Direction: "client-to-server", Transport: "TCP", ID: 0x3D,
			Length: 4, Payload: "3d010203",
		}}},
		Remake: Result{Scenario: ScenarioJoin},
	}
	path := t.TempDir() + "/report.json"
	if err := WriteReport(path, []Report{report}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == "" || strings.Contains(string(data), "3d010203") {
		t.Fatalf("report contains an unredacted payload: %s", data)
	}
}
