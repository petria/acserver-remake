package server

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"acserver/internal/config"
)

func stateTestDocument(t *testing.T, input string) *config.Document {
	t.Helper()
	document, err := config.ParseINI(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	return document
}

func stateTestFloatEqual(got, want float32) bool {
	return math.Abs(float64(got-want)) <= 0.000001
}

func TestLegacyRandomSequenceAndWeather(t *testing.T) {
	s := &Server{
		random: rand.New(rand.NewSource(23)),
		dynamicTrack: dynamicTrackState{
			Enabled:          true,
			SessionStartGrip: 0.8,
			RandomGrip:       0.03,
		},
		weatherSettings: []weatherSettingsDef{{
			GraphicsName:     "3_clear",
			BaseAmbient:      18,
			BaseRoad:         6,
			VariationAmbient: 1,
			VariationRoad:    1,
		}},
	}

	s.dynamicTrackOnNewSessionLocked(0)
	wantBase := float32(0.8) + float32(0.03)*(2*float32(0.812096536)-1)
	if !stateTestFloatEqual(s.dynamicTrack.BaseGrip, wantBase) {
		t.Fatalf("first dynamic grip = %.9f, want %.9f", s.dynamicTrack.BaseGrip, wantBase)
	}

	s.updateWeatherLocked()
	if s.weather.Graphics != "3_clear" {
		t.Fatalf("weather graphics = %q", s.weather.Graphics)
	}
	if want := float32(17.444072484); !stateTestFloatEqual(s.weather.Ambient, want) {
		t.Fatalf("ambient = %.9f, want %.9f", s.weather.Ambient, want)
	}
	if want := float32(22.535521678); !stateTestFloatEqual(s.weather.Road, want) {
		t.Fatalf("road = %.9f, want %.9f", s.weather.Road, want)
	}
	if s.weather.WindSpeed != 0 || s.weather.WindDirection != 0 {
		t.Fatalf("wind = %d/%d, want 0/0", s.weather.WindSpeed, s.weather.WindDirection)
	}
	if got := s.random.Uint32(); got != 4124604295 {
		t.Fatalf("random state after startup draws = %d, want 4124604295", got)
	}
}

func TestDynamicTrackSessionTransitions(t *testing.T) {
	s := &Server{
		random: rand.New(rand.NewSource(23)),
		dynamicTrack: dynamicTrackState{
			Enabled:          true,
			BaseGrip:         0.8,
			SessionStartGrip: 0.8,
			GripPerLap:       0.01,
			RandomGrip:       0.03,
			SessionTransfer:  0.25,
		},
		dynamicTrackConfigured: true,
	}

	s.dynamicTrackOnNewSessionLocked(0)
	first := float32(0.8) + float32(0.03)*(2*float32(0.812096536)-1)
	if !stateTestFloatEqual(s.dynamicTrack.BaseGrip, first) || s.dynamicTrack.TotalLapCount != 0 {
		t.Fatalf("first session state = %#v, want base %.9f and zero laps", s.dynamicTrack, first)
	}

	s.dynamicTrack.TotalLapCount = 2
	current := first + float32(0.02)
	s.dynamicTrackOnNewSessionLocked(1)
	want := float32(0.8)*(1-float32(0.25)) + current*float32(0.25) +
		float32(0.03)*(2*float32(0.548634768)-1)
	if !stateTestFloatEqual(s.dynamicTrack.BaseGrip, want) {
		t.Fatalf("transferred dynamic grip = %.9f, want %.9f", s.dynamicTrack.BaseGrip, want)
	}
	if s.dynamicTrack.TotalLapCount != 0 {
		t.Fatalf("lap count after transition = %d, want 0", s.dynamicTrack.TotalLapCount)
	}
	if got := s.currentDynamicGripLocked(); !stateTestFloatEqual(got, want) {
		t.Fatalf("current grip after transition = %.9f, want %.9f", got, want)
	}

	s.dynamicTrack.BaseGrip = -0.2
	s.dynamicTrack.GripPerLap = 0
	if got := s.currentDynamicGripLocked(); got != 0 {
		t.Fatalf("lower grip clamp = %v, want 0", got)
	}
	s.dynamicTrack.BaseGrip = 1.2
	if got := s.currentDynamicGripLocked(); got != 1 {
		t.Fatalf("upper grip clamp = %v, want 1", got)
	}
	s.dynamicTrack.Enabled = false
	if got := s.currentDynamicGripLocked(); got != 1 {
		t.Fatalf("disabled grip = %v, want 1", got)
	}
}

func TestDisabledDynamicTrackStillConsumesRandom(t *testing.T) {
	actual := &Server{
		random: rand.New(rand.NewSource(23)),
		dynamicTrack: dynamicTrackState{
			Enabled:    false,
			RandomGrip: 0.03,
		},
	}
	expected := rand.New(rand.NewSource(23))
	actual.dynamicTrackOnNewSessionLocked(0)
	expected.Float32()
	if got, want := actual.random.Uint32(), expected.Uint32(); got != want {
		t.Fatalf("random state = %d, want %d", got, want)
	}
	if got := actual.currentDynamicGripLocked(); got != 1 {
		t.Fatalf("disabled grip = %v, want 1", got)
	}
}

func TestLoadDynamicTrackState(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Raw = stateTestDocument(t, `[DYNAMIC_TRACK]
SESSION_START=80
RANDOMNESS=3
SESSION_TRANSFER=80
LAP_GAIN=50
`)
	state, configured := loadDynamicTrackState(cfg)
	if !configured || !state.Enabled {
		t.Fatalf("dynamic track was not enabled: %#v, %t", state, configured)
	}
	if !stateTestFloatEqual(state.SessionStartGrip, 0.8) ||
		!stateTestFloatEqual(state.RandomGrip, 0.03) ||
		!stateTestFloatEqual(state.SessionTransfer, 0.8) ||
		!stateTestFloatEqual(state.GripPerLap, 0.0002) {
		t.Fatalf("dynamic track state = %#v", state)
	}

	cfg.Raw = stateTestDocument(t, "[DYNAMIC_TRACK]\n")
	state, configured = loadDynamicTrackState(cfg)
	if !configured || !state.Enabled || state.SessionStartGrip != 0 || state.RandomGrip != 0 ||
		state.SessionTransfer != 0 || state.GripPerLap != 0 {
		t.Fatalf("missing numeric values did not become zero: %#v, %t", state, configured)
	}
}

func TestLoadWeatherSettingsStopsAtFirstGap(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Raw = stateTestDocument(t, `[WEATHER_0]
GRAPHICS=zero
BASE_TEMPERATURE_AMBIENT=10
BASE_TEMPERATURE_ROAD=20
VARIATION_AMBIENT=1
VARIATION_ROAD=2
WIND_BASE_SPEED_MIN=3
WIND_BASE_SPEED_MAX=9
WIND_BASE_DIRECTION=350
WIND_VARIATION_DIRECTION=20

[WEATHER_1]
GRAPHICS=one
BASE_TEMPERATURE_AMBIENT=15

[WEATHER_3]
GRAPHICS=three

[WEATHER_bad]
GRAPHICS=bad
`)
	settings := loadWeatherSettings(cfg)
	if len(settings) != 2 {
		t.Fatalf("weather settings count = %d, want 2", len(settings))
	}
	first := settings[0]
	if first.GraphicsName != "zero" || first.BaseAmbient != 10 || first.BaseRoad != 20 ||
		first.VariationAmbient != 1 || first.VariationRoad != 2 ||
		first.Wind.BaseSpeedMin != 3 || first.Wind.BaseSpeedMax != 9 ||
		first.Wind.BaseDirection != 350 || first.Wind.VariationDirection != 20 {
		t.Fatalf("first weather settings = %#v", first)
	}
	second := settings[1]
	if second.GraphicsName != "one" || second.BaseAmbient != 15 || second.BaseRoad != 0 ||
		second.VariationAmbient != 0 || second.Wind.BaseSpeedMin != 0 {
		t.Fatalf("missing weather values did not become zero: %#v", second)
	}
}

func TestParsedConfigWithoutWeatherPanics(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Raw = stateTestDocument(t, "[SERVER]\n")
	defer func() {
		if recover() == nil {
			t.Fatal("parsed configuration without WEATHER_0 did not panic")
		}
	}()
	New(cfg, nil)
}

func TestWeatherWindSpeedDirectionAndWrapping(t *testing.T) {
	tests := []struct {
		name          string
		seed          int64
		baseDirection int
		wantSpeed     int
		wantDirection int
		wantRandom    uint32
	}{
		{name: "positive wrap", seed: 0, baseDirection: 355, wantSpeed: 16, wantDirection: 10, wantRandom: 826517535},
		{name: "negative wrap", seed: 3, baseDirection: 5, wantSpeed: 10, wantDirection: 348, wantRandom: 1836671832},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := &Server{
				random: rand.New(rand.NewSource(test.seed)),
				weatherSettings: []weatherSettingsDef{{
					GraphicsName: "wind",
					BaseAmbient:  10,
					BaseRoad:     20,
					Wind: windSettingsDef{
						BaseSpeedMin:       10,
						BaseSpeedMax:       20,
						BaseDirection:      test.baseDirection,
						VariationDirection: 20,
					},
				}},
			}
			s.updateWeatherLocked()
			if s.weather.WindSpeed != test.wantSpeed || s.weather.WindDirection != test.wantDirection {
				t.Fatalf("wind = %d/%d, want %d/%d", s.weather.WindSpeed, s.weather.WindDirection, test.wantSpeed, test.wantDirection)
			}
			if got := s.random.Uint32(); got != test.wantRandom {
				t.Fatalf("random state = %d, want %d", got, test.wantRandom)
			}
		})
	}
}

func TestWeatherWireConversion(t *testing.T) {
	s := &Server{weather: WeatherState{
		Ambient: -1, Road: 300, Graphics: "test", WindSpeed: 65535, WindDirection: -1,
	}}
	message := s.weatherValue()
	if message.Ambient != 0 || message.Road != 255 || message.WindSpeed != -1 || message.WindDirection != -1 {
		t.Fatalf("weather wire message = %#v", message)
	}
}

func TestStateHelperCompatibility(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Raw = stateTestDocument(t, `[SERVER]
VALUE=12
EMPTY=
BAD=no
`)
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
}
