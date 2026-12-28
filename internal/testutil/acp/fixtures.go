package acp

import (
	"fmt"

	"acserver/internal/protocol"
)

// TestAdminPassword is a dummy credential for isolated test servers. It is not
// a captured or production credential.
const TestAdminPassword = "test-admin"

// DefaultConnectionRequest returns a synthetic pickup connection request.
func DefaultConnectionRequest(index int) *protocol.ConnectionRequest {
	return &protocol.ConnectionRequest{
		ClientVersion: protocol.ProtocolVersion,
		GUID:          fmt.Sprintf("test-guid-%02d", index),
		Name:          fmt.Sprintf("Test Player %d", index),
		Team:          "Test Team",
		Nation:        "TST",
		RequestedCar:  "bmw_m3_e30",
		Password:      "",
		Pickup:        true,
	}
}

// DefaultCarUpdate returns a deterministic, valid car-update body.
func DefaultCarUpdate(sequence byte) protocol.CarUpdate {
	return protocol.CarUpdate{
		PakSequenceID:    sequence,
		RemoteTimestamp:  uint32(1000) + uint32(sequence)*100,
		Pos:              protocol.Vec3f{X: 1, Y: 2, Z: 3},
		Rotation:         protocol.Vec3f{X: 0.1, Y: 0.2, Z: 0.3},
		Velocity:         protocol.Vec3f{X: 4, Y: 5, Z: 6},
		TyreAngularSpeed: [4]byte{10, 20, 30, 40},
		SteerAngle:       5,
		WheelAngle:       6,
		EngineRPM:        5000,
		Gear:             3,
		StatusBytes:      0,
		PerformanceDelta: 0,
		Gas:              1,
		NormalizedPos:    0.5,
	}
}
