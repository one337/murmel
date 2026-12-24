package gumble

import (
	"net"
	"testing"
	"time"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"google.golang.org/protobuf/proto"
)

type banRecorder struct {
	eventRecorder
	list BanList
}

func (r *banRecorder) OnBanList(e *BanListEvent) { r.list = e.BanList }

// receivedBan returns entry as a listener gets it.
func receivedBan(t *testing.T, entry *MumbleProto.BanList_BanEntry) *Ban {
	t.Helper()
	c, rec := newHandlerTestClient(t), &banRecorder{}
	c.Config.Listeners.Attach(rec)
	runHandler(t, "ban list", c.handleBanList, marshal(t, &MumbleProto.BanList{Bans: []*MumbleProto.BanList_BanEntry{entry}}))
	if len(rec.list) != 1 {
		t.Fatalf("%d bans", len(rec.list))
	}
	return rec.list[0]
}

func banEntry(address string, mask uint32) *MumbleProto.BanList_BanEntry {
	return &MumbleProto.BanList_BanEntry{
		Address: net.ParseIP(address), Mask: proto.Uint32(mask), Name: proto.String("Anna"), Hash: proto.String("c0ffee"),
		Reason: proto.String("spam"), Start: proto.String("2026-12-20T10:00:00Z"), Duration: proto.Uint32(86400),
	}
}

// A ban nobody changed goes back as it came, also what Ban cannot hold.
func TestBanGoesBackAsItCame(t *testing.T) {
	plain := banEntry("203.0.113.5", 128)
	six := banEntry("2001:db8:1::", 48)
	four := banEntry("203.0.113.5", 24)
	four.Address = four.Address[12:]
	bare := &MumbleProto.BanList_BanEntry{Address: net.ParseIP("203.0.113.5"), Mask: proto.Uint32(128)}
	empty := banEntry("203.0.113.5", 128)
	empty.Name, empty.Hash = proto.String(""), proto.String("")
	otherStart := banEntry("203.0.113.5", 128)
	otherStart.Start = proto.String("2026-12-20T10:00:00")
	wideMask := banEntry("203.0.113.5", 200)
	unknown := banEntry("203.0.113.5", 128)
	unknown.ProtoReflect().SetUnknown([]byte{0x78, 0x07}) // field 15
	for name, entry := range map[string]*MumbleProto.BanList_BanEntry{
		"IPv4": plain, "IPv6": six, "four bytes": four, "only what is required": bare, "empty texts": empty,
		"a start in another form": otherStart, "a mask too wide": wideMask, "an unknown field": unknown,
	} {
		if got := receivedBan(t, entry).entry(); !proto.Equal(got, entry) {
			t.Errorf("%s: sent %v, was %v", name, got, entry)
		}
	}
}

// What was changed goes out, with everything else the ban holds.
func TestChangedBanKeepsTheRest(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Ban)
		want   func(*MumbleProto.BanList_BanEntry)
	}{
		"address":  {func(b *Ban) { b.SetAddress(net.ParseIP("203.0.113.6")) }, func(e *MumbleProto.BanList_BanEntry) { e.Address = net.ParseIP("203.0.113.6") }},
		"mask":     {func(b *Ban) { b.SetMask(net.CIDRMask(120, 128)) }, func(e *MumbleProto.BanList_BanEntry) { e.Mask = proto.Uint32(120) }},
		"name":     {func(b *Ban) { b.Name = "" }, func(e *MumbleProto.BanList_BanEntry) { e.Name = nil }},
		"hash":     {func(b *Ban) { b.Hash = "" }, func(e *MumbleProto.BanList_BanEntry) { e.Hash = nil }},
		"reason":   {func(b *Ban) { b.SetReason("noise") }, func(e *MumbleProto.BanList_BanEntry) { e.Reason = proto.String("noise") }},
		"start":    {func(b *Ban) { b.Start = time.Time{} }, func(e *MumbleProto.BanList_BanEntry) { e.Start = nil }},
		"duration": {func(b *Ban) { b.SetDuration(time.Hour) }, func(e *MumbleProto.BanList_BanEntry) { e.Duration = proto.Uint32(3600) }},
	} {
		ban, want := receivedBan(t, banEntry("203.0.113.5", 128)), banEntry("203.0.113.5", 128)
		tc.change(ban)
		tc.want(want)
		if got := ban.entry(); !proto.Equal(got, want) {
			t.Errorf("%s: sent %v, want %v", name, got, want)
		}
	}
}
