package MumbleUDP_test

import (
	"encoding/hex"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleUDP"
)

// The bytes below are laid out as Mumble's own encoder writes them
// (MumbleProtocol.cpp, UDPAudioEncoder and UDPPingEncoder of v1.6.870): the
// fixed part of an audio packet first, then the positional data, then the
// target or the volume adjustment and context, each part an encoded message
// of its own. The schema reads every field from them.

func decode(t *testing.T, wire string, msg proto.Message) {
	t.Helper()
	b, err := hex.DecodeString(wire)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Unmarshal(b, msg); err != nil {
		t.Fatalf("decode %s: %v", wire, err)
	}
	if len(msg.ProtoReflect().GetUnknown()) != 0 {
		t.Fatalf("decode %s: unknown fields %x", wire, msg.ProtoReflect().GetUnknown())
	}
}

func TestAudioFromClient(t *testing.T) {
	var a MumbleUDP.Audio
	decode(t, ""+
		"2007"+ // frame_number 7
		"2a03aabbcc"+ // opus_data aa bb cc
		"800101"+ // is_terminator
		"320c0000803f00000040"+"00004040"+ // positional_data 1, 2, 3
		"0805", // target 5
		&a)
	if a.GetTarget() != 5 || a.GetFrameNumber() != 7 || hex.EncodeToString(a.GetOpusData()) != "aabbcc" || !a.GetIsTerminator() {
		t.Fatalf("decoded %v", &a)
	}
	if p := a.GetPositionalData(); len(p) != 3 || p[0] != 1 || p[1] != 2 || p[2] != 3 {
		t.Fatalf("positional data %v", p)
	}
	if _, ok := a.GetHeader().(*MumbleUDP.Audio_Target); !ok {
		t.Fatalf("header %T, want a target", a.GetHeader())
	}
}

func TestAudioFromServer(t *testing.T) {
	var a MumbleUDP.Audio
	decode(t, ""+
		"182a"+ // sender_session 42
		"2007"+ // frame_number 7
		"2a01aa"+ // opus_data aa
		"3d0000003f"+ // volume_adjustment 0.5
		"1003", // context 3 (listen)
		&a)
	if a.GetSenderSession() != 42 || a.GetContext() != 3 || a.GetVolumeAdjustment() != 0.5 || a.GetFrameNumber() != 7 {
		t.Fatalf("decoded %v", &a)
	}
	if _, ok := a.GetHeader().(*MumbleUDP.Audio_Context); !ok {
		t.Fatalf("header %T, want a context", a.GetHeader())
	}
}

func TestPing(t *testing.T) {
	var request MumbleUDP.Ping
	decode(t, "08b9601001", &request) // timestamp 12345, request_extended_information
	if request.GetTimestamp() != 12345 || !request.GetRequestExtendedInformation() {
		t.Fatalf("decoded %v", &request)
	}

	var reply MumbleUDP.Ping
	decode(t, ""+
		"08b960"+ // timestamp 12345
		"188080989be08040"+ // server_version_v2 1.6.870
		"2003"+ // user_count 3
		"2864"+ // max_user_count 100
		"30f08922", // max_bandwidth_per_user 558320
		&reply)
	if reply.GetTimestamp() != 12345 || reply.GetServerVersionV2() != 1<<48|6<<32|870<<16 ||
		reply.GetUserCount() != 3 || reply.GetMaxUserCount() != 100 || reply.GetMaxBandwidthPerUser() != 558320 {
		t.Fatalf("decoded %v", &reply)
	}
}
