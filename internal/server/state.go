package server

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

const sunAnglePerSecond = 0.0044

func (s *Server) randomSeedValue() uint32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.randomSeed
}

func (s *Server) dynamicGripValue() float32 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dynamicGripValueLocked()
}

// dynamicGripValueLocked returns the grip used by session and leaderboard
// messages. The caller must hold s.mu for reading or writing.
func (s *Server) dynamicGripValueLocked() float32 {
	if !s.dynamicTrackConfigured {
		return s.dynamicGrip
	}
	return s.currentDynamicGripLocked()
}

func (s *Server) sunAngleValue() float32 {
	s.mu.RLock()
	angle := s.currentSunAngle
	s.mu.RUnlock()
	return angle
}

func temperatureByte(value float32) byte {
	if value <= 0 {
		return 0
	}
	if value >= 255 {
		return 255
	}
	return byte(value)
}

func (s *Server) weatherValue() protocol.WeatherMessage {
	s.mu.RLock()
	state := s.weather
	s.mu.RUnlock()
	return protocol.WeatherMessage{
		Ambient:       temperatureByte(state.Ambient),
		Road:          temperatureByte(state.Road),
		Graphics:      state.Graphics,
		WindSpeed:     int16(state.WindSpeed),
		WindDirection: int16(state.WindDirection),
	}
}

func (s *Server) drsValue() protocol.DRSMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return protocol.DRSMessage{Zones: append([]protocol.DRSZone(nil), s.drsZones...)}
}

// currentDynamicGripLocked evaluates DynamicTrackDef's current grip. The
// original clamps the calculated value to [0, 1], and reports 1 when the
// dynamic-track feature is disabled.
func (s *Server) currentDynamicGripLocked() float32 {
	if !s.dynamicTrack.Enabled {
		return 1
	}
	grip := s.dynamicTrack.BaseGrip + s.dynamicTrack.GripPerLap*float32(s.dynamicTrack.TotalLapCount)
	if grip < 0 {
		return 0
	}
	if grip > 1 {
		return 1
	}
	return grip
}

// dynamicTrackOnNewSessionLocked reproduces DynamicTrackDef.OnNewSession.
// Every call consumes one Float32, including the first-session and disabled
// paths, because the original draws before selecting the transition formula.
func (s *Server) dynamicTrackOnNewSessionLocked(index int) {
	random := s.random.Float32()
	variation := s.dynamicTrack.RandomGrip * (2*random - 1)
	if index == 0 {
		s.dynamicTrack.BaseGrip = s.dynamicTrack.SessionStartGrip + variation
		s.dynamicTrack.TotalLapCount = 0
		return
	}

	currentGrip := float32(1)
	if s.dynamicTrack.Enabled {
		currentGrip = s.currentDynamicGripLocked()
	}
	s.dynamicTrack.BaseGrip = s.dynamicTrack.SessionStartGrip*(1-s.dynamicTrack.SessionTransfer) +
		currentGrip*s.dynamicTrack.SessionTransfer + variation
	s.dynamicTrack.TotalLapCount = 0
	s.dynamicGrip = s.currentDynamicGripLocked()
}

func loadDynamicTrackState(cfg config.Config) (dynamicTrackState, bool) {
	state := dynamicTrackState{
		BaseGrip:         0.8,
		SessionStartGrip: 0.8,
		GripPerLap:       0.1,
	}
	if cfg.Raw == nil {
		return state, false
	}
	if _, ok := cfg.Raw.Sections["DYNAMIC_TRACK"]; !ok {
		return state, false
	}

	state.Enabled = true
	state.SessionStartGrip = sectionFloat(cfg, "DYNAMIC_TRACK", "SESSION_START", 0) / 100
	state.RandomGrip = sectionFloat(cfg, "DYNAMIC_TRACK", "RANDOMNESS", 0) / 100
	state.SessionTransfer = sectionFloat(cfg, "DYNAMIC_TRACK", "SESSION_TRANSFER", 0) / 100
	lapGain := sectionFloat(cfg, "DYNAMIC_TRACK", "LAP_GAIN", 0)
	if lapGain == 0 {
		state.GripPerLap = 0
	} else {
		state.GripPerLap = 1 / (lapGain * 100)
	}
	return state, true
}

func loadWeatherSettings(cfg config.Config) []weatherSettingsDef {
	if cfg.Raw == nil {
		return nil
	}
	settings := make([]weatherSettingsDef, 0)
	for index := 0; ; index++ {
		section := fmt.Sprintf("WEATHER_%d", index)
		if _, ok := cfg.Raw.Sections[section]; !ok {
			break
		}
		settings = append(settings, weatherSettingsDef{
			GraphicsName:     sectionValueOr(cfg, section, "GRAPHICS", ""),
			BaseAmbient:      sectionFloat(cfg, section, "BASE_TEMPERATURE_AMBIENT", 0),
			BaseRoad:         sectionFloat(cfg, section, "BASE_TEMPERATURE_ROAD", 0),
			VariationAmbient: sectionFloat(cfg, section, "VARIATION_AMBIENT", 0),
			VariationRoad:    sectionFloat(cfg, section, "VARIATION_ROAD", 0),
			Wind: windSettingsDef{
				BaseSpeedMin:       sectionInt(cfg, section, "WIND_BASE_SPEED_MIN", 0),
				BaseSpeedMax:       sectionInt(cfg, section, "WIND_BASE_SPEED_MAX", 0),
				BaseDirection:      sectionInt(cfg, section, "WIND_BASE_DIRECTION", 0),
				VariationDirection: sectionInt(cfg, section, "WIND_VARIATION_DIRECTION", 0),
			},
		})
	}
	return settings
}

// updateWeatherLocked reproduces UpdateWeather's random-call order. In
// particular, the direction variation draw precedes the Intn(10) sign draw,
// and the sign draw occurs even when variation is zero.
func (s *Server) updateWeatherLocked() {
	if len(s.weatherSettings) == 0 {
		if s.weatherSettingsRequired {
			// UpdateWeather calls Intn with the zero-length settings slice in
			// the original when a parsed INI has no WEATHER_0 section.
			_ = s.random.Intn(0)
		}
		return
	}
	index := s.random.Intn(len(s.weatherSettings))
	settings := s.weatherSettings[index]
	state := WeatherState{Graphics: settings.GraphicsName}
	state.Ambient = settings.BaseAmbient + settings.VariationAmbient*(2*s.random.Float32()-1)
	state.Road = state.Ambient + settings.BaseRoad + settings.VariationRoad*(2*s.random.Float32()-1)

	speedDelta := settings.Wind.BaseSpeedMax - settings.Wind.BaseSpeedMin
	if speedDelta > 0 {
		state.WindSpeed = settings.Wind.BaseSpeedMin + s.random.Intn(speedDelta)
	} else {
		state.WindSpeed = settings.Wind.BaseSpeedMax
	}

	directionOffset := 0
	if settings.Wind.VariationDirection > 0 {
		directionOffset = s.random.Intn(settings.Wind.VariationDirection)
	}
	if s.random.Intn(10)%2 == 0 {
		state.WindDirection = settings.Wind.BaseDirection + directionOffset
	} else {
		state.WindDirection = settings.Wind.BaseDirection - directionOffset
	}
	if state.WindDirection < 0 {
		state.WindDirection += 360
	}
	if state.WindDirection > 360 {
		state.WindDirection -= 360
	}
	s.weather = state
}

func sectionValue(cfg config.Config, section, key string) (string, bool) {
	if cfg.Raw == nil {
		return "", false
	}
	return cfg.Raw.Get(section, key)
}

func sectionInt(cfg config.Config, section, key string, fallback int) int {
	value, ok := sectionValue(cfg, section, key)
	if !ok || value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func sectionFloat(cfg config.Config, section, key string, fallback float32) float32 {
	value, ok := sectionValue(cfg, section, key)
	if !ok || value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 32)
	if err != nil {
		return fallback
	}
	return float32(parsed)
}

func numberedSection(name string) (int, bool) {
	parts := strings.Split(name, "_")
	if len(parts) != 2 {
		return 0, false
	}
	value, err := strconv.Atoi(parts[1])
	return value, err == nil
}

func sectionValueOr(cfg config.Config, section, key, fallback string) string {
	value, ok := sectionValue(cfg, section, key)
	if !ok || value == "" {
		return fallback
	}
	return value
}

func contentRoots() []string {
	roots := []string{"content", "../content", "../../content"}
	if executable, err := os.Executable(); err == nil {
		directory := filepath.Dir(executable)
		roots = append(roots,
			filepath.Join(directory, "content"),
			filepath.Join(directory, "..", "content"),
			filepath.Join(directory, "..", "..", "content"),
		)
	}
	return roots
}

func loadDRSZones(cfg config.Config) []protocol.DRSZone {
	if cfg.Track == "" {
		return nil
	}
	for _, root := range contentRoots() {
		path := filepath.Join(root, "tracks", cfg.Track, "data", "drs_zones.ini")
		document, err := config.LoadDocument(path)
		if err != nil {
			continue
		}
		return parseDRSZones(document)
	}
	return nil
}

func parseDRSZones(document *config.Document) []protocol.DRSZone {
	sections := make([]string, 0)
	for section := range document.Sections {
		if strings.HasPrefix(section, "ZONE_") {
			sections = append(sections, section)
		}
	}
	sort.Slice(sections, func(i, j int) bool {
		left, leftOK := numberedSection(sections[i])
		right, rightOK := numberedSection(sections[j])
		if leftOK != rightOK {
			return leftOK
		}
		if leftOK && left != right {
			return left < right
		}
		return sections[i] < sections[j]
	})
	zones := make([]protocol.DRSZone, 0, len(sections))
	for _, section := range sections {
		startText, startOK := document.Get(section, "START")
		endText, endOK := document.Get(section, "END")
		if !startOK || !endOK {
			continue
		}
		start, startErr := strconv.ParseFloat(startText, 32)
		end, endErr := strconv.ParseFloat(endText, 32)
		if startErr != nil || endErr != nil {
			continue
		}
		zones = append(zones, protocol.DRSZone{First: float32(start), Second: float32(end)})
	}
	return zones
}
