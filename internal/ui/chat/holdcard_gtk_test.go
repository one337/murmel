package chat

import (
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

const holdPerms = gumble.PermissionWrite | gumble.PermissionMuteDeafen | gumble.PermissionEnter

// The card is offered only where one is kept from speaking, not everyone
// may enter, and one may lift it.
func TestMayLiftHold(t *testing.T) {
	quiet := func(restricted bool, p *int) bus.ChannelInfo {
		return bus.ChannelInfo{ID: 4, Name: "Quiet", EnterRestricted: restricted, Permissions: p}
	}
	me := func(suppressed bool) bus.UserInfo {
		return bus.UserInfo{Session: 1, Name: "me", Channel: 4, Suppressed: suppressed}
	}
	for _, c := range []struct {
		name string
		me   bus.UserInfo
		ch   bus.ChannelInfo
		want bool
	}{
		{"admin kept silent", me(true), quiet(true, perms(holdPerms)), true},
		{"admin who may speak", me(false), quiet(true, perms(holdPerms)), false},
		{"channel everyone may enter", me(true), quiet(false, perms(holdPerms)), false},
		{"no right to change permissions", me(true), quiet(true, perms(gumble.PermissionMuteDeafen)), false},
		{"no right to let speak", me(true), quiet(true, perms(gumble.PermissionWrite)), false},
		{"permissions unknown", me(true), quiet(true, nil), false},
	} {
		st := bus.State{SelfSession: 1, Users: map[uint32]bus.UserInfo{1: c.me},
			Channels: map[uint32]bus.ChannelInfo{4: c.ch}}
		if got := mayLiftHold(st); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if mayLiftHold(bus.State{}) {
		t.Error("offered without a connection")
	}
}

// holdWindow is lockWindow with oneself, an admin, kept silent in Quiet,
// which not everyone may enter.
func holdWindow(t *testing.T, width int) (*View, *bus.Bus, *gtk.Window) {
	t.Helper()
	v, b, _, win := lockWindow(t, width, perms(holdPerms), nil)
	onMain(func() { win.SetSizeRequest(width, 500) })
	b.Emit(bus.ChannelUpdated{Changed: bus.ChannelChangeEnter,
		Channel: bus.ChannelInfo{ID: 4, Name: "Quiet", EnterRestricted: true, Permissions: perms(holdPerms)}})
	hold(b, true)
	waitUntil(t, "the card", func() bool { return v.channel.hold.root.IsDrawable() })
	settleFrames()
	return v, b, win
}

// hold sets whether the server keeps oneself from speaking.
func hold(b *bus.Bus, on bool) {
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 4, Suppressed: on}, Changed: bus.UserChangeAudio})
}

// The card's button asks to let oneself speak; once the server does, the
// card goes and its focus is in the message field.
func TestGTKHoldCardAllowsSpeaking(t *testing.T) {
	needGTK(t)
	v, b, win := holdWindow(t, 360)
	asked := make(chan bus.UserUnsuppressRequested, 4)
	t.Cleanup(bus.Subscribe(b, func(ev bus.UserUnsuppressRequested) { asked <- ev }))
	h := v.channel.hold
	onMain(func() {
		win.SetFocus(nil)
		for range 30 {
			moveFocus(win, true)
			if h.button.HasFocus() {
				break
			}
		}
		if !h.button.HasFocus() {
			t.Error("Tab does not reach the button")
		}
		h.button.Activate()
	})
	select {
	case ev := <-asked:
		if ev.Session != 1 {
			t.Errorf("asked for session %d, want one's own", ev.Session)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the button asked for nothing")
	}
	onMain(func() {
		if !h.root.Visible() {
			t.Error("the card went before the server's answer")
		}
	})
	hold(b, false)
	waitUntil(t, "the card to go", func() bool { return !h.root.Visible() })
	onMain(func() {
		if !v.channel.composer.view.HasFocus() {
			t.Errorf("focus on %T, want the message field", win.Focus())
		}
	})
}

// silentLines counts the lines that say one may not speak (main loop
// only).
func silentLines(v *View) (n int) {
	for _, r := range v.channel.hist.items {
		if r.st.content == "You're not allowed to speak in this channel" {
			n++
		}
	}
	return n
}

// The card stands in place of the line that says one may not speak: the
// line is not written while the card shows, and goes when the card comes
// after it. Where no card can help, the line stays, also the one of a
// channel left before.
func TestGTKHoldCardReplacesTheLine(t *testing.T) {
	needGTK(t)
	quiet := bus.ChannelInfo{ID: 4, Name: "Quiet", EnterRestricted: true, Permissions: perms(holdPerms)}
	unknown := quiet
	unknown.Permissions = nil
	lines := func(v *View) (n int) { onMain(func() { n = silentLines(v) }); return n }

	v, b, _ := holdWindow(t, 700)
	time.Sleep(100 * time.Millisecond)
	if n := lines(v); n != 0 {
		t.Errorf("%d lines beside the card", n)
	}
	b.Emit(bus.ChannelUpdated{Changed: bus.ChannelChangePermission, Channel: unknown})
	waitUntil(t, "the card to go", func() bool { return !v.channel.hold.root.Visible() })

	// The line first, then the permissions.
	hold(b, false)
	hold(b, true)
	waitUntil(t, "the line without a card", func() bool { return silentLines(v) == 1 })
	b.Emit(bus.VoiceFallback{}) // some other line after it
	rows := 0
	waitUntil(t, "the other line", func() bool { rows = len(v.channel.hist.items); return rows >= 3 })
	b.Emit(bus.ChannelUpdated{Changed: bus.ChannelChangePermission, Channel: quiet})
	waitUntil(t, "the card", func() bool { return v.channel.hold.root.Visible() })
	if n := lines(v); n != 0 {
		t.Errorf("%d lines beside the card that came later", n)
	}
	onMain(func() {
		items := v.channel.hist.items
		if len(items) != rows-1 || !strings.HasPrefix(items[len(items)-1].st.content, "Voice now goes over TCP") {
			t.Errorf("%d rows of %d left, the last %q", len(items), rows, items[len(items)-1].st.content)
		}
	})

	// A line from another channel stays when the card shows here.
	at := func(channel uint32, suppressed bool) {
		b.Emit(bus.UserUpdated{Changed: bus.UserChangeChannel | bus.UserChangeAudio,
			User: bus.UserInfo{Session: 1, Name: "me", Channel: channel, Suppressed: suppressed}})
	}
	at(5, true)
	waitUntil(t, "the line in the other channel", func() bool { return silentLines(v) == 1 })
	at(4, true)
	waitUntil(t, "the card again", func() bool { return v.channel.hold.root.Visible() })
	time.Sleep(100 * time.Millisecond)
	if n := lines(v); n != 1 {
		t.Errorf("%d lines, want the one of the other channel", n)
	}
}

// Leaving the channel takes the card away without moving the focus.
func TestGTKHoldCardGoesWithTheChannel(t *testing.T) {
	needGTK(t)
	v, b, win := holdWindow(t, 900)
	onMain(func() { win.SetFocus(nil) })
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 5}, Changed: bus.UserChangeChannel})
	waitUntil(t, "the card to go", func() bool { return !v.channel.hold.root.Visible() })
	onMain(func() {
		if v.channel.composer.view.HasFocus() {
			t.Error("the focus went to the message field")
		}
	})
}

// Narrow, the button stands below the text, wide beside it; the card
// stands right below the messages and scrolls with them.
func TestGTKHoldCardLayout(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		width int
		below bool
	}{{360, true}, {900, false}} {
		v, _, win := holdWindow(t, c.width)
		h := v.channel.hold
		onMain(func() {
			text := h.line.FirstChild()
			tb, ok1 := gtk.BaseWidget(text).ComputeBounds(win)
			bb, ok2 := h.button.ComputeBounds(win)
			lb, ok3 := v.channel.list.ComputeBounds(win)
			if !ok1 || !ok2 || !ok3 {
				t.Fatalf("%d px: no bounds", c.width)
			}
			if below := bb.Y() >= tb.Y()+tb.Height(); below != c.below {
				t.Errorf("%d px: button below the text %v, want %v (text %v, button %v)", c.width, below, c.below, rect(tb), rect(bb))
			}
			if c.below && tb.Width() < 250 {
				t.Errorf("%d px: the text has only %.0f px", c.width, tb.Width())
			}
			if gap := tb.Y() - (lb.Y() + lb.Height()); gap < 0 || gap > 40 {
				t.Errorf("%d px: the card stands %.0f px below the messages", c.width, gap)
			}
			if win.Width() != c.width {
				t.Errorf("the window is %d px wide, want %d", win.Width(), c.width)
			}
		})
	}
}

func rect(r *graphene.Rect) [4]float32 { return [4]float32{r.X(), r.Y(), r.Width(), r.Height()} }
