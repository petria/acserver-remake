package protocol

import (
	"strings"
	"testing"
)

func TestMarshalStringErrors(t *testing.T) {
	long := strings.Repeat("x", 256)
	for _, test := range []struct {
		name    string
		marshal func() error
	}{
		{name: "connection GUID", marshal: func() error {
			_, err := MarshalConnectionRequest(&ConnectionRequest{GUID: long})
			return err
		}},
		{name: "connection name", marshal: func() error {
			_, err := MarshalConnectionRequest(&ConnectionRequest{Name: long, Pickup: true})
			return err
		}},
		{name: "connection team", marshal: func() error {
			_, err := MarshalConnectionRequest(&ConnectionRequest{Team: long, Pickup: true})
			return err
		}},
		{name: "connection nation", marshal: func() error {
			_, err := MarshalConnectionRequest(&ConnectionRequest{Nation: long, Pickup: true})
			return err
		}},
		{name: "connection car", marshal: func() error {
			_, err := MarshalConnectionRequest(&ConnectionRequest{RequestedCar: long, Pickup: true})
			return err
		}},
		{name: "connection password", marshal: func() error {
			_, err := MarshalConnectionRequest(&ConnectionRequest{Password: long, Pickup: true})
			return err
		}},
		{name: "weather", marshal: func() error {
			_, err := MarshalWeatherMessage(&WeatherMessage{Graphics: long})
			return err
		}},
		{name: "drivers", marshal: func() error {
			_, err := MarshalDriverListMessage(&DriverListMessage{Entries: []DriverListEntry{{Name: long}}})
			return err
		}},
		{name: "setup", marshal: func() error {
			_, err := MarshalSetupMessage(&SetupMessage{Entries: []SetupEntry{{Name: long}}})
			return err
		}},
		{name: "welcome", marshal: func() error {
			_, err := MarshalWelcomeMessage(&WelcomeMessage{Text: strings.Repeat("x", 65536)})
			return err
		}},
		{name: "session", marshal: func() error {
			_, err := MarshalSessionInfo(&SessionInfo{Name: long})
			return err
		}},
		{name: "tyre", marshal: func() error {
			_, err := MarshalTyreCompoundMessage(&TyreCompoundMessage{Compound: long})
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := test.marshal(); err == nil {
				t.Fatal("expected string length error")
			}
		})
	}
}

func TestTCPFramePrefixErrors(t *testing.T) {
	for _, input := range [][]byte{nil, {1}} {
		if _, err := ReadTCPFrame(strings.NewReader(string(input))); err == nil {
			t.Fatalf("expected prefix error for %x", input)
		}
	}
}
