package server

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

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
	if s.dynamicGrip != 0 {
		return s.dynamicGrip
	}
	if len(s.sessions) > 0 && s.sessions[s.currentSession].DynamicGrip != 0 {
		return s.sessions[s.currentSession].DynamicGrip
	}
	return 1
}

func (s *Server) sunAngleValue() float32 {
	s.mu.RLock()
	cfg := s.cfg
	start := s.sessionStarted
	s.mu.RUnlock()
	elapsed := s.currentTime().Sub(start).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return cfg.SunAngle + float32(elapsed*sunAnglePerSecond)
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
		WindSpeed:     state.WindSpeed,
		WindDirection: state.WindDirection,
	}
}

func (s *Server) drsValue() protocol.DRSMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return protocol.DRSMessage{Zones: append([]protocol.DRSZone(nil), s.drsZones...)}
}

func newRandomSeed() uint32 {
	var value [4]byte
	if _, err := cryptorand.Read(value[:]); err == nil {
		return binary.LittleEndian.Uint32(value[:])
	}
	return uint32(time.Now().UnixNano())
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

// initialDynamicGrip uses the configured starting grip and randomness. The
// original varies this value when a session starts; the exact PRNG sequence is
// not needed for wire compatibility.
func initialDynamicGrip(cfg config.Config, seed uint32) float32 {
	start := sectionInt(cfg, "DYNAMIC_TRACK", "SESSION_START", 100)
	if start <= 0 {
		start = 100
	}
	randomness := sectionInt(cfg, "DYNAMIC_TRACK", "RANDOMNESS", 0)
	rng := rand.New(rand.NewSource(int64(seed)))
	variation := (rng.Float32()*2 - 1) * float32(randomness) / 100
	grip := float32(start)/100 + variation
	if grip <= 0 {
		return 0.01
	}
	return grip
}

func numberedSection(name string) (int, bool) {
	parts := strings.Split(name, "_")
	if len(parts) != 2 {
		return 0, false
	}
	value, err := strconv.Atoi(parts[1])
	return value, err == nil
}

func makeWeatherState(cfg config.Config, seed uint32) WeatherState {
	sections := make([]string, 0)
	if cfg.Raw != nil {
		for section := range cfg.Raw.Sections {
			if strings.HasPrefix(section, "WEATHER_") {
				sections = append(sections, section)
			}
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
	state := WeatherState{Ambient: 15, Road: 15, Graphics: "3_clear"}
	if len(sections) == 0 {
		return state
	}
	section := sections[int(seed)%len(sections)]
	rng := rand.New(rand.NewSource(int64(seed)))
	state.Graphics = sectionValueOr(cfg, section, "GRAPHICS", state.Graphics)
	ambientBase := sectionFloat(cfg, section, "BASE_TEMPERATURE_AMBIENT", state.Ambient)
	roadBase := sectionFloat(cfg, section, "BASE_TEMPERATURE_ROAD", state.Road)
	ambientVariation := sectionFloat(cfg, section, "VARIATION_AMBIENT", 0)
	roadVariation := sectionFloat(cfg, section, "VARIATION_ROAD", 0)
	state.Ambient = ambientBase + (rng.Float32()*2-1)*ambientVariation
	state.Road = roadBase + (rng.Float32()*2-1)*roadVariation
	state.WindSpeed = int16(sectionInt(cfg, section, "WIND_SPEED", 0))
	state.WindDirection = int16(sectionInt(cfg, section, "WIND_DIRECTION", 0))
	return state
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
