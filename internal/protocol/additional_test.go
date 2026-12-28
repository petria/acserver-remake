package protocol

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestReaderOffsetBytesAndCopy(t *testing.T) {
	r := NewReader([]byte{1, 2, 3})
	if r.Offset() != 0 || r.Remaining() != 3 {
		t.Fatalf("initial reader state = %d, %d", r.Offset(), r.Remaining())
	}
	b, err := r.ReadBytes(2)
	if err != nil || !reflect.DeepEqual(b, []byte{1, 2}) {
		t.Fatalf("ReadBytes = %v, %v", b, err)
	}
	b[0] = 99
	if r.data[0] != 1 {
		t.Fatal("ReadBytes returned an alias")
	}
	if r.Offset() != 2 || r.Remaining() != 1 {
		t.Fatalf("reader state = %d, %d", r.Offset(), r.Remaining())
	}
	if _, err := r.ReadBytes(-1); err == nil {
		t.Fatal("expected negative read error")
	}
	if _, err := r.ReadBytes(2); err == nil {
		t.Fatal("expected short read error")
	}
	if err := r.Finish(); err == nil {
		t.Fatal("expected trailing byte error")
	}
	if _, err := r.ReadByte(); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}
}

func TestReaderTruncatedPrimitives(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		read func(*Reader) error
	}{
		{name: "byte", read: func(r *Reader) error { _, err := r.ReadByte(); return err }},
		{name: "int16", data: []byte{1}, read: func(r *Reader) error { _, err := r.ReadInt16(); return err }},
		{name: "uint16", data: []byte{1}, read: func(r *Reader) error { _, err := r.ReadUint16(); return err }},
		{name: "int32", data: []byte{1, 2, 3}, read: func(r *Reader) error { _, err := r.ReadInt32(); return err }},
		{name: "int64", data: []byte{1, 2, 3}, read: func(r *Reader) error { _, err := r.ReadInt64(); return err }},
		{name: "uint64", data: []byte{1, 2, 3}, read: func(r *Reader) error { _, err := r.ReadUint64(); return err }},
		{name: "float32", data: []byte{1, 2, 3}, read: func(r *Reader) error { _, err := r.ReadFloat32(); return err }},
		{name: "stringW", data: []byte{1, 0}, read: func(r *Reader) error { _, err := r.ReadStringW(); return err }},
		{name: "bigStringW", data: []byte{1, 0, 0}, read: func(r *Reader) error { _, err := r.ReadBigStringW(); return err }},
		{name: "md5", data: make([]byte, 15), read: func(r *Reader) error { _, err := r.ReadMD5(); return err }},
		{name: "vecY", data: make([]byte, 4), read: func(r *Reader) error { _, err := r.ReadVec3f(); return err }},
		{name: "vecZ", data: make([]byte, 8), read: func(r *Reader) error { _, err := r.ReadVec3f(); return err }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.read(NewReader(test.data)); err == nil {
				t.Fatal("expected truncated input error")
			}
		})
	}
}

func TestAdditionalMessageCodecs(t *testing.T) {
	sun := &SunAngleMessage{Angle: 48.25}
	data, err := MarshalSunAngleMessage(sun)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := NewPacket(data)
	gotSun, err := ReadSunAngleMessage(packet.Reader)
	if err != nil || !reflect.DeepEqual(gotSun, sun) {
		t.Fatalf("sun angle = %#v, %v", gotSun, err)
	}

	data, err = MarshalLobbyCheckResponse(18081)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotLobby, err := ReadLobbyCheckResponse(packet.Reader)
	if err != nil || gotLobby.HTTPPort != 18081 {
		t.Fatalf("lobby response = %#v, %v", gotLobby, err)
	}

	data, err = MarshalP2PServerMessage(7, &P2PMessage{Count: 0x1234, Control: 0xAB})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(data, []byte{MsgP2P, 7, 0x34, 0x12, 0xAB}) {
		t.Fatalf("server P2P = %x", data)
	}
}

func TestMessageValidationErrors(t *testing.T) {
	if _, err := MarshalDriverListMessage(&DriverListMessage{Entries: make([]DriverListEntry, 256)}); err == nil {
		t.Fatal("expected driver list size error")
	}
	if _, err := MarshalCarSettingsMessage(&CarSettingsMessage{Entries: make([]CarSettingsEntry, 256)}); err == nil {
		t.Fatal("expected car settings size error")
	}
	if _, err := MarshalLapCompletedServer(&LapCompletedServer{Entries: make([]LapResultEntry, 256)}); err == nil {
		t.Fatal("expected lap result size error")
	}
	if _, err := MarshalSetupMessage(&SetupMessage{Entries: make([]SetupEntry, 256)}); err == nil {
		t.Fatal("expected setup size error")
	}
	if _, err := MarshalDRSMessage(&DRSMessage{Zones: make([]DRSZone, 256)}); err == nil {
		t.Fatal("expected DRS size error")
	}
	if _, err := MarshalChatMessage(&ChatMessage{Text: strings.Repeat("x", 256)}); !errors.Is(err, ErrStringTooLong) {
		t.Fatalf("chat string error = %v", err)
	}
	if _, err := ReadSessionInfo(NewReader(nil), false, -1); err == nil {
		t.Fatal("expected negative grid count error")
	}
	if _, err := ReadSessionInfo(NewReader(nil), false, MaxPacketSize+1); err == nil {
		t.Fatal("expected large grid count error")
	}
	if _, err := ReadRaceOverServer(NewReader(nil), -1); err == nil {
		t.Fatal("expected negative race-over count error")
	}
	if _, err := ReadRaceOverServer(NewReader(nil), MaxPacketSize/7+1); err == nil {
		t.Fatal("expected large race-over count error")
	}
	packet, _ := NewPacket(append([]byte{MsgLapCompleted}, make([]byte, 7)...))
	if _, err := ReadLapCompletedServerWithLocalCarCount(packet.Reader, MaxPacketSize/8); err == nil {
		t.Fatal("expected invalid local lap count error")
	}
	if err := NewWriter().WriteBigStringW(strings.Repeat("x", 65536)); !errors.Is(err, ErrStringTooLong) {
		t.Fatalf("big string error = %v", err)
	}
}
