package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Document is a case-insensitive INI document. Section and key names are
// stored in uppercase while values retain their original text.
type Document struct {
	Sections map[string]map[string]string
}

func ParseINI(r io.Reader) (*Document, error) {
	doc := &Document{Sections: make(map[string]map[string]string)}
	current := ""
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 1024), 1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") {
				return nil, fmt.Errorf("config: line %d has an invalid section", lineNumber)
			}
			current = strings.ToUpper(strings.TrimSpace(line[1 : len(line)-1]))
			if current == "" {
				return nil, fmt.Errorf("config: line %d has an empty section", lineNumber)
			}
			if doc.Sections[current] == nil {
				doc.Sections[current] = make(map[string]string)
			}
			continue
		}
		if current == "" {
			return nil, fmt.Errorf("config: line %d has a key outside a section", lineNumber)
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("config: line %d has no equals sign", lineNumber)
		}
		key := strings.ToUpper(strings.TrimSpace(parts[0]))
		if key == "" {
			return nil, fmt.Errorf("config: line %d has an empty key", lineNumber)
		}
		doc.Sections[current][key] = strings.TrimSpace(parts[1])
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("config: read: %w", err)
	}
	return doc, nil
}

func LoadDocument(path string) (*Document, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseINI(f)
}

func (d *Document) Get(section, key string) (string, bool) {
	values := d.Sections[strings.ToUpper(section)]
	if values == nil {
		return "", false
	}
	value, ok := values[strings.ToUpper(key)]
	return value, ok
}

// OpenEntryListMode is the numeric IS_OPEN mode used by the original server.
type OpenEntryListMode int

const (
	OpenEntryListClosed         OpenEntryListMode = 0
	OpenEntryListOpen           OpenEntryListMode = 1
	OpenEntryListOpenAfterStart OpenEntryListMode = 2
)

// SessionConfig describes a named session section such as PRACTICE or RACE.
type SessionConfig struct {
	Name     string
	Time     int
	Laps     int
	WaitTime int
	IsOpen   OpenEntryListMode
	// IsOpenSet distinguishes an omitted IS_OPEN value from an explicit
	// numeric zero when sessions are constructed programmatically.
	IsOpenSet bool
}

// Config contains the server settings used by the reimplementation. Raw keeps
// unrecognised settings available for later recovery work.
type Config struct {
	Name                  string
	Cars                  string
	ConfigTrack           string
	Track                 string
	SunAngle              float32
	TimeOfDayMult         float32
	Password              string
	AdminPassword         string
	MaxBallastKG          float32
	UDPPort               int
	TCPPort               int
	HTTPPort              int
	PickupModeEnabled     bool
	LoopMode              bool
	SleepTime             int
	ClientSendIntervalHz  int
	RaceOverTime          int
	KickQuorum            int
	BlacklistMode         int
	VotingQuorum          int
	VoteDuration          int
	RegisterToLobby       bool
	MaxClients            int
	AutoclutchAllowed     bool
	ABSAllowed            int
	TCAllowed             int
	StabilityAllowed      bool
	HasExtraLap           bool
	ReversedGridPositions int
	PitWindowEnd          int
	UDPPluginLocalPort    int
	UDPPluginAddress      string
	AuthPluginAddress     string
	LegalTyres            string
	Sessions              map[string]SessionConfig
	Raw                   *Document
}

func DefaultConfig() Config {
	return Config{
		Name:                 "AC_Server",
		TimeOfDayMult:        1,
		MaxBallastKG:         100,
		UDPPort:              9600,
		TCPPort:              9600,
		HTTPPort:             8081,
		SleepTime:            1,
		ClientSendIntervalHz: 18,
		RaceOverTime:         180,
		KickQuorum:           85,
		VotingQuorum:         80,
		VoteDuration:         20,
		MaxClients:           18,
		Sessions:             make(map[string]SessionConfig),
	}
}

func Load(path string) (Config, error) {
	doc, err := LoadDocument(path)
	if err != nil {
		return Config{}, err
	}
	return Parse(doc)
}

func Parse(doc *Document) (Config, error) {
	cfg := DefaultConfig()
	cfg.Raw = doc
	var err error
	if cfg.Name, err = stringValue(doc, "SERVER", "NAME", cfg.Name); err != nil {
		return Config{}, err
	}
	if cfg.Cars, err = stringValue(doc, "SERVER", "CARS", cfg.Cars); err != nil {
		return Config{}, err
	}
	if cfg.ConfigTrack, err = stringValue(doc, "SERVER", "CONFIG_TRACK", cfg.ConfigTrack); err != nil {
		return Config{}, err
	}
	if cfg.Track, err = stringValue(doc, "SERVER", "TRACK", cfg.Track); err != nil {
		return Config{}, err
	}
	if cfg.Password, err = stringValue(doc, "SERVER", "PASSWORD", cfg.Password); err != nil {
		return Config{}, err
	}
	if cfg.AdminPassword, err = stringValue(doc, "SERVER", "ADMIN_PASSWORD", cfg.AdminPassword); err != nil {
		return Config{}, err
	}
	if cfg.SunAngle, err = floatValue(doc, "SERVER", "SUN_ANGLE", cfg.SunAngle); err != nil {
		return Config{}, err
	}
	if cfg.TimeOfDayMult, err = floatValue(doc, "SERVER", "TIME_OF_DAY_MULT", cfg.TimeOfDayMult); err != nil {
		return Config{}, err
	}
	if cfg.TimeOfDayMult <= 0 {
		cfg.TimeOfDayMult = 1
	}
	if cfg.MaxBallastKG, err = floatValue(doc, "SERVER", "MAX_BALLAST_KG", cfg.MaxBallastKG); err != nil {
		return Config{}, err
	}
	intFields := []struct {
		key         string
		destination *int
	}{
		{"UDP_PORT", &cfg.UDPPort},
		{"TCP_PORT", &cfg.TCPPort},
		{"HTTP_PORT", &cfg.HTTPPort},
		{"SLEEP_TIME", &cfg.SleepTime},
		{"CLIENT_SEND_INTERVAL_HZ", &cfg.ClientSendIntervalHz},
		{"RACE_OVER_TIME", &cfg.RaceOverTime},
		{"KICK_QUORUM", &cfg.KickQuorum},
		{"BLACKLIST_MODE", &cfg.BlacklistMode},
		{"VOTING_QUORUM", &cfg.VotingQuorum},
		{"VOTE_DURATION", &cfg.VoteDuration},
		{"MAX_CLIENTS", &cfg.MaxClients},
		{"ABS_ALLOWED", &cfg.ABSAllowed},
		{"TC_ALLOWED", &cfg.TCAllowed},
		{"REVERSED_GRID_RACE_POSITIONS", &cfg.ReversedGridPositions},
		{"RACE_PIT_WINDOW_END", &cfg.PitWindowEnd},
		{"UDP_PLUGIN_LOCAL_PORT", &cfg.UDPPluginLocalPort},
	}
	for _, field := range intFields {
		if *field.destination, err = intValue(doc, "SERVER", field.key, *field.destination); err != nil {
			return Config{}, err
		}
	}
	boolFields := []struct {
		key         string
		destination *bool
	}{
		{"PICKUP_MODE_ENABLED", &cfg.PickupModeEnabled},
		{"LOOP_MODE", &cfg.LoopMode},
		{"REGISTER_TO_LOBBY", &cfg.RegisterToLobby},
		{"AUTOCLUTCH_ALLOWED", &cfg.AutoclutchAllowed},
		{"STABILITY_ALLOWED", &cfg.StabilityAllowed},
		{"RACE_EXTRA_LAP", &cfg.HasExtraLap},
	}
	for _, field := range boolFields {
		if *field.destination, err = boolValue(doc, "SERVER", field.key, *field.destination); err != nil {
			return Config{}, err
		}
	}
	if cfg.UDPPluginAddress, err = stringValue(doc, "SERVER", "UDP_PLUGIN_ADDRESS", cfg.UDPPluginAddress); err != nil {
		return Config{}, err
	}
	if cfg.AuthPluginAddress, err = stringValue(doc, "SERVER", "AUTH_PLUGIN_ADDRESS", cfg.AuthPluginAddress); err != nil {
		return Config{}, err
	}
	if cfg.LegalTyres, err = stringValue(doc, "SERVER", "LEGAL_TYRES", cfg.LegalTyres); err != nil {
		return Config{}, err
	}
	cfg.Sessions = parseSessions(doc)
	return cfg, nil
}

func stringValue(doc *Document, section, key, fallback string) (string, error) {
	value, ok := doc.Get(section, key)
	if !ok {
		return fallback, nil
	}
	return value, nil
}

func intValue(doc *Document, section, key string, fallback int) (int, error) {
	value, ok := doc.Get(section, key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("config: %s.%s: %w", section, key, err)
	}
	return parsed, nil
}

func floatValue(doc *Document, section, key string, fallback float32) (float32, error) {
	value, ok := doc.Get(section, key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseFloat(value, 32)
	if err != nil {
		return 0, fmt.Errorf("config: %s.%s: %w", section, key, err)
	}
	return float32(parsed), nil
}

func boolValue(doc *Document, section, key string, fallback bool) (bool, error) {
	value, ok := doc.Get(section, key)
	if !ok || value == "" {
		return fallback, nil
	}
	switch strings.ToLower(value) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("config: %s.%s has invalid boolean %q", section, key, value)
	}
}

func parseSessions(doc *Document) map[string]SessionConfig {
	sessions := make(map[string]SessionConfig)
	for section, values := range doc.Sections {
		if section == "SERVER" || section == "FTP" || section == "DATA" || section == "DYNAMIC_TRACK" || strings.HasPrefix(section, "WEATHER") {
			continue
		}
		name, ok := values["NAME"]
		if !ok {
			continue
		}
		session := SessionConfig{Name: name}
		if section == "PRACTICE" || section == "QUALIFY" {
			session.IsOpen = OpenEntryListOpen
		}
		if value, ok := values["TIME"]; ok && value != "" {
			session.Time, _ = strconv.Atoi(value)
		}
		if value, ok := values["LAPS"]; ok && value != "" {
			session.Laps, _ = strconv.Atoi(value)
		}
		if value, ok := values["WAIT_TIME"]; ok && value != "" {
			session.WaitTime, _ = strconv.Atoi(value)
		}
		if value, ok := values["IS_OPEN"]; ok && value != "" {
			session.IsOpenSet = true
			if parsed, err := strconv.Atoi(value); err == nil {
				session.IsOpen = OpenEntryListMode(parsed)
			} else {
				session.IsOpen = OpenEntryListClosed
			}
		}
		sessions[section] = session
	}
	return sessions
}

// Entry is one [CAR_n] entry from an entry list.
type Entry struct {
	Index         int
	Model         string
	Skin          string
	SpectatorMode bool
	DriverName    string
	Team          string
	GUID          string
	Ballast       float32
	Restrictor    float32
	FixedSetup    string
}

func LoadEntryList(path string) ([]Entry, error) {
	doc, err := LoadDocument(path)
	if err != nil {
		return nil, err
	}
	return ParseEntryList(doc)
}

func ParseEntryList(doc *Document) ([]Entry, error) {
	entries := make([]Entry, 0)
	for section, values := range doc.Sections {
		if !strings.HasPrefix(section, "CAR_") {
			continue
		}
		index, err := strconv.Atoi(strings.TrimPrefix(section, "CAR_"))
		if err != nil {
			continue
		}
		entry := Entry{Index: index}
		entry.Model = values["MODEL"]
		entry.Skin = values["SKIN"]
		entry.DriverName = values["DRIVERNAME"]
		entry.Team = values["TEAM"]
		entry.GUID = values["GUID"]
		entry.FixedSetup = values["FIXED_SETUP"]
		if value := values["SPECTATOR_MODE"]; value != "" {
			entry.SpectatorMode, err = boolValue(doc, section, "SPECTATOR_MODE", false)
			if err != nil {
				return nil, err
			}
		}
		if value := values["BALLAST"]; value != "" {
			parsed, parseErr := strconv.ParseFloat(value, 32)
			if parseErr != nil {
				return nil, fmt.Errorf("config: %s.BALLAST: %w", section, parseErr)
			}
			entry.Ballast = float32(parsed)
		}
		if value := values["RESTRICTOR"]; value != "" {
			parsed, parseErr := strconv.ParseFloat(value, 32)
			if parseErr != nil {
				return nil, fmt.Errorf("config: %s.RESTRICTOR: %w", section, parseErr)
			}
			entry.Restrictor = float32(parsed)
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Index < entries[j].Index })
	return entries, nil
}
