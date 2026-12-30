package protocol

import (
	"bytes"
	"testing"
)

func TestMarshalConnectionRejection(t *testing.T) {
	for _, id := range []byte{MsgConnectionBlacklisted, MsgConnectionPasswordRejected, MsgConnectionServerFull} {
		packet, err := MarshalConnectionRejection(id)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(packet, []byte{id}) {
			t.Fatalf("rejection %x = %x", id, packet)
		}
	}
	if _, err := MarshalConnectionRejection(0xFF); err == nil {
		t.Fatal("expected an unsupported rejection error")
	}
}
