package protocol

import (
	"reflect"
	"testing"
)

func testCollisionEvents() []ClientEvent {
	return []ClientEvent{
		{
			Type:          ClientEventCollisionCar,
			CarID:         99,
			OtherCarID:    7,
			ImpactSpeed:   12.5,
			WorldPosition: Vec3f{X: 1, Y: 2, Z: 3},
			RelPosition:   Vec3f{X: 4, Y: 5, Z: 6},
		},
		{
			Type:          ClientEventCollisionEnv,
			CarID:         88,
			ImpactSpeed:   3.25,
			WorldPosition: Vec3f{X: -1, Y: -2, Z: -3},
			RelPosition:   Vec3f{X: 7, Y: 8, Z: 9},
		},
	}
}

func TestClientEventTCPBatchRoundTrip(t *testing.T) {
	want := testCollisionEvents()
	data, err := MarshalClientEvents(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 62 || data[0] != MsgClientEvent {
		t.Fatalf("TCP batch length/id = %d/%x", len(data), data[0])
	}
	packet, err := NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadClientEvents(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("event count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		want[i].CarID = 0
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("event %d = %#v, want %#v", i, got[i], want[i])
		}
	}
}

func TestUDPCollisionRoundTrip(t *testing.T) {
	for _, want := range testCollisionEvents() {
		data, err := MarshalUDPCollisionEvent(&want)
		if err != nil {
			t.Fatal(err)
		}
		packet, err := NewPacket(data)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReadUDPCollisionEvent(packet.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if err := packet.Finish(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*got, want) {
			t.Fatalf("UDP event = %#v, want %#v", *got, want)
		}
	}
}

func TestEndSessionAndProtocolErrorRoundTrip(t *testing.T) {
	for _, test := range []struct {
		id      byte
		value   string
		marshal func(string) ([]byte, error)
		read    func(*Reader) (string, error)
	}{
		{id: MsgEndSession, value: "results/2026_01_02_03_04_05_PRACTICE.json", marshal: MarshalEndSession, read: ReadEndSession},
		{id: MsgEndSession, value: "results/å.json", marshal: MarshalEndSession, read: ReadEndSession},
		{id: MsgProtocolError, value: "bad plugin request", marshal: MarshalProtocolError, read: ReadProtocolError},
	} {
		data, err := test.marshal(test.value)
		if err != nil {
			t.Fatal(err)
		}
		packet, err := NewPacket(data)
		if err != nil {
			t.Fatal(err)
		}
		if packet.ID != test.id {
			t.Fatalf("packet ID = %x, want %x", packet.ID, test.id)
		}
		got, err := test.read(packet.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if err := packet.Finish(); err != nil {
			t.Fatal(err)
		}
		if got != test.value {
			t.Fatalf("value = %q, want %q", got, test.value)
		}
	}
}

func TestClientEventValidation(t *testing.T) {
	if _, err := MarshalClientEvents([]ClientEvent{{Type: 99}}); err == nil {
		t.Fatal("unknown TCP event type was accepted")
	}
	if _, err := MarshalUDPCollisionEvent(nil); err == nil {
		t.Fatal("nil UDP event was accepted")
	}
	if _, err := ReadClientEvents(NewReader([]byte{1, 0})); err == nil {
		t.Fatal("truncated TCP event was accepted")
	}
	if _, err := ReadUDPCollisionEvent(NewReader([]byte{99})); err == nil {
		t.Fatal("unknown UDP event type was accepted")
	}
}

func TestTCPClientEventBroadcastAndUnknownTypes(t *testing.T) {
	data := []byte{MsgClientEvent, 3, 0, ClientEventBroadcast, 99, ClientEventBroadcast}
	packet, err := NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	events, err := ReadClientEvents(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Type != ClientEventBroadcast || events[1].Type != 99 || events[2].Type != ClientEventBroadcast {
		t.Fatalf("events = %#v", events)
	}
	encoded, err := MarshalClientEvents([]ClientEvent{{Type: ClientEventBroadcast}})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{MsgClientEvent, 1, 0, ClientEventBroadcast}
	if !reflect.DeepEqual(encoded, want) {
		t.Fatalf("broadcast batch = %x, want %x", encoded, want)
	}
}
