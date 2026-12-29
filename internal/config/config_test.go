package config

import (
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	doc, err := ParseINI(strings.NewReader(`
# comment
[server]
name = Test Server
UDP_PORT=9601
TCP_PORT=9602
HTTP_PORT=8082
PICKUP_MODE_ENABLED=yes
LOOP_MODE=0
REGISTER_TO_LOBBY=1
MAX_CLIENTS=12
BLACKLIST_MODE=1
SUN_ANGLE=48.5
MAX_BALLAST_KG=75.5
PASSWORD=secret

[RACE]
NAME=Race
TIME=600
LAPS=10
WAIT_TIME=30
IS_OPEN=1

[WEATHER_0]
NAME=not a session
`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "Test Server" || cfg.UDPPort != 9601 || cfg.TCPPort != 9602 || cfg.HTTPPort != 8082 {
		t.Fatalf("config = %#v", cfg)
	}
	if !cfg.PickupModeEnabled || cfg.LoopMode || !cfg.RegisterToLobby || cfg.MaxClients != 12 || cfg.BlacklistMode != 1 || cfg.SunAngle != 48.5 || cfg.MaxBallastKG != 75.5 {
		t.Fatalf("config values = %#v", cfg)
	}
	if cfg.Password != "secret" {
		t.Fatal("password was not parsed")
	}
	if len(cfg.Sessions) != 1 || cfg.Sessions["RACE"].Time != 600 || cfg.Sessions["RACE"].Laps != 10 || cfg.Sessions["RACE"].IsOpen != OpenEntryListOpen {
		t.Fatalf("sessions = %#v", cfg.Sessions)
	}
}

func TestParseRejectsMalformedINI(t *testing.T) {
	if _, err := ParseINI(strings.NewReader("KEY=value")); err == nil {
		t.Fatal("expected key-outside-section error")
	}
	if _, err := ParseINI(strings.NewReader("[SERVER\nKEY=value")); err == nil {
		t.Fatal("expected invalid-section error")
	}
	doc, err := ParseINI(strings.NewReader("[SERVER]\nMAX_CLIENTS=many"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(doc); err == nil {
		t.Fatal("expected invalid integer error")
	}
	doc, err = ParseINI(strings.NewReader("[SERVER]\nMAX_BALLAST_KG=many"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(doc); err == nil {
		t.Fatal("expected invalid ballast limit error")
	}
}

func TestParseEntryList(t *testing.T) {
	doc, err := ParseINI(strings.NewReader(`
[CAR_2]
MODEL=car_b
SKIN=red
SPECTATOR_MODE=1
DRIVERNAME=Driver Two
TEAM=Team Two
GUID=guid-two
BALLAST=25.5

[CAR_0]
MODEL=car_a
SKIN=blue
DRIVERNAME=Driver Zero
BALLAST=0
`))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ParseEntryList(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Index != 0 || entries[1].Index != 2 {
		t.Fatalf("entries = %#v", entries)
	}
	if entries[0].Model != "car_a" || entries[1].Model != "car_b" || !entries[1].SpectatorMode || entries[1].Ballast != 25.5 {
		t.Fatalf("entry values = %#v", entries)
	}
}
