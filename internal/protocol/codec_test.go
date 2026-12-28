package protocol

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestPrimitiveRoundTrip(t *testing.T) {
	w := NewWriter()
	w.WriteByte(0xAB)
	w.WriteInt16(-1234)
	w.WriteUint16(0xBEEF)
	w.WriteInt32(-123456)
	w.WriteUint32(0xDEADBEEF)
	w.WriteInt64(-1234567890123)
	w.WriteUint64(0xFEDCBA9876543210)
	w.WriteFloat32(1.25)
	if err := w.WriteString("raw"); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteStringW("héllo"); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteBigStringW("wide world"); err != nil {
		t.Fatal(err)
	}
	sum := [16]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	w.WriteMD5(sum)
	w.WriteVec3f(Vec3f{X: 1, Y: 2, Z: 3})

	r := NewReader(w.Bytes())
	if got, _ := r.ReadByte(); got != 0xAB {
		t.Fatalf("byte = %x", got)
	}
	if got, _ := r.ReadInt16(); got != -1234 {
		t.Fatalf("int16 = %d", got)
	}
	if got, _ := r.ReadUint16(); got != 0xBEEF {
		t.Fatalf("uint16 = %x", got)
	}
	if got, _ := r.ReadInt32(); got != -123456 {
		t.Fatalf("int32 = %d", got)
	}
	if got, _ := r.ReadUint32(); got != 0xDEADBEEF {
		t.Fatalf("uint32 = %x", got)
	}
	if got, _ := r.ReadInt64(); got != -1234567890123 {
		t.Fatalf("int64 = %d", got)
	}
	if got, _ := r.ReadUint64(); got != 0xFEDCBA9876543210 {
		t.Fatalf("uint64 = %x", got)
	}
	if got, _ := r.ReadFloat32(); got != 1.25 {
		t.Fatalf("float32 = %f", got)
	}
	if got, _ := r.ReadString(); got != "raw" {
		t.Fatalf("string = %q", got)
	}
	if got, _ := r.ReadStringW(); got != "héllo" {
		t.Fatalf("stringW = %q", got)
	}
	if got, _ := r.ReadBigStringW(); got != "wide world" {
		t.Fatalf("bigStringW = %q", got)
	}
	if got, _ := r.ReadMD5(); got != sum {
		t.Fatalf("MD5 = %x", got)
	}
	if got, _ := r.ReadVec3f(); !reflect.DeepEqual(got, Vec3f{X: 1, Y: 2, Z: 3}) {
		t.Fatalf("Vec3f = %#v", got)
	}
	if err := r.Finish(); err != nil {
		t.Fatal(err)
	}
}

func TestStringLengthLimits(t *testing.T) {
	if err := NewWriter().WriteString(strings.Repeat("x", 256)); !errors.Is(err, ErrStringTooLong) {
		t.Fatalf("WriteString error = %v", err)
	}
	if err := NewWriter().WriteStringW(strings.Repeat("x", 256)); !errors.Is(err, ErrStringTooLong) {
		t.Fatalf("WriteStringW error = %v", err)
	}
}

func TestReaderRejectsTruncatedInput(t *testing.T) {
	r := NewReader([]byte{1, 2})
	if _, err := r.ReadUint32(); err == nil {
		t.Fatal("expected truncated uint32 error")
	}
	r = NewReader([]byte{3, 'a'})
	if _, err := r.ReadString(); err == nil {
		t.Fatal("expected truncated string error")
	}
}

func TestTCPFrameRoundTrip(t *testing.T) {
	payload := []byte{0x3D, 1, 2, 3}
	frame, err := MarshalTCPFrame(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(frame[:2], []byte{4, 0}) {
		t.Fatalf("prefix = %x", frame[:2])
	}
	got, err := ReadTCPFrame(bytes.NewReader(frame))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload = %x", got)
	}
}

func TestTCPFrameRejectsOversizeAndTruncation(t *testing.T) {
	if _, err := MarshalTCPFrame(make([]byte, MaxPacketSize+1)); !errors.Is(err, ErrPacketTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
	oversizePrefix := []byte{0x01, 0x08}
	if _, err := ReadTCPFrame(bytes.NewReader(oversizePrefix)); !errors.Is(err, ErrPacketTooLarge) {
		t.Fatalf("oversize prefix error = %v", err)
	}
	if _, err := ReadTCPFrame(bytes.NewReader([]byte{2, 0, 1})); err == nil {
		t.Fatal("expected truncated payload error")
	}
}

func TestUDPPacket(t *testing.T) {
	data, err := MarshalUDPPacket(0x46, []byte{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	packet, err := NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	if packet.ID != 0x46 {
		t.Fatalf("ID = %x", packet.ID)
	}
	if got, _ := packet.Reader.ReadByte(); got != 1 {
		t.Fatalf("first payload byte = %d", got)
	}
	if _, err := NewPacket(nil); err == nil {
		t.Fatal("expected empty packet error")
	}
	if _, err := MarshalUDPPacket(1, make([]byte, MaxPacketSize)); !errors.Is(err, ErrPacketTooLarge) {
		t.Fatalf("oversize UDP error = %v", err)
	}
}
