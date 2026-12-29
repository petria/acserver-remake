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
	Scenario    string       `json:"scenario"`
	Original    Result       `json:"original"`
	Remake      Result       `json:"remake"`
	Differences []Difference `json:"differences"`
}

type comparableEvent struct {
	Client    int    `json:"client"`
	Direction string `json:"direction"`
	Transport string `json:"transport"`
	ID        byte   `json:"id"`
	Length    int    `json:"length"`
	Payload   string `json:"payload"`
}

// CompareResults compares transcripts as message multisets after applying the
// documented dynamic payload and address rules. Static payloads are compared
// byte-for-byte. Dynamic payloads retain their message ID and length but ignore
// their variable body.
func CompareResults(original, remake Result) Report {
	report := Report{
		Scenario:    original.Scenario,
		Original:    original,
		Remake:      remake,
		Differences: []Difference{},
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
	originalCounts := eventCounts(original.Events)
	remakeCounts := eventCounts(remake.Events)
	keys := make(map[comparableEvent]bool, len(originalCounts)+len(remakeCounts))
	for event := range originalCounts {
		keys[event] = true
	}
	for event := range remakeCounts {
		keys[event] = true
	}
	orderedKeys := make([]comparableEvent, 0, len(keys))
	for event := range keys {
		orderedKeys = append(orderedKeys, event)
	}
	sort.Slice(orderedKeys, func(i, j int) bool {
		return comparableEventLess(orderedKeys[i], orderedKeys[j])
	})
	for _, event := range orderedKeys {
		originalCount := originalCounts[event]
		remakeCount := remakeCounts[event]
		if originalCount == remakeCount {
			continue
		}
		report.Differences = append(report.Differences, Difference{
			Scenario: original.Scenario,
			Field:    "event " + describeEvent(event),
			Original: fmt.Sprintf("count=%d", originalCount),
			Remake:   fmt.Sprintf("count=%d", remakeCount),
		})
	}
	return report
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

func canonicalEvents(events []Event) []comparableEvent {
	result := make([]comparableEvent, 0, len(events))
	for _, event := range events {
		payload := event.Payload
		if isDynamicMessage(event.ID) {
			payload = "dynamic"
		}
		result = append(result, comparableEvent{
			Client:    event.Client,
			Direction: event.Direction,
			Transport: event.Transport,
			ID:        event.ID,
			Length:    event.Length,
			Payload:   payload,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return comparableEventLess(result[i], result[j])
	})
	return result
}

func eventCounts(events []Event) map[comparableEvent]int {
	counts := make(map[comparableEvent]int)
	for _, event := range canonicalEvents(events) {
		counts[event]++
	}
	return counts
}

func comparableEventLess(left, right comparableEvent) bool {
	if left.Client != right.Client {
		return left.Client < right.Client
	}
	if left.Direction != right.Direction {
		return left.Direction < right.Direction
	}
	if left.Transport != right.Transport {
		return left.Transport < right.Transport
	}
	if left.ID != right.ID {
		return left.ID < right.ID
	}
	if left.Length != right.Length {
		return left.Length < right.Length
	}
	return left.Payload < right.Payload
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
	return fmt.Sprintf("client=%d direction=%s transport=%s id=%02x length=%d payload=%s",
		event.Client, event.Direction, event.Transport, event.ID, event.Length, payload)
}

func isDynamicMessage(id byte) bool {
	switch id {
	case 0x3E, 0x4A, 0x49, 0x54, 0x57, 0x78, 0xF8, 0xF9:
		return true
	default:
		return false
	}
}
