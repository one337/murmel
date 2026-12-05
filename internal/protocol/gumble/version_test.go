package gumble

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

const (
	legacy16 = 1<<16 | 6<<8 | 255 // 1.6.870 in the legacy format, patch capped
	full16   = 1<<48 | 6<<32 | 870<<16
)

// A version in the format of Mumble 1.5 wins over the legacy one, which
// caps the patch number at 255; without it the legacy one is read.
func TestParseVersion(t *testing.T) {
	for _, c := range []struct {
		name                string
		msg                 *MumbleProto.Version
		major, minor, patch uint16
	}{
		{"both", &MumbleProto.Version{VersionV1: proto.Uint32(legacy16), VersionV2: proto.Uint64(full16)}, 1, 6, 870},
		{"only the new format", &MumbleProto.Version{VersionV2: proto.Uint64(full16)}, 1, 6, 870},
		{"only the legacy format", &MumbleProto.Version{VersionV1: proto.Uint32(1<<16 | 4<<8 | 255)}, 1, 4, 255},
		{"none", &MumbleProto.Version{}, 0, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := parseVersion(c.msg)
			if major, minor, patch := v.SemanticVersion(); major != c.major || minor != c.minor || patch != c.patch {
				t.Errorf("%d.%d.%d, want %d.%d.%d", major, minor, patch, c.major, c.minor, c.patch)
			}
		})
	}
}

// The server's version keeps both fields, and its text shows the full
// patch number when the server names no release.
func TestServerVersionFromMessage(t *testing.T) {
	c := &Client{}
	if v := c.ServerVersion(); v.Full() != 0 {
		t.Fatalf("version before the server's message: %#x", v.Full())
	}
	msg := &MumbleProto.Version{
		VersionV1: proto.Uint32(legacy16),
		VersionV2: proto.Uint64(full16),
		Os:        proto.String("Linux"),
		OsVersion: proto.String("6.1"),
	}
	b, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.handleVersion(b); err != nil {
		t.Fatal(err)
	}
	v := c.ServerVersion()
	if v.Full() != full16 || v.Version != legacy16 {
		t.Fatalf("Full %#x, Version %#x", v.Full(), v.Version)
	}
	if s := v.String(); s != "1.6.870 (Linux 6.1)" {
		t.Errorf("String %q", s)
	}
	if s := (ServerVersion{Version: legacy16, Release: "1.6.870"}).String(); s != "1.6.870" {
		t.Errorf("String with release %q", s)
	}
	if s := (ServerVersion{Version: legacy16}).String(); s != "1.6.255" {
		t.Errorf("String of a legacy version %q", s)
	}
}
