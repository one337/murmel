package connection

import (
	"net"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/ui/admin"
)

// Lifting a ban leaves the others on the server as they are: with what the
// list does not show, and with a ban set elsewhere while the dialog is open.
func TestGTKLiftingABanKeepsTheOthers(t *testing.T) {
	needGTK(t)
	s, m := newSession(t), startMurmur(t)
	c := s.connect(t, m)
	s.waitConnected(t)
	entry := func(address string, mask uint32, name string) *MumbleProto.BanList_BanEntry {
		return &MumbleProto.BanList_BanEntry{
			Address: net.ParseIP(address), Mask: proto.Uint32(mask), Name: &name, Hash: proto.String("c0ffee"),
			Reason: proto.String("spam"), Start: proto.String("2026-12-20T10:00:00Z"), Duration: proto.Uint32(86400),
		}
	}
	lifted, six, unknown, added := entry("203.0.113.5", 128, "Lifted"), entry("2001:db8:1::", 48, "Six"), entry("203.0.113.6", 128, "Unknown"), entry("203.0.113.7", 128, "Added")
	unknown.ProtoReflect().SetUnknown([]byte{0x78, 0x07}) // field 15
	setBans := func(list ...*MumbleProto.BanList_BanEntry) { c.mu.Lock(); c.bans = list; c.mu.Unlock() }
	setBans(lifted, six, unknown)
	onMain(func() { admin.ShowBanList(s.app.Window(), s.b) })
	waitUntil(t, "the list", func() (ok bool) {
		onMain(func() { ok = buttonWithTooltip(s.app.Window(), "Remove ban") != nil })
		return ok
	})
	setBans(lifted, six, unknown, added)
	onMain(func() {
		buttonWithTooltip(s.app.Window(), "Remove ban").Emit("clicked")
		findButton(s.app.Window(), "Save").Emit("clicked")
	})
	bans := func() []*MumbleProto.BanList_BanEntry { c.mu.Lock(); defer c.mu.Unlock(); return slices.Clone(c.bans) }
	waitUntil(t, "the ban to be lifted", func() bool { return len(bans()) != 4 })
	want := []*MumbleProto.BanList_BanEntry{six, unknown, added}
	if got := bans(); !slices.EqualFunc(got, want, func(a, b *MumbleProto.BanList_BanEntry) bool { return proto.Equal(a, b) }) {
		t.Errorf("the server has %v, want %v", got, want)
	}
}
