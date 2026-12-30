package protocol

import (
	"reflect"
	"testing"
)

func TestReadHandshakeMessageCompletePacket(t *testing.T) {
	want := &HandshakeMessage{
		ServerName:             "Server λ",
		UDPPort:                9600,
		RefreshRateHz:          18,
		TrackName:              "magione",
		TrackConfig:            "default",
		CarModel:               "bmw_m3_e30",
		CarSkin:                "alpine_white_I",
		SunAngle:               48.5,
		AllowedTyresOutCount:   2,
		AllowTyreBlankets:      1,
		TractionControlAllowed: 1,
		ABSAllowed:             1,
		StabilityAllowed:       0,
		AutoClutchAllowed:      0,
		JumpStartPenaltyMode:   2,
		MechanicalDamageRate:   1.25,
		FuelConsumptionRate:    0.75,
		TyreConsumptionRate:    1.5,
		IsVirtualMirrorForced:  1,
		MaxContactsPerKm:       5,
		RaceOverTime:           180000,
		ResultScreenTime:       10000,
		HasExtraLap:            1,
		IsGasPenaltyDisabled:   0,
		PitWindowStart:         10,
		PitWindowEnd:           20,
		InvertedGridPositions:  -1,
		SessionID:              3,
		Sessions: []HandshakeSession{
			{Type: 1, Laps: 0, Time: 10},
			{Type: 3, Laps: 5, Time: 60},
		},
		CurrentSession: HandshakeCurrentSession{
			Name: "Practice", Index: 0, Type: 1, Time: 10, Laps: 0,
		},
		TrackGrip:     0.89,
		SpawnPosition: 3,
		SessionTime:   -1234,
		ChecksumPaths: []string{"content/tracks/magione/data", "content/cars/bmw_m3_e30/data.acd"},
		LegalTyres:    "SV",
		RandomSeed:    0xAABBCCDD,
		CurrentTime:   123456,
	}
	body := marshalCompleteHandshakeForTest(t, want)
	packet, err := NewPacket(append([]byte{MsgHandshake}, body...))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadHandshakeMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("handshake = %#v, want %#v", got, want)
	}
}

func TestReadHandshakeMessageRejectsTruncationAndTrailingData(t *testing.T) {
	body := marshalCompleteHandshakeForTest(t, &HandshakeMessage{
		ServerName:     "test",
		Sessions:       []HandshakeSession{{Type: 1, Time: 10}},
		CurrentSession: HandshakeCurrentSession{Name: "Practice", Type: 1, Time: 10},
		ChecksumPaths:  []string{"track"},
	})
	for length := 0; length < len(body); length++ {
		if length == 0 {
			if _, err := ReadHandshakeMessage(NewReader(nil)); err == nil {
				t.Fatal("empty handshake was accepted")
			}
			continue
		}
		packet, err := NewPacket(body[:length])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadHandshakeMessage(packet.Reader); err == nil {
			t.Fatalf("truncated handshake of %d bytes was accepted", length)
		}
	}
	packet, err := NewPacket(append(append([]byte(nil), body...), 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadHandshakeMessage(packet.Reader); err == nil {
		t.Fatal("handshake with trailing data was accepted")
	}
}

func marshalCompleteHandshakeForTest(t *testing.T, msg *HandshakeMessage) []byte {
	t.Helper()
	w := NewWriter()
	if err := w.WriteStringW(msg.ServerName); err != nil {
		t.Fatal(err)
	}
	w.WriteUint16(msg.UDPPort)
	_ = w.WriteByte(msg.RefreshRateHz)
	for _, value := range []string{msg.TrackName, msg.TrackConfig, msg.CarModel, msg.CarSkin} {
		if err := w.WriteString(value); err != nil {
			t.Fatal(err)
		}
	}
	w.WriteFloat32(msg.SunAngle)
	w.WriteInt16(msg.AllowedTyresOutCount)
	for _, value := range []byte{
		msg.AllowTyreBlankets, msg.TractionControlAllowed, msg.ABSAllowed,
		msg.StabilityAllowed, msg.AutoClutchAllowed, msg.JumpStartPenaltyMode,
	} {
		_ = w.WriteByte(value)
	}
	for _, value := range []float32{msg.MechanicalDamageRate, msg.FuelConsumptionRate, msg.TyreConsumptionRate} {
		w.WriteFloat32(value)
	}
	_ = w.WriteByte(msg.IsVirtualMirrorForced)
	_ = w.WriteByte(msg.MaxContactsPerKm)
	w.WriteUint32(msg.RaceOverTime)
	w.WriteUint32(msg.ResultScreenTime)
	_ = w.WriteByte(msg.HasExtraLap)
	_ = w.WriteByte(msg.IsGasPenaltyDisabled)
	w.WriteInt16(msg.PitWindowStart)
	w.WriteInt16(msg.PitWindowEnd)
	w.WriteInt16(msg.InvertedGridPositions)
	_ = w.WriteByte(msg.SessionID)
	_ = w.WriteByte(byte(len(msg.Sessions)))
	for _, session := range msg.Sessions {
		_ = w.WriteByte(session.Type)
		w.WriteUint16(session.Laps)
		w.WriteUint16(session.Time)
	}
	current := msg.CurrentSession
	if err := w.WriteString(current.Name); err != nil {
		t.Fatal(err)
	}
	_ = w.WriteByte(current.Index)
	_ = w.WriteByte(current.Type)
	w.WriteUint16(current.Time)
	w.WriteUint16(current.Laps)
	w.WriteFloat32(msg.TrackGrip)
	_ = w.WriteByte(msg.SpawnPosition)
	w.WriteInt64(msg.SessionTime)
	_ = w.WriteByte(byte(len(msg.ChecksumPaths)))
	for _, path := range msg.ChecksumPaths {
		if err := w.WriteString(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.WriteString(msg.LegalTyres); err != nil {
		t.Fatal(err)
	}
	w.WriteUint32(msg.RandomSeed)
	w.WriteUint32(msg.CurrentTime)
	return w.Bytes()
}
