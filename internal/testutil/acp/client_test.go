package acp

import (
	"net"
	"testing"
	"time"

	"acserver/internal/protocol"
)

func TestClientTCPRoundTrip(t *testing.T) {
	clientSide, serverSide := net.Pipe()
	defer serverSide.Close()
	client := NewClient(clientSide, nil, nil)
	defer client.Close()

	serverError := make(chan error, 1)
	go func() {
		payload, err := protocol.ReadTCPFrame(serverSide)
		if err != nil {
			serverError <- err
			return
		}
		if string(payload) != "request" {
			serverError <- &unexpectedPayloadError{payload: string(payload)}
			return
		}
		frame, err := protocol.MarshalTCPFrame([]byte("response"))
		if err != nil {
			serverError <- err
			return
		}
		_, err = serverSide.Write(frame)
		serverError <- err
	}()

	if err := client.SendTCP([]byte("request")); err != nil {
		t.Fatal(err)
	}
	response, err := client.ReadTCP(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if string(response) != "response" {
		t.Fatalf("response = %q", response)
	}
	if err := <-serverError; err != nil {
		t.Fatal(err)
	}
}

type unexpectedPayloadError struct {
	payload string
}

func (e *unexpectedPayloadError) Error() string {
	return "unexpected payload " + e.payload
}

func TestClientUDPAndTimeout(t *testing.T) {
	server, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	clientUDP, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(nil, clientUDP, server.LocalAddr().(*net.UDPAddr))
	defer client.Close()

	if _, err := client.ReadUDP(20 * time.Millisecond); !isTimeout(err) {
		t.Fatalf("read timeout error = %v", err)
	}
	if err := client.SendUDP([]byte{0x46, 1, 2}); err != nil {
		t.Fatal(err)
	}
	_ = server.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 32)
	n, _, err := server.ReadFromUDP(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if string(buffer[:n]) != "\x46\x01\x02" {
		t.Fatalf("UDP payload = %x", buffer[:n])
	}
}

func TestDefaultFixturesAreSynthetic(t *testing.T) {
	request := DefaultConnectionRequest(2)
	if request.GUID != "test-guid-02" || !request.Pickup {
		t.Fatalf("unexpected request = %#v", request)
	}
	update := DefaultCarUpdate(7)
	payload, err := protocol.MarshalCarUpdate(&update)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) != 62 || payload[0] != protocol.MsgCarUpdate {
		t.Fatalf("update payload length/id = %d/%x", len(payload), payload[0])
	}
}
