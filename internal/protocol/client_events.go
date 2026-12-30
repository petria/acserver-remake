package protocol

import "fmt"

const (
	// MsgEndSession is the UDP plugin notification for a saved result file.
	MsgEndSession = 0x37
	// MsgProtocolError is the UDP plugin error response.
	MsgProtocolError = 0x3C
	// MsgClientEvent is used by both the game TCP event batch and the UDP
	// plugin collision notification. Their payload layouts differ.
	MsgClientEvent = 0x82

	ClientEventCollisionCar = 10
	ClientEventCollisionEnv = 11
	ClientEventBroadcast    = 12
)

const minClientEventSize = 1 + 4 + 3*4 + 3*4

// ClientEvent describes one collision. For a TCP event CarID is implicit in
// the connection and is filled in by the server. For a UDP event CarID is the
// first car in the packet, and OtherCarID is present only for car collisions.
type ClientEvent struct {
	Type          byte
	CarID         byte
	OtherCarID    byte
	ImpactSpeed   float32
	WorldPosition Vec3f
	RelPosition   Vec3f
}

func validClientEventType(eventType byte) bool {
	return eventType == ClientEventCollisionCar || eventType == ClientEventCollisionEnv
}

func readClientEventFields(r *Reader, event *ClientEvent) error {
	var err error
	if event.ImpactSpeed, err = r.ReadFloat32(); err != nil {
		return err
	}
	if event.WorldPosition, err = r.ReadVec3f(); err != nil {
		return err
	}
	if event.RelPosition, err = r.ReadVec3f(); err != nil {
		return err
	}
	return nil
}

func writeClientEventFields(w *Writer, event *ClientEvent) {
	w.WriteFloat32(event.ImpactSpeed)
	w.WriteVec3f(event.WorldPosition)
	w.WriteVec3f(event.RelPosition)
}

// ReadClientEvent reads one event from a TCP client-event batch. The
// reporting car is deliberately not read because it belongs to the TCP
// connection rather than to the wire payload.
func ReadClientEvent(r *Reader) (*ClientEvent, error) {
	eventType, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	event := &ClientEvent{Type: eventType}
	if !validClientEventType(eventType) {
		// The original TCP loop consumes only the type byte for broadcast and
		// unknown events. Any following byte is the next event's type.
		return event, nil
	}
	if eventType == ClientEventCollisionCar {
		if event.OtherCarID, err = r.ReadByte(); err != nil {
			return nil, err
		}
	}
	if err := readClientEventFields(r, event); err != nil {
		return nil, err
	}
	return event, nil
}

// ReadClientEvents reads the uint16 event count and all events in a TCP
// client-event packet. The caller checks for trailing bytes with Finish.
func ReadClientEvents(r *Reader) ([]ClientEvent, error) {
	count, err := r.ReadUint16()
	if err != nil {
		return nil, err
	}
	if int(count) > r.Remaining() {
		return nil, fmt.Errorf("protocol: invalid client event count %d", count)
	}
	events := make([]ClientEvent, int(count))
	for i := range events {
		event, err := ReadClientEvent(r)
		if err != nil {
			return nil, err
		}
		events[i] = *event
	}
	return events, nil
}

// MarshalClientEvents encodes a TCP client-event batch. The sender car ID is
// intentionally omitted; the server adds it from the authenticated connection.
func MarshalClientEvents(events []ClientEvent) ([]byte, error) {
	if len(events) > 65535 {
		return nil, fmt.Errorf("protocol: too many client events")
	}
	packet, err := marshalMessage(MsgClientEvent, func(w *Writer) error {
		w.WriteUint16(uint16(len(events)))
		for i := range events {
			event := &events[i]
			if !validClientEventType(event.Type) && event.Type != ClientEventBroadcast {
				return fmt.Errorf("protocol: unknown client event type 0x%02X", event.Type)
			}
			_ = w.WriteByte(event.Type)
			if event.Type == ClientEventCollisionCar {
				_ = w.WriteByte(event.OtherCarID)
			}
			if validClientEventType(event.Type) {
				writeClientEventFields(w, event)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(packet) > MaxPacketSize {
		return nil, ErrPacketTooLarge
	}
	return packet, nil
}

// ReadUDPCollisionEvent reads the plugin's uncounted collision notification.
func ReadUDPCollisionEvent(r *Reader) (*ClientEvent, error) {
	eventType, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	if !validClientEventType(eventType) {
		return nil, fmt.Errorf("protocol: unknown client event type 0x%02X", eventType)
	}
	event := &ClientEvent{Type: eventType}
	if event.CarID, err = r.ReadByte(); err != nil {
		return nil, err
	}
	if eventType == ClientEventCollisionCar {
		if event.OtherCarID, err = r.ReadByte(); err != nil {
			return nil, err
		}
	}
	if err := readClientEventFields(r, event); err != nil {
		return nil, err
	}
	return event, nil
}

// MarshalUDPCollisionEvent encodes one plugin collision notification.
func MarshalUDPCollisionEvent(event *ClientEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("protocol: nil client event")
	}
	if !validClientEventType(event.Type) {
		return nil, fmt.Errorf("protocol: unknown client event type 0x%02X", event.Type)
	}
	return marshalMessage(MsgClientEvent, func(w *Writer) error {
		_ = w.WriteByte(event.Type)
		_ = w.WriteByte(event.CarID)
		if event.Type == ClientEventCollisionCar {
			_ = w.WriteByte(event.OtherCarID)
		}
		writeClientEventFields(w, event)
		return nil
	})
}

// MarshalEndSession encodes the UDP plugin result-file notification.
func MarshalEndSession(filename string) ([]byte, error) {
	return marshalMessage(MsgEndSession, func(w *Writer) error {
		return w.WriteStringW(filename)
	})
}

func ReadEndSession(r *Reader) (string, error) {
	return r.ReadStringW()
}

// MarshalProtocolError encodes a UDP plugin error response.
func MarshalProtocolError(message string) ([]byte, error) {
	return marshalMessage(MsgProtocolError, func(w *Writer) error {
		return w.WriteStringW(message)
	})
}

func ReadProtocolError(r *Reader) (string, error) {
	return r.ReadStringW()
}
