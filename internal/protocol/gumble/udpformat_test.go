package gumble

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"math"
	"net"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleUDP"
)

// Server versions as the server's Version message reports them.
var (
	server14 = ServerVersion{Version: 1<<16 | 4<<8 | 255}                              // 1.4.287: only the legacy field
	server15 = ServerVersion{Version: 1<<16 | 5<<8 | 255, V2: 1<<48 | 5<<32 | 939<<16} // 1.5.939
	server16 = ServerVersion{Version: legacy16, V2: full16}                            // 1.6.870
)

func withServerVersion(c *Client, v ServerVersion) *Client {
	c.serverVersion.Store(v)
	return c
}

// The client announces 1.5.0 in both formats; the legacy value is the
// same version.
func TestClientVersionConstants(t *testing.T) {
	if major, minor, patch := versionComponents(ClientVersionV2); major != 1 || minor != 5 || patch != 0 {
		t.Fatalf("ClientVersionV2 = %d.%d.%d", major, minor, patch)
	}
	if ClientVersion != legacyVersion(ClientVersionV2) {
		t.Fatalf("ClientVersion %#x, want %#x", ClientVersion, legacyVersion(ClientVersionV2))
	}
}

// The legacy format caps minor and patch at 255 and keeps the major
// version.
func TestLegacyVersion(t *testing.T) {
	for _, c := range []struct {
		v    uint64
		want uint32
	}{
		{full16, legacy16},
		{versionFromComponents(1, 300, 2), 1<<16 | 255<<8 | 2},
		{versionFromComponents(2, 0, 0), 2 << 16},
		{0, 0},
	} {
		if got := legacyVersion(c.v); got != c.want {
			t.Errorf("legacyVersion(%#x) = %#x, want %#x", c.v, got, c.want)
		}
	}
}

// Voice takes the MumbleUDP format from servers 1.5 on, and the legacy
// format before the server's version is known and with older servers.
func TestVoicePacketFollowsServerVersion(t *testing.T) {
	frame := []byte{0xAA, 0xBB, 0xCC}
	legacy, err := buildVoicePacket(4, 3, 7, false, frame, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name     string
		version  *ServerVersion
		protobuf bool
	}{
		{"unknown", nil, false},
		{"1.4.287", &server14, false},
		{"1.5.939", &server15, true},
		{"1.6.870", &server16, true},
		{"1.5.0 only in the legacy field", &ServerVersion{Version: 1<<16 | 5<<8}, true},
		{"1.4.999 only in the new field", &ServerVersion{V2: versionFromComponents(1, 4, 999)}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			client := &Client{}
			if c.version != nil {
				withServerVersion(client, *c.version)
			}
			got, err := client.voicePacket(4, 3, 7, false, frame, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !c.protobuf {
				if !bytes.Equal(got, legacy) {
					t.Fatalf("% x, want the legacy packet % x", got, legacy)
				}
				return
			}
			if got[0] != udpProtobufAudio {
				t.Fatalf("header byte %#x, want 0", got[0])
			}
			var msg MumbleUDP.Audio
			if err := proto.Unmarshal(got[1:], &msg); err != nil {
				t.Fatal(err)
			}
			if msg.GetTarget() != 3 || msg.GetFrameNumber() != 7 || !bytes.Equal(msg.GetOpusData(), frame) || msg.GetIsTerminator() {
				t.Fatalf("decoded %v", &msg)
			}
		})
	}
}

// The exact bytes of a MumbleUDP voice packet, and of one with a position.
func TestVoicePacketProtobufGolden(t *testing.T) {
	got, err := buildVoicePacketProtobuf(0, 7, true, []byte{0xAA, 0xBB, 0xCC}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// header 0, frame_number 7, opus_data, is_terminator, then target 0
	// (the official client appends the target last as well)
	if want := "00" + "2007" + "2a03aabbcc" + "800101" + "0800"; hex.EncodeToString(got) != want {
		t.Fatalf("%x, want %s", got, want)
	}

	x, y, z := float32(1), float32(2), float32(3)
	got, err = buildVoicePacketProtobuf(31, 0, false, []byte{0xAA}, &x, &y, &z)
	if err != nil {
		t.Fatal(err)
	}
	// header 0, opus_data, positional_data, target 31 (loopback)
	if want := "00" + "2a01aa" + "320c" + "0000803f" + "00000040" + "00004040" + "081f"; hex.EncodeToString(got) != want {
		t.Fatalf("%x, want %s", got, want)
	}
}

// The largest voice packet the encoder may produce fits Mumble's
// 1024-byte UDP buffer with the 4-byte crypt header, also after a month of
// speaking (frame numbers up to 2^28).
func TestVoicePacketProtobufFitsDatagram(t *testing.T) {
	packet, err := buildVoicePacketProtobuf(30, 1<<28, true, make([]byte, AudioMaxPacketBytes), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(packet) + 4; n > 1024 {
		t.Fatalf("datagram of %d bytes", n)
	}
}

// protobufVoice frames a voice packet as a server since Mumble 1.5 sends it.
func protobufVoice(t testing.TB, msg *MumbleUDP.Audio) []byte {
	t.Helper()
	b, err := proto.MarshalOptions{}.MarshalAppend([]byte{udpProtobufAudio}, msg)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Voice from a server since 1.5 is read from the MumbleUDP message: the
// context, the volume adjustment (none: 1) and the position travel with
// the Opus frame; packets the official client rejects are rejected.
func TestHandleVoicePacketProtobuf(t *testing.T) {
	opus := []byte{0xf8, 0xff, 0xfe}
	ctx := func(c uint32) *MumbleUDP.Audio_Context { return &MumbleUDP.Audio_Context{Context: c} }
	pos := func(v ...float32) []byte {
		b := append([]byte(nil), opus...)
		for _, f := range v {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(f))
		}
		return b
	}
	for _, c := range []struct {
		name    string
		packet  []byte
		err     error
		context uint32
		volume  float32
		payload []byte
	}{
		{"plain", protobufVoice(t, &MumbleUDP.Audio{SenderSession: 42, OpusData: opus}), nil, 0, 1, opus},
		{"listener with volume", protobufVoice(t, &MumbleUDP.Audio{Header: ctx(3), SenderSession: 42, OpusData: opus, VolumeAdjustment: 0.5}), nil, 3, 0.5, opus},
		{"whisper with position", protobufVoice(t, &MumbleUDP.Audio{Header: ctx(2), SenderSession: 42, OpusData: opus, PositionalData: []float32{1.5, -2, 3}}), nil, 2, 1, pos(1.5, -2, 3)},
		{"negative volume", protobufVoice(t, &MumbleUDP.Audio{SenderSession: 42, OpusData: opus, VolumeAdjustment: -2}), nil, 0, 1, opus},
		{"volume not a number", protobufVoice(t, &MumbleUDP.Audio{SenderSession: 42, OpusData: opus, VolumeAdjustment: float32(math.NaN())}), nil, 0, 1, opus},
		{"infinite volume", protobufVoice(t, &MumbleUDP.Audio{SenderSession: 42, OpusData: opus, VolumeAdjustment: float32(math.Inf(1))}), nil, 0, 1, opus},
		{"empty", nil, errInvalidProtobuf, 0, 0, nil},
		{"only the header", []byte{udpProtobufAudio}, errInvalidProtobuf, 0, 0, nil},
		{"a ping", buildPingPacketProtobuf(5, false), errUnsupportedAudio, 0, 0, nil},
		{"a legacy packet", voicePacketWithSize(encodeVarint(3), opus), errUnsupportedAudio, 0, 0, nil},
		{"broken message", []byte{udpProtobufAudio, 0x2a, 0x05, 0x01}, errInvalidProtobuf, 0, 0, nil},
		{"no Opus data", protobufVoice(t, &MumbleUDP.Audio{SenderSession: 42}), errInvalidProtobuf, 0, 0, nil},
		{"two coordinates", protobufVoice(t, &MumbleUDP.Audio{SenderSession: 42, OpusData: opus, PositionalData: []float32{1, 2}}), errInvalidProtobuf, 0, 0, nil},
		{"unknown sender", protobufVoice(t, &MumbleUDP.Audio{SenderSession: 7, OpusData: opus}), errInvalidProtobuf, 0, 0, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			client := withServerVersion(newVoicePacketTestClient(), server16)
			err := client.handleVoicePacket(c.packet)
			if err != c.err {
				t.Fatalf("err %v, want %v", err, c.err)
			}
			if err != nil {
				if len(client.audioQueue) != 0 {
					t.Fatal("a rejected packet was queued")
				}
				return
			}
			job := <-client.audioQueue
			if job.user != client.Users[42] || job.target != c.context || job.volume != c.volume ||
				job.audioLength != len(opus) || !bytes.Equal(job.payload, c.payload) || job.codec == nil {
				t.Fatalf("job %+v", job)
			}
		})
	}
}

// Before the server's version is known and with servers before 1.5, a
// voice packet is read in the legacy format, with no volume adjustment.
func TestHandleVoicePacketLegacyStays(t *testing.T) {
	packet := voicePacketWithSize(encodeVarint(3), []byte{0xf8, 0xff, 0xfe})
	packet[0] |= 3 // context: listener
	for _, v := range []*ServerVersion{nil, &server14} {
		client := newVoicePacketTestClient()
		if v != nil {
			withServerVersion(client, *v)
		}
		if err := client.handleVoicePacket(packet); err != nil {
			t.Fatalf("%v: %v", v, err)
		}
		if job := <-client.audioQueue; job.target != 3 || job.volume != 1 || job.audioLength != 3 {
			t.Fatalf("%v: job %+v", v, job)
		}
		if err := client.handleVoicePacket(protobufVoice(t, &MumbleUDP.Audio{SenderSession: 42, OpusData: []byte{1}})); err == nil {
			t.Fatalf("%v: a MumbleUDP packet was read as a legacy one", v)
		}
	}
}

// Connectivity pings take the server's format.
func TestPingPacketFollowsServerVersion(t *testing.T) {
	if got := (&Client{}).pingPacket(5); !bytes.Equal(got, buildPingPacket(5)) {
		t.Fatalf("unknown version: % x", got)
	}
	if got := withServerVersion(&Client{}, server14).pingPacket(5); !bytes.Equal(got, buildPingPacket(5)) {
		t.Fatalf("1.4: % x", got)
	}
	got := withServerVersion(&Client{}, server16).pingPacket(12345)
	// header 1, timestamp 12345, no request for details
	if hex.EncodeToString(got) != "0108b960" {
		t.Fatalf("1.6: %x", got)
	}
}

// Decrypted datagrams are told apart as the official client does.
func TestDatagramKind(t *testing.T) {
	for _, c := range []struct {
		name        string
		packet      []byte
		protobuf    bool
		voice, ping bool
	}{
		{"legacy voice", []byte{0x80, 1, 2}, false, true, false},
		{"legacy voice to a target", []byte{0x83, 1, 2}, false, true, false},
		{"legacy ping", []byte{0x20, 5}, false, false, true},
		{"MumbleUDP ping in legacy mode", []byte{0x01, 0x08, 0x05}, false, false, true},
		{"MumbleUDP voice in legacy mode", []byte{0x00, 0x08, 0x05}, false, false, false},
		{"one byte 1 in legacy mode", []byte{0x01}, false, false, false},
		{"MumbleUDP voice", []byte{0x00, 0x2a, 0x01, 0xaa}, true, true, false},
		{"MumbleUDP ping", []byte{0x01, 0x08, 0x05}, true, false, true},
		{"legacy voice in MumbleUDP mode", []byte{0x80, 1, 2}, true, false, false},
		{"legacy ping in MumbleUDP mode", []byte{0x20, 5}, true, false, false},
		{"only a header", []byte{0x00}, true, false, false},
		{"empty", nil, true, false, false},
	} {
		if voice, ping := datagramKind(c.packet, c.protobuf); voice != c.voice || ping != c.ping {
			t.Errorf("%s: voice %v ping %v, want %v %v", c.name, voice, ping, c.voice, c.ping)
		}
	}
}

// The server list sends a legacy request for details, a MumbleUDP one, or
// both; replies are read in both formats.
func TestPingRequestsAndReplies(t *testing.T) {
	if got := hex.EncodeToString(buildPingRequestLegacy(0x0807060504030201)); got != "000000000102030405060708" {
		t.Fatalf("legacy request %s", got)
	}
	if got := hex.EncodeToString(buildPingPacketProtobuf(12345, true)); got != "0108b9601001" {
		t.Fatalf("MumbleUDP request %s", got)
	}

	legacy := make([]byte, 24)
	binary.BigEndian.PutUint32(legacy, legacy16)
	binary.LittleEndian.PutUint64(legacy[4:], 99)
	binary.BigEndian.PutUint32(legacy[12:], 3)
	binary.BigEndian.PutUint32(legacy[16:], 100)
	binary.BigEndian.PutUint32(legacy[20:], 558000)
	modern, _ := proto.MarshalOptions{}.MarshalAppend([]byte{udpProtobufPing}, &MumbleUDP.Ping{
		Timestamp: 99, ServerVersionV2: full16, UserCount: 3, MaxUserCount: 100, MaxBandwidthPerUser: 558000,
	})
	for _, c := range []struct {
		name   string
		packet []byte
		ok     bool
		patch  uint16
	}{
		{"legacy", legacy, true, 255},
		{"MumbleUDP", modern, true, 870},
		{"legacy, one byte short", legacy[:23], false, 0},
		{"legacy, one byte long", append(append([]byte(nil), legacy...), 0), false, 0},
		{"only the header", []byte{udpProtobufPing}, false, 0},
		{"broken message", []byte{udpProtobufPing, 0x08}, false, 0},
		{"a request", buildPingRequestLegacy(99), false, 0},
	} {
		stamp, resp, ok := parsePingReply(c.packet)
		if ok != c.ok {
			t.Errorf("%s: ok %v", c.name, ok)
			continue
		}
		if !ok {
			continue
		}
		_, _, patch := resp.Version.SemanticVersion()
		if stamp != 99 || patch != c.patch || resp.ConnectedUsers != 3 || resp.MaximumUsers != 100 || resp.MaximumBitrate != 558000 {
			t.Errorf("%s: stamp %d, %+v", c.name, stamp, resp)
		}
	}
}

// The client's Version message announces 1.5.0 in both fields.
func TestClientAnnouncesVersion(t *testing.T) {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", selfStateTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan *MumbleProto.Version, 1)
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			got <- nil
			return
		}
		defer nc.Close()
		typ, body, err := NewConn(nc).ReadPacket()
		var v MumbleProto.Version
		if err != nil || typ != 0 || proto.Unmarshal(body, &v) != nil {
			got <- nil
			return
		}
		got <- &v
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		_, _ = DialContext(ctx, new(net.Dialer), ln.Addr().String(), NewConfig(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the test server's throwaway certificate
	}()
	select {
	case v := <-got:
		if v == nil {
			t.Fatal("no Version message")
		}
		if v.GetVersionV1() != 1<<16|5<<8 || v.VersionV2 == nil || v.GetVersionV2() != 1<<48|5<<32 {
			t.Fatalf("announced v1 %#x v2 %#x", v.GetVersionV1(), v.GetVersionV2())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out")
	}
}
