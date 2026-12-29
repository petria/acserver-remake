package protocol

import (
	"bytes"
	"reflect"
	"testing"
)

func TestLapCompletedClientWireLayout(t *testing.T) {
	want := &LapCompletedClient{
		Timestamp: 1000,
		LapTime:   60000,
		Sectors:   []uint32{10000, 20000, 30000},
		Cuts:      1,
		Final:     0xA5,
	}
	data, err := MarshalLapCompletedClient(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 24 || data[0] != MsgLapCompleted {
		t.Fatalf("lap packet length/id = %d/%x", len(data), data[0])
	}
	packet, err := NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadLapCompletedClient(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lap = %#v, want %#v", got, want)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
}

func TestLapCompletedClientRejectsInvalidSizes(t *testing.T) {
	if _, err := MarshalLapCompletedClient(&LapCompletedClient{Sectors: make([]uint32, 256)}); err == nil {
		t.Fatal("expected sector count error")
	}
	packet, _ := NewPacket([]byte{MsgLapCompleted, 0, 0, 0, 0, 0, 0, 0, 0, 255})
	if _, err := ReadLapCompletedClient(packet.Reader); err == nil {
		t.Fatal("expected truncated sector error")
	}
}

func TestDamageAndTyreWireLayouts(t *testing.T) {
	damage := &DamageMessage{Values: [5]float32{0.1, 0.2, 0.3, 0.4, 0.5}}
	clientPacket, err := MarshalDamageClientMessage(damage)
	if err != nil {
		t.Fatal(err)
	}
	if len(clientPacket) != 21 {
		t.Fatalf("client damage length = %d", len(clientPacket))
	}
	packet, err := NewPacket(clientPacket)
	if err != nil {
		t.Fatal(err)
	}
	gotDamage, err := ReadDamageMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if *gotDamage != *damage {
		t.Fatalf("damage = %#v, want %#v", gotDamage, damage)
	}
	serverPacket, err := MarshalDamageServerMessage(7, damage)
	if err != nil {
		t.Fatal(err)
	}
	if len(serverPacket) != 22 || serverPacket[0] != MsgDamage || serverPacket[1] != 7 {
		t.Fatalf("server damage = %x", serverPacket)
	}
	if !bytes.Equal(serverPacket[2:], clientPacket[1:]) {
		t.Fatal("damage values changed during server relay")
	}

	tyre := &TyreCompoundMessage{Compound: "SV"}
	tyrePacket, err := MarshalTyreCompoundServerMessage(0, tyre)
	if err != nil {
		t.Fatal(err)
	}
	wantTyre := []byte{MsgTyreCompound, 0, 2, 'S', 'V'}
	if !bytes.Equal(tyrePacket, wantTyre) {
		t.Fatalf("tyre packet = %x, want %x", tyrePacket, wantTyre)
	}
}

func TestVoteMessagesAndStatus(t *testing.T) {
	for _, test := range []struct {
		msg  VoteMessage
		want []byte
	}{
		{VoteMessage{Type: MsgVoteNextSession, Vote: true}, []byte{MsgVoteNextSession, 1}},
		{VoteMessage{Type: MsgVoteRestartSession, Vote: false}, []byte{MsgVoteRestartSession, 0}},
		{VoteMessage{Type: MsgVoteKick, TargetSessionID: 3, Vote: true}, []byte{MsgVoteKick, 3, 1}},
	} {
		data, err := MarshalVoteMessage(&test.msg)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, test.want) {
			t.Fatalf("vote = %x, want %x", data, test.want)
		}
		packet, _ := NewPacket(data)
		got, err := ReadVoteMessage(packet.Reader, test.msg.Type)
		if err != nil {
			t.Fatal(err)
		}
		if *got != test.msg {
			t.Fatalf("vote round trip = %#v, want %#v", got, test.msg)
		}
	}

	status := &VoteStatus{
		Type: MsgVoteNextSession, Quorum: 1, YesVotes: 2,
		RemainingMilliseconds: 18998, LastVoterSessionID: 1, LastVote: true,
	}
	data, err := MarshalVoteStatus(status)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{MsgVoteNextSession, 0, 1, 2, 0x36, 0x4a, 0, 0, 1, 1}
	if !bytes.Equal(data, want) {
		t.Fatalf("vote status = %x, want %x", data, want)
	}
	packet, _ := NewPacket(data)
	gotStatus, err := ReadVoteStatusMessage(packet.Reader, status.Type)
	if err != nil {
		t.Fatal(err)
	}
	if *gotStatus != *status {
		t.Fatalf("status round trip = %#v, want %#v", gotStatus, status)
	}
	timeout, err := MarshalVoteTimeout(^uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(timeout, []byte{MsgVoteTimeout, 0xff, 0xff, 0xff, 0xff}) {
		t.Fatalf("timeout = %x", timeout)
	}
}
