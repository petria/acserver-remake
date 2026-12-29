package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDocumentLoadAndEntryList(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "server.cfg")
	entryPath := filepath.Join(dir, "entry_list.ini")
	configText := "[SERVER]\nNAME=File Server\nUDP_PORT=9701\nTCP_PORT=9702\nHTTP_PORT=8083\nMAX_CLIENTS=4\n\n[PRACTICE]\nNAME=Practice\nTIME=12\n"
	entryText := "[CAR_1]\nMODEL=car_b\nDRIVERNAME=Second\nRESTRICTOR=75.5\n\n[CAR_0]\nMODEL=car_a\nDRIVERNAME=First\nFIXED_SETUP=setup.ini\n"
	if err := os.WriteFile(configPath, []byte(configText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entryPath, []byte(entryText), 0o600); err != nil {
		t.Fatal(err)
	}

	doc, err := LoadDocument(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := doc.Get("server", "name"); !ok || value != "File Server" {
		t.Fatalf("document value = %q, %t", value, ok)
	}
	cfg, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "File Server" || cfg.UDPPort != 9701 || cfg.TCPPort != 9702 || cfg.HTTPPort != 8083 || cfg.MaxClients != 4 {
		t.Fatalf("loaded config = %#v", cfg)
	}
	entries, err := LoadEntryList(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Index != 0 || entries[0].FixedSetup != "setup.ini" || entries[1].Restrictor != 75.5 {
		t.Fatalf("loaded entries = %#v", entries)
	}

	missing := filepath.Join(dir, "missing.ini")
	if _, err := LoadDocument(missing); err == nil {
		t.Fatal("expected missing document error")
	}
	if _, err := Load(missing); err == nil {
		t.Fatal("expected missing config error")
	}
	if _, err := LoadEntryList(missing); err == nil {
		t.Fatal("expected missing entry list error")
	}
}

func TestValueHelpersAndParseErrors(t *testing.T) {
	doc, err := ParseINI(strings.NewReader("[SERVER]\nINT=42\nFLOAT=1.5\nTRUE=1\nFALSE=off\nEMPTY=\n"))
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := doc.Get("missing", "key"); ok || value != "" {
		t.Fatalf("missing section = %q, %t", value, ok)
	}
	if value, ok := doc.Get("SERVER", "missing"); ok || value != "" {
		t.Fatalf("missing key = %q, %t", value, ok)
	}
	if value, err := stringValue(doc, "SERVER", "missing", "fallback"); err != nil || value != "fallback" {
		t.Fatalf("string fallback = %q, %v", value, err)
	}
	if value, err := intValue(doc, "SERVER", "INT", 0); err != nil || value != 42 {
		t.Fatalf("integer = %d, %v", value, err)
	}
	if value, err := intValue(doc, "SERVER", "EMPTY", 7); err != nil || value != 7 {
		t.Fatalf("empty integer fallback = %d, %v", value, err)
	}
	if _, err := intValue(doc, "SERVER", "FLOAT", 0); err == nil {
		t.Fatal("expected integer parse error")
	}
	if value, err := floatValue(doc, "SERVER", "FLOAT", 0); err != nil || value != 1.5 {
		t.Fatalf("float = %v, %v", value, err)
	}
	if _, err := floatValue(doc, "SERVER", "FALSE", 0); err == nil {
		t.Fatal("expected float parse error")
	}
	if value, err := boolValue(doc, "SERVER", "TRUE", false); err != nil || !value {
		t.Fatalf("true boolean = %t, %v", value, err)
	}
	if value, err := boolValue(doc, "SERVER", "FALSE", true); err != nil || value {
		t.Fatalf("false boolean = %t, %v", value, err)
	}
	if value, err := boolValue(doc, "SERVER", "EMPTY", true); err != nil || !value {
		t.Fatalf("empty boolean fallback = %t, %v", value, err)
	}

	for _, test := range []struct {
		name  string
		value string
	}{
		{name: "integer", value: "UDP_PORT=bad"},
		{name: "float", value: "SUN_ANGLE=bad"},
		{name: "boolean", value: "PICKUP_MODE_ENABLED=bad"},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc, err := ParseINI(strings.NewReader("[SERVER]\n" + test.value + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Parse(doc); err == nil {
				t.Fatal("expected parse error")
			}
		})
	}

	badBool, err := ParseINI(strings.NewReader("[SERVER]\nPICKUP_MODE_ENABLED=perhaps\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := boolValue(badBool, "SERVER", "PICKUP_MODE_ENABLED", false); err == nil {
		t.Fatal("expected boolean parse error")
	}
}

func TestParseSessionsAndEntryListErrors(t *testing.T) {
	doc, err := ParseINI(strings.NewReader(`
[SERVER]
NAME=Server
[FTP]
NAME=skip
[DATA]
NAME=skip
[DYNAMIC_TRACK]
NAME=skip
[WEATHER_0]
NAME=skip
[PRACTICE]
NAME=Practice
TIME=bad
LAPS=bad
WAIT_TIME=bad
IS_OPEN=perhaps
[QUALIFY]
TIME=10
[RACE]
NAME=Race
TIME=10
LAPS=2
WAIT_TIME=3
IS_OPEN=0
`))
	if err != nil {
		t.Fatal(err)
	}
	sessions := parseSessions(doc)
	if len(sessions) != 2 || sessions["PRACTICE"].Time != 0 || sessions["PRACTICE"].Laps != 0 || sessions["PRACTICE"].WaitTime != 0 || sessions["PRACTICE"].IsOpen != OpenEntryListClosed {
		t.Fatalf("sessions = %#v", sessions)
	}
	if sessions["RACE"].IsOpen != OpenEntryListClosed || sessions["RACE"].WaitTime != 3 {
		t.Fatalf("race session = %#v", sessions["RACE"])
	}

	for _, test := range []struct {
		name  string
		entry string
	}{
		{name: "spectator", entry: "[CAR_0]\nSPECTATOR_MODE=bad\n"},
		{name: "ballast", entry: "[CAR_0]\nBALLAST=bad\n"},
		{name: "restrictor", entry: "[CAR_0]\nRESTRICTOR=bad\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc, err := ParseINI(strings.NewReader(test.entry))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseEntryList(doc); err == nil {
				t.Fatal("expected entry list error")
			}
		})
	}

	doc, err = ParseINI(strings.NewReader("[CAR_bad]\nMODEL=ignored\n[CAR_2]\nMODEL=car\n"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ParseEntryList(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Index != 2 {
		t.Fatalf("entries = %#v", entries)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("read failure") }

func TestParseINIRemainderErrors(t *testing.T) {
	for _, input := range []string{"[]", "[SERVER]\n= value", "[SERVER]\nKEY"} {
		if _, err := ParseINI(strings.NewReader(input)); err == nil {
			t.Fatalf("expected error for %q", input)
		}
	}
	if _, err := ParseINI(errorReader{}); err == nil {
		t.Fatal("expected scanner error")
	}
}
