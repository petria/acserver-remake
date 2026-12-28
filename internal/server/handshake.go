package server

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"acserver/internal/config"
	"acserver/internal/protocol"
)

type carListCar struct {
	sessionID   byte
	model       string
	skin        string
	name        string
	team        string
	nation      string
	spectator   bool
	ballast     float32
	restrictor  float32
	p2pCount    uint16
	p2pControl  byte
	bestLap     uint32
	bestLapCuts uint16
	bestLapFlag byte
	hasLap      bool
}

func boolByte(value bool) byte {
	if value {
		return 1
	}
	return 0
}

func rawSetting(cfg config.Config, key string) (string, bool) {
	if cfg.Raw == nil {
		return "", false
	}
	return cfg.Raw.Get("SERVER", key)
}

func rawIntSetting(cfg config.Config, key string, fallback int) int {
	value, ok := rawSetting(cfg, key)
	if !ok || value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func rawBoolSetting(cfg config.Config, key string, fallback bool) bool {
	value, ok := rawSetting(cfg, key)
	if !ok || value == "" {
		return fallback
	}
	switch strings.ToLower(value) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func rawPercentSetting(cfg config.Config, key string) float32 {
	value, ok := rawSetting(cfg, key)
	if !ok || value == "" {
		return 1
	}
	parsed, err := strconv.ParseFloat(value, 32)
	if err != nil {
		return 1
	}
	return float32(parsed / 100)
}

func carFromEntry(entry config.Entry) carListCar {
	return carListCar{
		sessionID:  byte(entry.Index),
		model:      entry.Model,
		skin:       entry.Skin,
		name:       entry.DriverName,
		team:       entry.Team,
		spectator:  entry.SpectatorMode,
		ballast:    entry.Ballast,
		restrictor: entry.Restrictor,
		p2pCount:   0xFFFF,
		bestLap:    999999999,
	}
}

func carFromCar(car *Car) carListCar {
	return carListCar{
		sessionID:   car.SessionID,
		model:       car.Model,
		skin:        car.Skin,
		name:        car.Name,
		team:        car.Team,
		nation:      car.Nation,
		spectator:   car.Spectator,
		ballast:     car.Ballast,
		restrictor:  car.Restrictor,
		p2pCount:    car.P2PCount,
		p2pControl:  car.P2PControl,
		bestLap:     car.BestLap,
		bestLapCuts: car.BestLapCuts,
		bestLapFlag: car.BestLapFlag,
		hasLap:      car.HasLap,
	}
}

// carListCars builds the session-indexed car list used by the 0x40 messages.
// A pickup connection replaces the entry occupying its assigned session slot.
func (s *Server) carListCars() []carListCar {
	cfg := s.Config()
	maxClients := cfg.MaxClients
	if maxClients < 0 {
		maxClients = 0
	}
	bySession := make(map[byte]carListCar)
	for i, entry := range s.Entries() {
		if i >= maxClients {
			break
		}
		item := carFromEntry(entry)
		bySession[item.sessionID] = item
	}
	for _, car := range s.Cars() {
		item := carFromCar(car)
		bySession[item.sessionID] = item
	}
	sessionIDs := make([]byte, 0, len(bySession))
	for sessionID := range bySession {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Slice(sessionIDs, func(i, j int) bool { return sessionIDs[i] < sessionIDs[j] })
	cars := make([]carListCar, 0, len(sessionIDs))
	for _, sessionID := range sessionIDs {
		cars = append(cars, bySession[sessionID])
	}
	if len(cars) > maxClients {
		cars = cars[:maxClients]
	}
	return cars
}

func millisecondsSince(start time.Time) uint32 {
	if start.IsZero() {
		return 0
	}
	elapsed := time.Since(start)
	if elapsed < 0 {
		elapsed = 0
	}
	return uint32(elapsed / time.Millisecond)
}

func signedMillisecondsSince(start time.Time) int64 {
	if start.IsZero() {
		return 0
	}
	elapsed := time.Since(start)
	if elapsed < 0 {
		elapsed = 0
	}
	return int64(elapsed / time.Millisecond)
}

func (s *Server) marshalHandshake(car *Car) ([]byte, error) {
	if car == nil {
		return nil, ErrNotConnected
	}
	cfg := s.Config()
	sessions := s.Sessions()
	current := s.CurrentSession()
	w := protocol.NewWriter()
	_ = w.WriteByte(protocol.MsgHandshake)
	if err := w.WriteStringW(cfg.Name); err != nil {
		return nil, err
	}
	w.WriteUint16(uint16(cfg.UDPPort))
	_ = w.WriteByte(byte(cfg.ClientSendIntervalHz))
	if err := w.WriteString(cfg.Track); err != nil {
		return nil, err
	}
	if err := w.WriteString(cfg.ConfigTrack); err != nil {
		return nil, err
	}
	if err := w.WriteString(car.Model); err != nil {
		return nil, err
	}
	if err := w.WriteString(car.Skin); err != nil {
		return nil, err
	}
	w.WriteFloat32(s.sunAngleValue())
	w.WriteInt16(int16(rawIntSetting(cfg, "ALLOWED_TYRES_OUT", 2)))
	_ = w.WriteByte(boolByte(rawBoolSetting(cfg, "TYRE_BLANKETS_ALLOWED", false)))
	_ = w.WriteByte(byte(cfg.TCAllowed))
	_ = w.WriteByte(byte(cfg.ABSAllowed))
	_ = w.WriteByte(boolByte(cfg.StabilityAllowed))
	_ = w.WriteByte(boolByte(cfg.AutoclutchAllowed))
	_ = w.WriteByte(byte(rawIntSetting(cfg, "START_RULES", 0)))
	w.WriteFloat32(rawPercentSetting(cfg, "DAMAGE_MULTIPLIER"))
	w.WriteFloat32(rawPercentSetting(cfg, "FUEL_RATE"))
	w.WriteFloat32(rawPercentSetting(cfg, "TYRE_WEAR_RATE"))
	_ = w.WriteByte(boolByte(rawBoolSetting(cfg, "FORCE_VIRTUAL_MIRROR", true)))
	_ = w.WriteByte(byte(rawIntSetting(cfg, "MAX_CONTACTS_PER_KM", 5)))
	w.WriteUint32(uint32(cfg.RaceOverTime) * 1000)
	w.WriteUint32(uint32(rawIntSetting(cfg, "RESULT_SCREEN_TIME", 10)) * 1000)
	_ = w.WriteByte(boolByte(cfg.HasExtraLap))
	_ = w.WriteByte(boolByte(rawBoolSetting(cfg, "RACE_GAS_PENALTY_DISABLED", false)))
	w.WriteUint16(uint16(rawIntSetting(cfg, "RACE_PIT_WINDOW_START", 0)))
	w.WriteUint16(uint16(cfg.PitWindowEnd))
	w.WriteInt16(int16(cfg.ReversedGridPositions))
	_ = w.WriteByte(car.SessionID)

	_ = w.WriteByte(byte(len(sessions)))
	for _, session := range sessions {
		_ = w.WriteByte(session.Type + 1)
		w.WriteUint16(uint16(session.Laps))
		w.WriteUint16(uint16(session.Time))
	}
	if err := w.WriteString(current.Name); err != nil {
		return nil, err
	}
	_ = w.WriteByte(current.Index)
	_ = w.WriteByte(current.Type + 1)
	w.WriteUint16(uint16(current.Time))
	w.WriteUint16(uint16(current.Laps))
	w.WriteFloat32(s.dynamicGripValue())
	_ = w.WriteByte(car.SessionID)
	w.WriteInt64(signedMillisecondsSince(s.sessionStarted))

	checksumPaths := []string{
		"system/data/surfaces.ini",
		fmt.Sprintf("content/tracks/%s/data/surfaces.ini", cfg.Track),
		fmt.Sprintf("content/tracks/%s/models.ini", cfg.Track),
	}
	_ = w.WriteByte(byte(len(checksumPaths)))
	for _, path := range checksumPaths {
		if err := w.WriteString(path); err != nil {
			return nil, err
		}
	}
	if err := w.WriteString(cfg.LegalTyres); err != nil {
		return nil, err
	}
	w.WriteUint32(s.randomSeedValue())
	w.WriteUint32(millisecondsSince(s.startedAt))
	return w.Bytes(), nil
}

func (s *Server) sendHandshake(client *TCPClient) error {
	if client == nil || client.Car == nil {
		return ErrNotConnected
	}
	payload, err := s.marshalHandshake(client.Car)
	if err != nil {
		return err
	}
	return sendTCP(client, payload)
}

func (s *Server) sendCarList(client *TCPClient, start byte) error {
	if client == nil {
		return ErrNotConnected
	}
	cars := s.carListCars()
	startIndex := int(start)
	if startIndex > len(cars) {
		startIndex = len(cars)
	}
	count := len(cars) - startIndex
	if count > 10 {
		count = 10
	}
	w := protocol.NewWriter()
	_ = w.WriteByte(0x40)
	_ = w.WriteByte(start)
	_ = w.WriteByte(byte(count))
	for _, car := range cars[startIndex : startIndex+count] {
		_ = w.WriteByte(car.sessionID)
		if err := w.WriteString(car.model); err != nil {
			return err
		}
		if err := w.WriteString(car.skin); err != nil {
			return err
		}
		if err := w.WriteString(car.name); err != nil {
			return err
		}
		if err := w.WriteString(car.team); err != nil {
			return err
		}
		if err := w.WriteString(car.nation); err != nil {
			return err
		}
		_ = w.WriteByte(boolByte(car.spectator))
		for i := 0; i < 5; i++ {
			w.WriteFloat32(0)
		}
	}
	return sendTCP(client, w.Bytes())
}
