package protocol

import (
	"encoding/hex"
	"testing"
)

func TestMarshalCarUpdateRelayMatchesOriginalPacket(t *testing.T) {
	msg := &CarUpdateRelay{
		SessionID:        1,
		PakSequenceID:    0,
		Timestamp:        1000,
		Ping:             0,
		Pos:              Vec3f{X: 1, Y: 2, Z: 3},
		Rotation:         Vec3f{X: 0.1, Y: 0.2, Z: 0.3},
		Velocity:         Vec3f{X: 4, Y: 5, Z: 6},
		TyreAngularSpeed: [4]byte{10, 20, 30, 40},
		SteerAngle:       5,
		WheelAngle:       6,
		EngineRPM:        5000,
		Gear:             3,
		StatusBytes:      0,
		PerformanceDelta: 0,
		Gas:              1,
	}
	packet, err := MarshalCarUpdateRelay(msg)
	if err != nil {
		t.Fatal(err)
	}
	want, err := hex.DecodeString("460100e803000000000000803f0000004000004040cdcccc3dcdcc4c3e9a99993e000080400000a0400000c0400a141e28050688130300000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if len(packet) != 61 {
		t.Fatalf("relay packet length = %d, want 61", len(packet))
	}
	if string(packet) != string(want) {
		t.Fatalf("relay packet = %x, want %x", packet, want)
	}
}
