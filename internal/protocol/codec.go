package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const MaxPacketSize = 2048

var (
	ErrPacketTooLarge = errors.New("protocol: packet exceeds 2048 bytes")
	ErrStringTooLong  = errors.New("protocol: string exceeds its length prefix")
)

// Vec3f is the wire representation of three consecutive float32 values.
type Vec3f struct {
	X float32
	Y float32
	Z float32
}

// Reader reads the ACP primitive encoding from a packet payload.
type Reader struct {
	data []byte
	off  int
}

func NewReader(data []byte) *Reader {
	return &Reader{data: data}
}

func (r *Reader) Offset() int {
	return r.off
}

func (r *Reader) Remaining() int {
	return len(r.data) - r.off
}

func (r *Reader) read(n int) ([]byte, error) {
	if n < 0 || n > r.Remaining() {
		return nil, fmt.Errorf("protocol: need %d bytes at offset %d, have %d", n, r.off, r.Remaining())
	}
	b := r.data[r.off : r.off+n]
	r.off += n
	return b, nil
}

func (r *Reader) ReadBytes(n int) ([]byte, error) {
	b, err := r.read(n)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), b...), nil
}

func (r *Reader) ReadByte() (byte, error) {
	b, err := r.read(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (r *Reader) ReadInt16() (int16, error) {
	b, err := r.read(2)
	if err != nil {
		return 0, err
	}
	return int16(binary.LittleEndian.Uint16(b)), nil
}

func (r *Reader) ReadUint16() (uint16, error) {
	b, err := r.read(2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

func (r *Reader) ReadInt32() (int32, error) {
	b, err := r.read(4)
	if err != nil {
		return 0, err
	}
	return int32(binary.LittleEndian.Uint32(b)), nil
}

func (r *Reader) ReadUint32() (uint32, error) {
	b, err := r.read(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (r *Reader) ReadInt64() (int64, error) {
	b, err := r.read(8)
	if err != nil {
		return 0, err
	}
	return int64(binary.LittleEndian.Uint64(b)), nil
}

func (r *Reader) ReadUint64() (uint64, error) {
	b, err := r.read(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func (r *Reader) ReadFloat32() (float32, error) {
	b, err := r.read(4)
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(binary.LittleEndian.Uint32(b)), nil
}

// ReadString reads the one-byte-length-prefixed raw byte string used by ACP.
func (r *Reader) ReadString() (string, error) {
	n, err := r.ReadByte()
	if err != nil {
		return "", err
	}
	b, err := r.read(int(n))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (r *Reader) readRunes(n int) (string, error) {
	runes := make([]rune, n)
	for i := range runes {
		v, err := r.ReadUint32()
		if err != nil {
			return "", err
		}
		runes[i] = rune(v)
	}
	return string(runes), nil
}

// ReadStringW reads a one-byte rune count followed by four-byte rune values.
func (r *Reader) ReadStringW() (string, error) {
	n, err := r.ReadByte()
	if err != nil {
		return "", err
	}
	return r.readRunes(int(n))
}

// ReadBigStringW reads a two-byte rune count followed by four-byte rune values.
func (r *Reader) ReadBigStringW() (string, error) {
	n, err := r.ReadUint16()
	if err != nil {
		return "", err
	}
	return r.readRunes(int(n))
}

func (r *Reader) ReadMD5() ([16]byte, error) {
	b, err := r.read(16)
	if err != nil {
		return [16]byte{}, err
	}
	var sum [16]byte
	copy(sum[:], b)
	return sum, nil
}

func (r *Reader) ReadVec3f() (Vec3f, error) {
	var v Vec3f
	var err error
	if v.X, err = r.ReadFloat32(); err != nil {
		return Vec3f{}, err
	}
	if v.Y, err = r.ReadFloat32(); err != nil {
		return Vec3f{}, err
	}
	if v.Z, err = r.ReadFloat32(); err != nil {
		return Vec3f{}, err
	}
	return v, nil
}

func (r *Reader) Finish() error {
	if r.Remaining() != 0 {
		return fmt.Errorf("protocol: %d trailing bytes at offset %d", r.Remaining(), r.off)
	}
	return nil
}

// Writer writes the ACP primitive encoding into a packet payload.
type Writer struct {
	buf bytes.Buffer
}

func NewWriter() *Writer {
	return &Writer{}
}

func (w *Writer) WriteBytes(b []byte) {
	_, _ = w.buf.Write(b)
}

func (w *Writer) WriteByte(v byte) error {
	return w.buf.WriteByte(v)
}

func (w *Writer) WriteInt16(v int16) {
	w.WriteUint16(uint16(v))
}

func (w *Writer) WriteUint16(v uint16) {
	var b [2]byte
	binary.LittleEndian.PutUint16(b[:], v)
	w.WriteBytes(b[:])
}

func (w *Writer) WriteInt32(v int32) {
	w.WriteUint32(uint32(v))
}

func (w *Writer) WriteUint32(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	w.WriteBytes(b[:])
}

func (w *Writer) WriteInt64(v int64) {
	w.WriteUint64(uint64(v))
}

func (w *Writer) WriteUint64(v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	w.WriteBytes(b[:])
}

func (w *Writer) WriteFloat32(v float32) {
	w.WriteUint32(math.Float32bits(v))
}

func (w *Writer) WriteString(s string) error {
	if len(s) > 255 {
		return fmt.Errorf("%w: %d bytes", ErrStringTooLong, len(s))
	}
	w.WriteByte(byte(len(s)))
	w.WriteBytes([]byte(s))
	return nil
}

func (w *Writer) WriteStringW(s string) error {
	runes := []rune(s)
	if len(runes) > 255 {
		return fmt.Errorf("%w: %d runes", ErrStringTooLong, len(runes))
	}
	w.WriteByte(byte(len(runes)))
	for _, r := range runes {
		w.WriteUint32(uint32(r))
	}
	return nil
}

func (w *Writer) WriteBigStringW(s string) error {
	runes := []rune(s)
	if len(runes) > 65535 {
		return fmt.Errorf("%w: %d runes", ErrStringTooLong, len(runes))
	}
	w.WriteUint16(uint16(len(runes)))
	for _, r := range runes {
		w.WriteUint32(uint32(r))
	}
	return nil
}

func (w *Writer) WriteMD5(sum [16]byte) {
	w.WriteBytes(sum[:])
}

func (w *Writer) WriteVec3f(v Vec3f) {
	w.WriteFloat32(v.X)
	w.WriteFloat32(v.Y)
	w.WriteFloat32(v.Z)
}

func (w *Writer) Bytes() []byte {
	return append([]byte(nil), w.buf.Bytes()...)
}
