package protocol

import (
	"bytes"
	"testing"
)

func TestPickupMessageWireLayout(t *testing.T) {
	packet, err := MarshalPickupMessage(&PickupMessage{
		SessionID:  1,
		DriverName: "Test Player 1",
		Nation:     "TST",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x5A, 0x01, 0x0D}
	want = append(want, []byte("Test Player 1")...)
	want = append(want, 0x03, 'T', 'S', 'T')
	if !bytes.Equal(packet, want) {
		t.Fatalf("pickup packet = %x, want %x", packet, want)
	}
}

func TestRaceStartMessageWireLayout(t *testing.T) {
	packet, err := MarshalRaceStartMessage(&RaceStartMessage{
		SessionStart: 1,
		Now:          1001,
		Ping:         0,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x57, 0x01, 0x00, 0x00, 0x00, 0xE9, 0x03, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(packet, want) {
		t.Fatalf("race-start packet = %x, want %x", packet, want)
	}
}
