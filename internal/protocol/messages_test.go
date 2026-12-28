package protocol

import (
	"reflect"
	"testing"
)

func TestConnectionRequestRoundTrip(t *testing.T) {
	normal := &ConnectionRequest{ClientVersion: ProtocolVersion, GUID: "guid-1"}
	data, err := MarshalConnectionRequest(normal)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadConnectionRequest(packet.Reader, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClientVersion != ProtocolVersion || got.GUID != "guid-1" || got.Pickup {
		t.Fatalf("normal request = %#v", got)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}

	pickup := &ConnectionRequest{
		ClientVersion: ProtocolVersion,
		GUID:          "guid-2",
		Name:          "Driver",
		Team:          "Team",
		Nation:        "FIN",
		RequestedCar:  "bmw_m3_e30",
		Password:      "secret",
		Pickup:        true,
	}
	data, err = MarshalConnectionRequest(pickup)
	if err != nil {
		t.Fatal(err)
	}
	packet, err = NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err = ReadConnectionRequest(packet.Reader, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, pickup) {
		t.Fatalf("pickup request = %#v, want %#v", got, pickup)
	}
	if err := packet.Finish(); err != nil {
		t.Fatal(err)
	}
}

func TestCarUpdateRoundTrip(t *testing.T) {
	want := &CarUpdate{
		PakSequenceID:    7,
		RemoteTimestamp:  123456,
		Pos:              Vec3f{X: 1, Y: 2, Z: 3},
		Rotation:         Vec3f{X: 4, Y: 5, Z: 6},
		Velocity:         Vec3f{X: 7, Y: 8, Z: 9},
		TyreAngularSpeed: [4]byte{10, 11, 12, 13},
		SteerAngle:       14,
		WheelAngle:       15,
		EngineRPM:        8000,
		Gear:             3,
		StatusBytes:      0x10203040,
		PerformanceDelta: -20,
		Gas:              90,
		NormalizedPos:    0.5,
	}
	data, err := MarshalCarUpdate(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 62 {
		t.Fatalf("packet length = %d, want 62", len(data))
	}
	packet, err := NewPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadCarUpdate(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("update = %#v, want %#v", got, want)
	}
}

func TestChatAndDirectionSpecificSectorSplit(t *testing.T) {
	chat := &ChatMessage{SessionID: 2, Text: "hello"}
	data, err := MarshalChatMessage(chat)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := NewPacket(data)
	gotChat, err := ReadChatMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotChat, chat) {
		t.Fatalf("chat = %#v", gotChat)
	}

	client := &SectorSplitClient{SplitIndex: 1, SplitTime: 1000, Cuts: 2}
	clientData, err := MarshalSectorSplitClient(client)
	if err != nil {
		t.Fatal(err)
	}
	clientPacket, _ := NewPacket(clientData)
	gotClient, err := ReadSectorSplitClient(clientPacket.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotClient, client) {
		t.Fatalf("client split = %#v", gotClient)
	}

	server := &SectorSplitServer{SessionID: 4, SplitIndex: 1, SplitTime: 1000, Cuts: 2}
	serverData, err := MarshalSectorSplitServer(server)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(clientData, serverData) {
		t.Fatal("direction-specific sector layouts unexpectedly match")
	}
	serverPacket, _ := NewPacket(serverData)
	gotServer, err := ReadSectorSplitServer(serverPacket.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotServer, server) {
		t.Fatalf("server split = %#v", gotServer)
	}
}

func TestLapCompletedCountAndLocalCountPaths(t *testing.T) {
	msg := &LapCompletedServer{
		SessionID: 3,
		LapTime:   4567,
		Cuts:      1,
		Count:     0,
		Entries: []LapResultEntry{{
			SessionID: 3,
			EntryU32:  1000,
			EntryU16:  2000,
			EntryFlag: 1,
		}},
		TrailingFloat: 9.5,
	}
	data, err := MarshalLapCompletedServer(msg)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := NewPacket(data)
	if _, err := ReadLapCompletedServer(packet.Reader); err == nil {
		t.Fatal("wire-count parser unexpectedly accepted the local-count layout")
	}
	packet, _ = NewPacket(data)
	got, err := ReadLapCompletedServerWithLocalCarCount(packet.Reader, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 1 || got.Count != 0 || got.TrailingFloat != 9.5 {
		t.Fatalf("local-count result = %#v", got)
	}
}

func TestRaceOverRequiresExternalEntryCount(t *testing.T) {
	msg := &RaceOverServer{
		Entries: []RaceOverEntry{
			{SessionID: 1, EntryU32: 10, EntryU16: 20},
			{SessionID: 2, EntryU32: 30, EntryU16: 40},
		},
		TrailingFlag: 1,
	}
	data, err := MarshalRaceOverServer(msg)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := NewPacket(data)
	got, err := ReadRaceOverServer(packet.Reader, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, msg) {
		t.Fatalf("race over = %#v", got)
	}
	packet, _ = NewPacket(data)
	if _, err := ReadRaceOverServer(packet.Reader, 1); err == nil {
		t.Fatal("wrong entry count unexpectedly accepted")
	}
}

func TestSetupDRSWelcomeAndSessionMessages(t *testing.T) {
	setup := &SetupMessage{IsFixed: 1, Entries: []SetupEntry{{Name: "fuel", Value: 12.5}}}
	data, err := MarshalSetupMessage(setup)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := NewPacket(data)
	gotSetup, err := ReadSetupMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotSetup, setup) {
		t.Fatalf("setup = %#v", gotSetup)
	}

	drs := &DRSMessage{Zones: []DRSZone{{First: 10, Second: 20}, {First: 30, Second: 40}}}
	data, err = MarshalDRSMessage(drs)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotDRS, err := ReadDRSMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDRS, drs) {
		t.Fatalf("DRS = %#v", gotDRS)
	}

	welcome := &WelcomeMessage{Type: 2, Text: "welcome"}
	data, err = MarshalWelcomeMessage(welcome)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotWelcome, err := ReadWelcomeMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotWelcome, welcome) {
		t.Fatalf("welcome = %#v", gotWelcome)
	}

	session := &SessionInfo{Name: "Race", Index: 2, Type: 3, Time: 600, Laps: 5, DynamicGrip: 1.5, Grid: []byte{1, 0, 1}, TimeDelta: -1234}
	data, err = MarshalSessionInfo(session)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotSession, err := ReadSessionInfo(packet.Reader, false, len(session.Grid))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotSession, session) {
		t.Fatalf("session = %#v, want %#v", gotSession, session)
	}

	handshake := &SessionInfo{Name: "Race", Index: 2, Type: 3, Time: 600, Laps: 5, DynamicGrip: 1.5, Handshake: true, HandshakeValue: 7, TimeDelta: 99}
	data, err = MarshalSessionInfo(handshake)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotHandshake, err := ReadSessionInfo(packet.Reader, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotHandshake, handshake) {
		t.Fatalf("handshake session = %#v, want %#v", gotHandshake, handshake)
	}
}

func TestPingAndSmallMessages(t *testing.T) {
	ping := &PingMessage{Time: 1234, CurrentPing: 56}
	data, err := MarshalPingMessage(ping)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := NewPacket(data)
	gotPing, err := ReadPingMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotPing, ping) {
		t.Fatalf("ping = %#v", gotPing)
	}

	syncMsg := &TimeSyncMessage{ServerTime: 1234, ClientTime: 999}
	data, err = MarshalTimeSyncMessage(syncMsg)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotSync, err := ReadTimeSyncMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotSync, syncMsg) {
		t.Fatalf("time sync = %#v", gotSync)
	}

	packet, _ = NewPacket([]byte{MsgPing, 1, 2, 3, 4, 5, 6, 7, 8})
	req, err := ReadPingRequest(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if req.Token != 0x0807060504030201 {
		t.Fatalf("ping token = %x", req.Token)
	}

	p2p := &P2PMessage{Count: 0xFFFF, Control: 1}
	data, err = MarshalP2PMessage(p2p)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotP2P, err := ReadP2PMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotP2P, p2p) {
		t.Fatalf("P2P = %#v", gotP2P)
	}

	pit := &MandatoryPitMessage{State: 1}
	data, err = MarshalMandatoryPitMessage(pit)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotPit, err := ReadMandatoryPitMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotPit, pit) {
		t.Fatalf("pit = %#v", gotPit)
	}

	tyre := &TyreCompoundMessage{Compound: "SOFT"}
	data, err = MarshalTyreCompoundMessage(tyre)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotTyre, err := ReadTyreCompoundMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotTyre, tyre) {
		t.Fatalf("tyre = %#v", gotTyre)
	}
}

func TestInitialStateMessageCodecs(t *testing.T) {
	drivers := &DriverListMessage{Entries: []DriverListEntry{{SessionID: 0, Name: "Player"}, {SessionID: 1}}}
	data, err := MarshalDriverListMessage(drivers)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ := NewPacket(data)
	gotDrivers, err := ReadDriverListMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDrivers, drivers) {
		t.Fatalf("drivers = %#v, want %#v", gotDrivers, drivers)
	}

	weather := &WeatherMessage{Ambient: 15, Road: 13, Graphics: "7_heavy_clouds", WindSpeed: 4, WindDirection: -2}
	data, err = MarshalWeatherMessage(weather)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotWeather, err := ReadWeatherMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotWeather, weather) {
		t.Fatalf("weather = %#v, want %#v", gotWeather, weather)
	}

	settings := &CarSettingsMessage{Entries: []CarSettingsEntry{{SessionID: 3, Ballast: 12.5, Restrictor: 2.5}}}
	data, err = MarshalCarSettingsMessage(settings)
	if err != nil {
		t.Fatal(err)
	}
	packet, _ = NewPacket(data)
	gotSettings, err := ReadCarSettingsMessage(packet.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotSettings, settings) {
		t.Fatalf("settings = %#v, want %#v", gotSettings, settings)
	}

	data, err = MarshalMandatoryPitServerMessage(7, &MandatoryPitMessage{State: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(data, []byte{MsgMandatoryPit, 7, 1}) {
		t.Fatalf("server pit message = %x", data)
	}
}
