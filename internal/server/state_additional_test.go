package server

import (
	"strings"
	"testing"

	"acserver/internal/config"
)

func TestWeatherAndStateHelpers(t *testing.T) {
	cfg := config.DefaultConfig()
	state := makeWeatherState(cfg, 0)
	if state.Graphics != "3_clear" || state.Ambient != 15 || state.Road != 15 {
		t.Fatalf("default weather = %#v", state)
	}
	doc, err := config.ParseINI(strings.NewReader(`
[SERVER]
VALUE=12
EMPTY=
BAD=no
[DYNAMIC_TRACK]
SESSION_START=0
RANDOMNESS=0
[WEATHER_10]
GRAPHICS=ten
BASE_TEMPERATURE_AMBIENT=10
BASE_TEMPERATURE_ROAD=20
VARIATION_AMBIENT=0
VARIATION_ROAD=0
WIND_SPEED=10
WIND_DIRECTION=-10
[WEATHER_2]
GRAPHICS=two
BASE_TEMPERATURE_AMBIENT=2
BASE_TEMPERATURE_ROAD=3
VARIATION_AMBIENT=0
VARIATION_ROAD=0
WIND_SPEED=2
WIND_DIRECTION=-2
[WEATHER_bad]
GRAPHICS=bad
`))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Raw = doc
	state = makeWeatherState(cfg, 0)
	if state.Graphics != "two" || state.Ambient != 2 || state.Road != 5 || state.WindSpeed != 2 || state.WindDirection != -2 {
		t.Fatalf("selected weather = %#v", state)
	}
	state = makeWeatherState(cfg, 1)
	if state.Graphics != "ten" || state.Ambient != 10 || state.Road != 30 {
		t.Fatalf("second weather = %#v", state)
	}
	if value := sectionInt(cfg, "SERVER", "VALUE", 7); value != 12 {
		t.Fatalf("section integer = %d", value)
	}
	for _, key := range []string{"EMPTY", "BAD", "MISSING"} {
		if value := sectionInt(cfg, "SERVER", key, 7); value != 7 {
			t.Fatalf("section integer fallback for %s = %d", key, value)
		}
	}
	values := []string{"b", "a", "c"}
	sortStrings(values)
	if values[0] != "a" || values[1] != "b" || values[2] != "c" {
		t.Fatalf("sorted values = %v", values)
	}
	if clampInt(-1, 0, 10) != 0 || clampInt(11, 0, 10) != 10 || clampInt(5, 0, 10) != 5 {
		t.Fatal("clampInt returned an unexpected value")
	}
	if temperatureByte(-1) != 0 || temperatureByte(12) != 12 || temperatureByte(255) != 255 || temperatureByte(300) != 255 {
		t.Fatal("temperatureByte returned an unexpected value")
	}
}

func TestGripAndEntryHelpers(t *testing.T) {
	s := New(config.DefaultConfig(), []config.Entry{{Index: 0, Model: "car_a"}, {Index: 1, Model: "car_b"}})
	s.dynamicGrip = 0.8
	if value := s.dynamicGripValue(); value != 0.8 {
		t.Fatalf("dynamic grip = %v", value)
	}
	s.dynamicGrip = 0
	s.sessions[0].DynamicGrip = 0.9
	if value := s.dynamicGripValue(); value != 0 {
		t.Fatalf("explicit zero dynamic grip = %v", value)
	}
	s.sessions[0].DynamicGrip = 0
	if value := s.dynamicGripValue(); value != 0 {
		t.Fatalf("zero dynamic grip = %v", value)
	}
	if value := New(config.DefaultConfig(), nil).dynamicGripValue(); value != 1 {
		t.Fatalf("default dynamic grip = %v", value)
	}
	if entry := s.findEntryLocked("car_b"); entry == nil || entry.Model != "car_b" {
		t.Fatalf("entry lookup = %#v", entry)
	}
	if entry := s.findEntryLocked("missing"); entry == nil || entry.Model != "car_a" {
		t.Fatalf("fallback entry lookup = %#v", entry)
	}
	s.cars["a"] = &Car{SessionID: 0}
	s.cars["b"] = &Car{SessionID: 2}
	if id, err := s.nextSessionIDLocked(); err != nil || id != 3 {
		t.Fatalf("locked next session ID = %d, %v", id, err)
	}

	doc, err := config.ParseINI(strings.NewReader("[DYNAMIC_TRACK]\nSESSION_START=1\nRANDOMNESS=100\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Raw = doc
	foundClampedGrip := false
	for seed := 0; seed < 1000; seed++ {
		if initialDynamicGrip(cfg, uint32(seed)) == 0.01 {
			foundClampedGrip = true
			break
		}
	}
	if !foundClampedGrip {
		t.Fatal("did not exercise non-positive dynamic grip clamp")
	}
	cfg.Raw, err = config.ParseINI(strings.NewReader("[DYNAMIC_TRACK]\nSESSION_START=0\nRANDOMNESS=0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if value := initialDynamicGrip(cfg, 0); value != 0 {
		t.Fatalf("default dynamic grip = %v", value)
	}
}
