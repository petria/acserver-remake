package acp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"acserver/internal/protocol"
)

var networkAddressPattern = regexp.MustCompile(`(?:\[[0-9A-Fa-f:.]+\]|[0-9]{1,3}(?:\.[0-9]{1,3}){3}):[0-9]+`)

// Difference describes one original-versus-remake transcript mismatch.
type Difference struct {
	Scenario string `json:"scenario"`
	Field    string `json:"field"`
	Original string `json:"original"`
	Remake   string `json:"remake"`
}

// Report contains both transcripts and their normalized differences.
type Report struct {
	Scenario          string       `json:"scenario"`
	Original          Result       `json:"original"`
	Remake            Result       `json:"remake"`
	Differences       []Difference `json:"differences"`
	TimingDifferences []Difference `json:"timing_differences,omitempty"`
}

type comparableEvent struct {
	Client    int    `json:"client"`
	Direction string `json:"direction"`
	Transport string `json:"transport"`
	ID        byte   `json:"id"`
	Length    int    `json:"length"`
	Payload   string `json:"payload"`
}

// CompareResults compares each client's transcript in causal order. Fixed-layout
// payloads are compared byte-for-byte. Known dynamic messages are decoded and
// compared after normalizing only their random or clock-dependent fields.
func CompareResults(original, remake Result) Report {
	report := Report{
		Scenario:          original.Scenario,
		Original:          original,
		Remake:            remake,
		Differences:       []Difference{},
		TimingDifferences: []Difference{},
	}
	if original.Scenario != remake.Scenario {
		report.Differences = append(report.Differences, Difference{
			Scenario: original.Scenario,
			Field:    "scenario",
			Original: original.Scenario,
			Remake:   remake.Scenario,
		})
	}
	originalError := normalizeError(original.Error)
	remakeError := normalizeError(remake.Error)
	if originalError != remakeError {
		report.Differences = append(report.Differences, Difference{
			Scenario: original.Scenario,
			Field:    "error",
			Original: originalError,
			Remake:   remakeError,
		})
	}
	report.Differences = append(report.Differences, compareEventSequences(
		original.Scenario, original.Events, remake.Events, false, "",
	)...)
	report.TimingDifferences = compareEventSequences(
		original.Scenario, original.Events, remake.Events, true, "timing ",
	)
	return report
}

func compareEventSequences(scenario string, original, remake []Event, timing bool, prefix string) []Difference {
	differences := []Difference{}
	clients := make(map[int]bool, len(original)+len(remake))
	for _, event := range original {
		if isTimingEvent(event) == timing {
			clients[event.Client] = true
		}
	}
	for _, event := range remake {
		if isTimingEvent(event) == timing {
			clients[event.Client] = true
		}
	}
	orderedClients := make([]int, 0, len(clients))
	for client := range clients {
		orderedClients = append(orderedClients, client)
	}
	sort.Ints(orderedClients)
	for _, client := range orderedClients {
		originalEvents := canonicalClientEvents(original, client, timing)
		remakeEvents := canonicalClientEvents(remake, client, timing)
		count := len(originalEvents)
		if len(remakeEvents) > count {
			count = len(remakeEvents)
		}
		for index := 0; index < count; index++ {
			var originalEvent, remakeEvent comparableEvent
			originalDescription, remakeDescription := "missing", "missing"
			if index < len(originalEvents) {
				originalEvent = originalEvents[index]
				originalDescription = describeEvent(originalEvent)
			}
			if index < len(remakeEvents) {
				remakeEvent = remakeEvents[index]
				remakeDescription = describeEvent(remakeEvent)
			}
			if index < len(originalEvents) && index < len(remakeEvents) && originalEvent == remakeEvent {
				continue
			}
			differences = append(differences, Difference{
				Scenario: scenario,
				Field:    fmt.Sprintf("%sclient=%d event=%d", prefix, client, index),
				Original: originalDescription,
				Remake:   remakeDescription,
			})
		}
	}
	return differences
}

func canonicalClientEvents(events []Event, client int, timing bool) []comparableEvent {
	result := make([]comparableEvent, 0, len(events))
	for _, event := range events {
		if event.Client != client || isTimingEvent(event) != timing {
			continue
		}
		payload, length := normalizeEventPayload(event)
		result = append(result, comparableEvent{
			Client:    event.Client,
			Direction: event.Direction,
			Transport: event.Transport,
			ID:        event.ID,
			Length:    length,
			Payload:   payload,
		})
	}
	return result
}

// WriteReport writes a JSON differential report and creates its parent
// directory when needed.
func WriteReport(path string, reports []Report) error {
	if path == "" {
		return fmt.Errorf("acp: report path is empty")
	}
	sanitized := make([]Report, len(reports))
	for i, report := range reports {
		report.Original = sanitizeResult(report.Original)
		report.Remake = sanitizeResult(report.Remake)
		sanitized[i] = report
	}
	data, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if directory := filepath.Dir(path); directory != "." {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o644)
}

func sanitizeResult(result Result) Result {
	result.Error = normalizeError(result.Error)
	result.Events = append([]Event(nil), result.Events...)
	for i, event := range result.Events {
		if isDynamicMessage(event.ID) {
			event.Payload = "dynamic"
		} else {
			decoded, err := hex.DecodeString(event.Payload)
			if err == nil {
				digest := sha256.Sum256(decoded)
				event.Payload = hex.EncodeToString(digest[:])
			}
		}
		result.Events[i] = event
	}
	return result
}

func normalizeError(message string) string {
	return networkAddressPattern.ReplaceAllString(message, "<address>")
}

func isTimingEvent(event Event) bool {
	if event.Transport != "UDP" {
		return false
	}
	if event.Direction == "server-to-client" {
		return event.ID == protocol.MsgRaceStart || event.ID == protocol.MsgPing
	}
	return event.Direction == "client-to-server" && event.ID == protocol.MsgTimeSync
}

const normalizedPayloadLength = -1

// normalizeEventPayload returns a canonical payload and a length value. A
// negative length means the decoded representation already includes the
// structure that a raw length check would have compared. If decoding fails,
// the original payload and length are retained so the difference remains visible.
func normalizeEventPayload(event Event) (string, int) {
	payload, err := hex.DecodeString(event.Payload)
	if err != nil || len(payload) == 0 || payload[0] != event.ID {
		return event.Payload, event.Length
	}
	packet, err := protocol.NewPacket(payload)
	if err != nil {
		return event.Payload, event.Length
	}

	var normalized any
	switch {
	case event.Direction == "server-to-client" && event.ID == protocol.MsgHandshake:
		msg, err := protocol.ReadHandshakeMessage(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		// The differential runner uses different UDP ports and independent
		// random or clock state for the two processes.
		msg.UDPPort = 0
		msg.SunAngle = 0
		msg.TrackGrip = 0
		msg.SessionTime = 0
		msg.RandomSeed = 0
		msg.CurrentTime = 0
		normalized = msg
	case event.Direction == "server-to-client" && event.ID == protocol.MsgNewSession:
		msg, err := readSessionInfoForComparison(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		msg.DynamicGrip = 0
		msg.TimeDelta = 0
		normalized = msg
	case event.Direction == "server-to-client" && event.ID == protocol.MsgLapCompleted:
		msg, err := protocol.ReadLapCompletedServer(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		msg.TrailingFloat = 0
		if event.SessionTypeSet && event.SessionType == 3 {
			// Race entries carry server elapsed TotalTime, which differs
			// between the two sequentially executed server processes. Keep
			// session ID, lap count, finish flag, and ordering significant.
			for i := range msg.Entries {
				msg.Entries[i].EntryU32 = 0
			}
		}
		normalized = msg
	case event.Direction == "server-to-client" && event.ID == protocol.MsgRaceOver:
		if len(payload) < 2 || (len(payload)-2)%7 != 0 {
			return event.Payload, event.Length
		}
		msg, err := protocol.ReadRaceOverServer(packet.Reader, (len(payload)-2)/7)
		if err != nil {
			return event.Payload, event.Length
		}
		if event.SessionTypeSet && event.SessionType == 3 {
			// Race-over entries carry the same server elapsed total times as
			// lap broadcasts. Keep ordering, lap counts, and flags significant.
			for i := range msg.Entries {
				msg.Entries[i].EntryU32 = 0
			}
		}
		normalized = msg
	case event.Direction == "server-to-client" && event.ID == protocol.MsgWeather:
		msg, err := protocol.ReadWeatherMessage(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		// Weather section selection and variation are random in the original.
		msg.Ambient = 0
		msg.Road = 0
		msg.Graphics = ""
		msg.WindSpeed = 0
		msg.WindDirection = 0
		normalized = msg
	case event.Direction == "server-to-client" && event.ID == protocol.MsgSunAngle:
		msg, err := protocol.ReadSunAngleMessage(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		msg.Angle = 0
		normalized = msg
	case event.Direction == "server-to-client" && event.ID == protocol.MsgPing:
		msg, err := protocol.ReadPingMessage(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		msg.Time = 0
		msg.CurrentPing = 0
		normalized = msg
	case event.Direction == "client-to-server" && event.ID == protocol.MsgTimeSync:
		msg, err := protocol.ReadTimeSyncMessage(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		msg.ServerTime = 0
		normalized = msg
	case event.Direction == "server-to-client" && event.ID == protocol.MsgRaceStart:
		msg, err := protocol.ReadRaceStartMessage(packet.Reader)
		if err != nil {
			return event.Payload, event.Length
		}
		msg.SessionStart = 0
		msg.Now = 0
		msg.Ping = 0
		normalized = msg
	default:
		return event.Payload, event.Length
	}
	if err := packet.Finish(); err != nil {
		return event.Payload, event.Length
	}
	canonical, err := json.Marshal(normalized)
	if err != nil {
		return event.Payload, event.Length
	}
	return hex.EncodeToString(canonical), normalizedPayloadLength
}

func readSessionInfoForComparison(r *protocol.Reader) (*protocol.SessionInfo, error) {
	msg := &protocol.SessionInfo{}
	var err error
	if msg.Name, err = r.ReadString(); err != nil {
		return nil, err
	}
	if msg.Index, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Type, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if msg.Time, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.Laps, err = r.ReadUint16(); err != nil {
		return nil, err
	}
	if msg.DynamicGrip, err = r.ReadFloat32(); err != nil {
		return nil, err
	}
	if r.Remaining() < 8 {
		return nil, fmt.Errorf("protocol: session grid is missing its clock delta")
	}
	gridCount := r.Remaining() - 8
	if msg.Grid, err = r.ReadBytes(gridCount); err != nil {
		return nil, err
	}
	if msg.TimeDelta, err = r.ReadInt64(); err != nil {
		return nil, err
	}
	return msg, nil
}

func describeEvent(event comparableEvent) string {
	payload := event.Payload
	if payload != "dynamic" {
		decoded, err := hex.DecodeString(payload)
		if err == nil {
			digest := sha256.Sum256(decoded)
			payload = hex.EncodeToString(digest[:8])
		}
	}
	length := fmt.Sprintf("%d", event.Length)
	if event.Length == normalizedPayloadLength {
		length = "normalized"
	}
	return fmt.Sprintf("client=%d direction=%s transport=%s id=%02x length=%s payload=%s",
		event.Client, event.Direction, event.Transport, event.ID, length, payload)
}

func isDynamicMessage(id byte) bool {
	switch id {
	case 0x3E, 0x4A, 0x49, 0x54, 0x57, 0x78, 0xF8, 0xF9:
		return true
	default:
		return false
	}
}
