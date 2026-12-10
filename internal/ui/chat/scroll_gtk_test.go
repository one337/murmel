package chat

import (
	"fmt"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// settleFrames gives GTK time for a few frames (layout and the jump to
// the bottom on the next frame).
func settleFrames() { time.Sleep(150 * time.Millisecond); onMain(func() {}) }

// newestHidden is how far the newest row of c reaches below (positive) or
// starts above (negative) the visible part of the scrollback; 0 when it is
// fully shown. A row not laid out yet counts as hidden.
func newestHidden(c *conversation) (px float32) {
	onMain(func() {
		row := c.hist.items[len(c.hist.items)-1].row
		b, ok := row.ComputeBounds(c.scroll)
		if !ok || row.Height() == 0 {
			px = 1e6
			return
		}
		if below := b.Y() + b.Height() - float32(gtk.BaseWidget(c.scroll).Height()); below > 0.5 {
			px = below
		} else if b.Y() < -0.5 {
			px = b.Y()
		}
	})
	return px
}

func logRow(i int) rowStyle {
	return rowStyle{kind: rowLog, at: time.Now(), content: fmt.Sprintf("user-%d joined the channel", i)}
}

// fill appends rows to c until it scrolls.
func fill(c *conversation) {
	for i := range 40 {
		onMain(func() { c.append(logRow(i)) })
	}
	settleFrames()
}

// waitFrames waits until w has drawn n more frames (5 s limit).
func waitFrames(t *testing.T, w gtk.Widgetter, n int) {
	t.Helper()
	ticks := 0
	onMain(func() {
		gtk.BaseWidget(w).AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			ticks++
			return ticks < n
		})
	})
	waitUntil(t, fmt.Sprintf("%d frames", n), func() bool { return ticks >= n })
}

// waitShown waits until the newest row of c is laid out and fully in view
// (5 s limit), and checks that it is still in view two frames later.
func waitShown(t *testing.T, c *conversation, what string) {
	t.Helper()
	var px float32
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if px = newestHidden(c); px == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("%s: the newest row is %v px out of view", what, px)
			return
		}
	}
	waitFrames(t, c.scroll, 2)
	if px = newestHidden(c); px != 0 {
		t.Errorf("%s: the newest row was shown, two frames later it is %v px out of view", what, px)
	}
}

// fillShown appends rows to c until it scrolls and waits until the newest
// is shown.
func fillShown(t *testing.T, c *conversation) {
	t.Helper()
	for i := range 40 {
		onMain(func() { c.append(logRow(i)) })
	}
	waitShown(t, c, "filled")
}

// upper is the height of c's scrollback.
func upper(c *conversation) (u float64) {
	onMain(func() { u = c.scroll.VAdjustment().Upper() })
	return u
}

// waitGrown waits until c's scrollback is taller than before (the new rows
// are laid out), then two more frames, so that a jump to the bottom queued
// for the next frame has run.
func waitGrown(t *testing.T, c *conversation, before float64, what string) {
	t.Helper()
	waitUntil(t, what+" laid out", func() bool { return c.scroll.VAdjustment().Upper() > before })
	waitFrames(t, c.scroll, 2)
}

// While the view is at the bottom, every new row is fully shown, whatever
// its kind and however many come at once.
func TestGTKNewestRowIsShown(t *testing.T) {
	needGTK(t)
	v, _ := chatWindow(t)
	c := v.channel
	fillShown(t, c)
	steps := []struct {
		name string
		add  func(i int)
	}{
		{"a log line", func(i int) { c.append(logRow(i)) }},
		{"two log lines at once", func(i int) { c.append(logRow(i)); c.append(logRow(i + 1)) }},
		{"a message", func(int) {
			c.append(rowStyle{kind: rowMessage, sender: "anna", at: time.Now(), content: "hello there"})
		}},
		{"an error", func(int) {
			c.append(rowStyle{kind: rowError, at: time.Now(), content: "The channel is full."})
		}},
		{"a message and an error", func(int) {
			c.append(rowStyle{kind: rowMessage, sender: "me", at: time.Now(), content: "hi"})
			c.append(rowStyle{kind: rowError, at: time.Now(), content: "Refused by the server."})
		}},
	}
	for i, st := range steps {
		for n := range 3 {
			onMain(func() { st.add(100*i + n) })
			waitShown(t, c, fmt.Sprintf("%s (%d)", st.name, n+1))
		}
	}
}

// A taller composer (several lines typed) makes the scrollback lower; the
// newest row stays in view.
func TestGTKNewestRowStaysShownWhenTheViewShrinks(t *testing.T) {
	needGTK(t)
	v, _ := chatWindow(t)
	c := v.channel
	fillShown(t, c)
	var page float64
	onMain(func() { page = c.scroll.VAdjustment().PageSize() })
	onMain(func() { c.composer.view.Buffer().SetText("one\ntwo\nthree\nfour\nfive") })
	waitUntil(t, "the composer to grow", func() bool { return c.scroll.VAdjustment().PageSize() < page })
	waitShown(t, c, "after the composer grew")
}

// Scrolled up, new rows leave the view where it is and offer
// the jump to the latest, which then shows the newest row.
func TestGTKScrolledUpStaysAndJumpShowsNewest(t *testing.T) {
	needGTK(t)
	v, _ := chatWindow(t)
	c := v.channel
	fillShown(t, c)
	onMain(func() { c.scroll.VAdjustment().SetValue(0) })
	waitFrames(t, c.scroll, 2)
	before := upper(c)
	onMain(func() { c.append(logRow(500)) })
	waitGrown(t, c, before, "the new row")
	var value float64
	var revealed bool
	onMain(func() { value, revealed = c.scroll.VAdjustment().Value(), c.jump.RevealChild() })
	if value != 0 || !revealed {
		t.Errorf("scrolled up: view moved to %v, jump offered %v; want 0 and offered", value, revealed)
	}
	onMain(func() { coreglib.BaseObject(c.jump.Child()).Emit("clicked") })
	waitShown(t, c, "after the jump")
}

// Private conversations scroll the same way.
func TestGTKNewestRowIsShownInPrivateChat(t *testing.T) {
	needGTK(t)
	v, _ := chatWindow(t)
	var c *conversation
	onMain(func() {
		v.openDM(convKey("u:7"), "anna")
		c = v.dms[convKey("u:7")]
	})
	waitUntil(t, "the private conversation on screen", func() bool { return c.scroll.Mapped() })
	fillShown(t, c)
	for i := range 3 {
		onMain(func() { c.append(logRow(900 + i)) })
		waitShown(t, c, fmt.Sprintf("private chat, row %d", i+1))
	}
}

// Rows that arrive while the window is not shown are in view once it is
// shown again; nothing has to run in the meantime.
func TestGTKRowsWhileHiddenAreShownLater(t *testing.T) {
	needGTK(t)
	v, _, win := chatWindowWith(t)
	c := v.channel
	fillShown(t, c)
	onMain(func() { win.SetVisible(false) })
	waitUntil(t, "the window hidden", func() bool { return !c.scroll.Mapped() })
	for i := range 5 {
		onMain(func() { c.append(logRow(700 + i)) })
	}
	onMain(func() { win.Present() })
	waitShown(t, c, "after showing the window again")
}

// Scrolled up, every new line offers the jump to the latest: a log line,
// an error, a server message and a message from someone else. One's own
// message instead takes the view to the bottom and keeps it there.
func TestGTKScrolledUpEveryLineOffersJump(t *testing.T) {
	needGTK(t)
	v, b, _, _ := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	c := v.channel
	for i := range 40 {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: fmt.Sprintf("line %d", i)})
	}
	waitUntil(t, "the messages", func() bool { return len(c.hist.items) >= 40 })
	waitShown(t, c, "the messages")
	scrolledUp := func() {
		onMain(func() {
			c.scroll.VAdjustment().SetValue(0)
			c.jump.SetRevealChild(false)
		})
		waitFrames(t, c.scroll, 2)
	}
	for _, step := range []struct {
		name string
		ev   bus.Event
	}{
		{"a log line", bus.UserUpdated{User: bus.UserInfo{Session: 7, Name: "anna", Channel: 4},
			Changed: bus.UserChangeChannel}},
		{"an error", bus.PermissionDenied{Reason: bus.DenyChannelFull}},
		{"a server message", bus.TextMessage{Sender: 0, ChannelIDs: []uint32{4}, Message: "notice"}},
		{"a message from someone else", bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "hi"}},
	} {
		scrolledUp()
		n, before := len(c.hist.items), upper(c)
		b.Emit(step.ev)
		waitUntil(t, step.name, func() bool { return len(c.hist.items) > n })
		waitGrown(t, c, before, step.name)
		var value float64
		var revealed bool
		onMain(func() { value, revealed = c.scroll.VAdjustment().Value(), c.jump.RevealChild() })
		if value != 0 || !revealed {
			t.Errorf("%s: view moved to %v, jump offered %v; want 0 and offered", step.name, value, revealed)
		}
	}

	scrolledUp()
	onMain(func() { c.jump.SetRevealChild(true) })
	onMain(func() {
		c.composer.buffer.SetText("my own")
		c.composer.Submit()
	})
	waitShown(t, c, "own message")
	var revealed bool
	onMain(func() { revealed = c.jump.RevealChild() })
	if revealed {
		t.Error("own message: the jump to the latest is still offered")
	}
	n := len(c.hist.items)
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 7, Name: "anna", Channel: 5}, Changed: bus.UserChangeChannel})
	waitUntil(t, "the log line", func() bool { return len(c.hist.items) > n })
	waitShown(t, c, "after one's own message the view stays at the bottom")
	var tip string
	onMain(func() { tip = gtk.BaseWidget(c.jump.Child()).TooltipText() })
	if tip != "Scroll to the newest line" {
		t.Errorf("jump tooltip %q, want %q", tip, "Scroll to the newest line")
	}
}

// FocusComposer puts the focus into the message field of the conversation
// on screen: the channel's, or a private conversation's once it is shown.
// The window's focus widget is checked, not HasFocus: that one is only true
// while the window is active, and without a window manager that depends on
// where the pointer is.
func TestGTKFocusComposerFollowsTheVisibleConversation(t *testing.T) {
	needGTK(t)
	v, _, win := chatWindowWith(t)
	isFocus := func(w gtk.Widgetter) bool {
		f := win.Focus()
		return f != nil && coreglib.BaseObject(f).Native() == coreglib.BaseObject(w).Native()
	}
	focusName := func() string {
		if f := win.Focus(); f != nil {
			return typeName(f)
		}
		return "nothing"
	}
	onMain(func() {
		if !v.FocusComposer() || !isFocus(v.channel.composer.view) {
			t.Errorf("focus on %s, want the channel's message field", focusName())
		}
		v.openDM(convKey("u:7"), "anna")
	})
	settleFrames()
	onMain(func() {
		v.channel.composer.view.GrabFocus()
		if !v.FocusComposer() || !isFocus(v.dms[convKey("u:7")].composer.view) {
			t.Errorf("focus on %s, want the private conversation's message field", focusName())
		}
	})
}
