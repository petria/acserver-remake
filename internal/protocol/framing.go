package protocol

import (
	"encoding/binary"
	"fmt"
	"io"
)

// MarshalTCPFrame adds the two-byte little-endian payload length used by ACP.
func MarshalTCPFrame(payload []byte) ([]byte, error) {
	if len(payload) > MaxPacketSize {
		return nil, ErrPacketTooLarge
	}
	frame := make([]byte, 2+len(payload))
	binary.LittleEndian.PutUint16(frame[:2], uint16(len(payload)))
	copy(frame[2:], payload)
	return frame, nil
}

// ReadTCPFrame reads one length-prefixed payload from a stream.
func ReadTCPFrame(r io.Reader) ([]byte, error) {
	var prefix [2]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return nil, err
	}
	n := int(binary.LittleEndian.Uint16(prefix[:]))
	if n > MaxPacketSize {
		return nil, fmt.Errorf("%w: %d byte payload", ErrPacketTooLarge, n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// MarshalUDPPacket creates one datagram with a message identifier first.
func MarshalUDPPacket(id byte, payload []byte) ([]byte, error) {
	if len(payload)+1 > MaxPacketSize {
		return nil, ErrPacketTooLarge
	}
	packet := make([]byte, 1+len(payload))
	packet[0] = id
	copy(packet[1:], payload)
	return packet, nil
}

// Packet is a UDP datagram after its identifier has been consumed.
type Packet struct {
	ID     byte
	Reader *Reader
	Raw    []byte
}

func NewPacket(data []byte) (*Packet, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("protocol: empty UDP packet")
	}
	return &Packet{ID: data[0], Reader: NewReader(data[1:]), Raw: append([]byte(nil), data...)}, nil
}

func (p *Packet) Finish() error {
	return p.Reader.Finish()
}
