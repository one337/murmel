package chat

import (
	"context"
	"fmt"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// hasAvatar reports whether an avatar is anywhere under w.
func hasAvatar(w gtk.Widgetter) bool {
	return findWidget(w, func(w gtk.Widgetter) bool { _, ok := w.(*adw.Avatar); return ok }) != nil
}

// The chat-sender setting shows the senders with or without avatars, in
// both looks and in a private conversation's header; the names stay, and a
// view at the bottom stays there. In the classic look every message from a
// person has its avatar, one's own too; event lines and the server's
// messages never.
func TestGTKChatSenderSettingShowsOrHidesAvatars(t *testing.T) {
	needGTK(t)
	v, b, _, _ := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	st := settings.NewMemory()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	onMain(func() { v.UseSettings(ctx, st) })
	c := v.channel
	for i := range 20 {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: fmt.Sprintf("message %d", i)})
	}
	waitUntil(t, "anna's messages", func() bool { return len(c.hist.items) >= 20 })
	onMain(func() {
		c.composer.buffer.SetText("mine")
		c.composer.Submit()
	})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyChannelFull})
	b.Emit(bus.TextMessage{Sender: 0, ChannelIDs: []uint32{4}, Message: "notice"})
	waitUntil(t, "all rows", func() bool { return len(c.hist.items) >= 23 })
	var dm *conversation
	onMain(func() {
		key := keyForUser(bus.UserInfo{Session: 7, Name: "anna"})
		v.openDM(key, "anna")
		dm = v.dms[key]
		v.nav.PopToTag(channelTag)
	})
	for _, tc := range []struct {
		look, sender string
		// first, mine: avatars beside anna's first message and one's own.
		first, mine bool
	}{
		{"bubbles", "avatar", true, false},
		{"bubbles", "name", false, false},
		{"classic", "name", false, false},
		{"classic", "avatar", true, true},
		{"bubbles", "avatar", true, false},
	} {
		what := tc.look + "/" + tc.sender
		onMain(func() {
			st.SetChatMessages(tc.look)
			st.SetChatSender(tc.sender)
		})
		waitUntil(t, what, func() bool {
			return (withClass(c.hist.items[0].row, "bubble") != nil) == (tc.look == "bubbles") &&
				shownAvatar(c.hist.items[0].row) == tc.first
		})
		onMain(func() {
			for i, r := range c.hist.items {
				want := false
				switch {
				case i == 0:
					want = tc.first
				case r.st.own:
					want = tc.mine
				case r.st.kind == rowMessage && tc.look == "classic":
					want = tc.first
				}
				if got := shownAvatar(r.row); got != want {
					t.Errorf("%s: row %d (%q) shows an avatar %v, want %v", what, i, r.st.content, got, want)
				}
				if tc.sender == "name" && hasAvatar(r.row) {
					t.Errorf("%s: row %d (%q) still has a hidden avatar", what, i, r.st.content)
				}
			}
			if !shownLabel(c.hist.items[0].row, "anna") {
				t.Errorf("%s: the sender's name is not shown", what)
			}
			if dm.person.Visible() != (tc.sender == "avatar") {
				t.Errorf("%s: avatar in the private header shown %v", what, dm.person.Visible())
			}
		})
		waitShown(t, c, what)
	}
}
