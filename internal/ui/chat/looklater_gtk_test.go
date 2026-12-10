package chat

import (
	"context"
	"fmt"
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// lookLaterChat is a chat window following st, with messages from anna in
// the channel chat and in a private conversation (not shown); the
// scrollback of the private conversation is long enough to scroll.
func lookLaterChat(t *testing.T) (*View, *settings.Memory, *conversation) {
	t.Helper()
	v, b := chatWindow(t)
	st := settings.NewMemory()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	onMain(func() { v.UseSettings(ctx, st) })
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "in the channel"})
	for i := range 30 {
		b.Emit(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: fmt.Sprintf("private %d", i)})
	}
	var dm *conversation
	waitUntil(t, "the messages", func() bool {
		for _, c := range v.dms {
			dm = c
		}
		return len(v.channel.hist.items) == 1 && dm != nil && len(dm.hist.items) == 30
	})
	return v, st, dm
}

// inLook reports whether every row of c is built in look l.
func inLook(c *conversation, l look) bool {
	for _, r := range c.hist.items {
		if (withClass(r.row, "bubble") != nil) != (l == lookBubbles) {
			return false
		}
	}
	return true
}

// withAvatars reports whether every message row of c shows its sender's
// avatar (or none does, for false).
func withAvatars(c *conversation, on bool) bool {
	for _, r := range c.hist.items {
		if (r.avatar != nil) != on {
			return false
		}
	}
	return true
}

// A change of "chat messages" builds the conversation on screen anew at
// once, a hidden one only when it is shown (and then at its newest
// message); the same for the change back while the private conversation is
// on screen.
func TestGTKChatLookChangesOnScreenFirst(t *testing.T) {
	needGTK(t)
	v, st, dm := lookLaterChat(t)
	onMain(func() { st.SetChatMessages("classic") })
	onMain(func() {
		if !inLook(v.channel, lookClassic) {
			t.Error("the channel chat on screen is not classic at once")
		}
		if !inLook(dm, lookBubbles) {
			t.Error("the hidden private conversation was built anew already")
		}
		v.OpenConversation(7)
	})
	waitUntil(t, "the private conversation in the classic look", func() bool {
		return v.visible() == dm && inLook(dm, lookClassic)
	})
	waitShown(t, dm, "the private conversation after the change")

	onMain(func() { st.SetChatMessages("bubbles") })
	onMain(func() {
		if !inLook(dm, lookBubbles) || !inLook(v.channel, lookClassic) {
			t.Errorf("back to bubbles with the private conversation on screen: private bubbles %v, channel classic %v",
				inLook(dm, lookBubbles), inLook(v.channel, lookClassic))
		}
		v.nav.Pop()
	})
	waitUntil(t, "the channel chat in bubbles", func() bool {
		return v.visible() == v.channel && inLook(v.channel, lookBubbles)
	})
}

// A change of "sender" likewise reaches a hidden conversation when it is
// shown.
func TestGTKChatSenderChangesOnScreenFirst(t *testing.T) {
	needGTK(t)
	v, st, dm := lookLaterChat(t)
	onMain(func() { st.SetChatSender("name") })
	onMain(func() {
		if !withAvatars(v.channel, false) {
			t.Error("the channel chat on screen still shows avatars")
		}
		if !withAvatars(dm, true) {
			t.Error("the hidden private conversation was built anew already")
		}
		v.OpenConversation(7)
	})
	waitUntil(t, "the private conversation without avatars", func() bool {
		return v.visible() == dm && withAvatars(dm, false) && !dm.person.Visible()
	})
}
