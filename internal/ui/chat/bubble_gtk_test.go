package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// withClass is the first widget under w with the style class (nil: none).
func withClass(w gtk.Widgetter, class string) gtk.Widgetter {
	return findWidget(w, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass(class) })
}

// shownLabel reports whether a label with text is visible under w.
func shownLabel(w gtk.Widgetter, text string) bool {
	l := labelWithText(w, text)
	return l != nil && l.Visible()
}

// shownAvatar reports whether an avatar is visible under w.
func shownAvatar(w gtk.Widgetter) bool {
	a := findWidget(w, func(w gtk.Widgetter) bool { _, ok := w.(*adw.Avatar); return ok })
	return a != nil && gtk.BaseWidget(a).Visible()
}

// Messages in a row from one sender are one group: name and avatar at the
// first bubble only, tighter corners between them; one's own messages are
// at the end side without a name; another sender starts a new group.
func TestGTKBubblesGroupMessagesFromOneSender(t *testing.T) {
	needGTK(t)
	v, b, _, _ := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	c := v.channel
	for _, m := range []string{"one", "two"} {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: m})
	}
	waitUntil(t, "anna's messages", func() bool { return len(c.hist.items) >= 2 })
	onMain(func() {
		c.composer.buffer.SetText("mine")
		c.composer.Submit()
	})
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "three"})
	waitUntil(t, "all messages", func() bool { return len(c.hist.items) >= 4 })
	want := []struct {
		text                  string
		own, up, down, header bool
	}{
		{"one", false, false, true, true},
		{"two", false, true, false, false},
		{"mine", true, false, false, false},
		{"three", false, false, false, true},
	}
	onMain(func() {
		for i, w := range want {
			row := c.hist.items[i].row
			bubble := withClass(row, "bubble")
			if bubble == nil {
				t.Errorf("%q: no bubble", w.text)
				continue
			}
			bw := gtk.BaseWidget(bubble)
			if bw.HasCSSClass("own") != w.own || bw.HasCSSClass("cont-up") != w.up || bw.HasCSSClass("cont-down") != w.down {
				t.Errorf("%q: classes %v; want own %v, cont-up %v, cont-down %v", w.text, bw.CSSClasses(), w.own, w.up, w.down)
			}
			side := gtk.BaseWidget(bw.Parent())
			if wantAlign := map[bool]gtk.Align{true: gtk.AlignEnd, false: gtk.AlignStart}[w.own]; side.HAlign() != wantAlign {
				t.Errorf("%q: on side %v, want %v", w.text, side.HAlign(), wantAlign)
			}
			if got := shownLabel(row, "anna"); got != w.header {
				t.Errorf("%q: sender name shown %v, want %v", w.text, got, w.header)
			}
			if got := shownAvatar(row); got != w.header {
				t.Errorf("%q: avatar shown %v, want %v", w.text, got, w.header)
			}
			if labelWithText(row, w.text) == nil {
				t.Errorf("%q: text not in its row", w.text)
			}
		}
	})
}

// Events and errors between bubbles are small pills, errors in the error
// style.
func TestGTKBubbleLookShowsEventsAsPills(t *testing.T) {
	needGTK(t)
	v, b := chatWindow(t)
	c := v.channel
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 7, Name: "anna", Channel: 0}, Changed: bus.UserChangeChannel})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyChannelFull})
	waitUntil(t, "the rows", func() bool { return len(c.hist.items) >= 2 })
	onMain(func() {
		for i, wantErr := range []bool{false, true} {
			pill := withClass(c.hist.items[i].row, "system-pill")
			if pill == nil {
				t.Errorf("row %d: no pill", i)
				continue
			}
			if got := gtk.BaseWidget(pill).HasCSSClass("error"); got != wantErr {
				t.Errorf("row %d: error style %v, want %v", i, got, wantErr)
			}
			if text := pill.(*gtk.Label).Text(); !strings.Contains(text, c.hist.items[i].st.content) {
				t.Errorf("row %d: pill %q does not show %q", i, text, c.hist.items[i].st.content)
			}
		}
	})
}

// A bubble leaves less space to the other side in a narrow list than in a
// wide one.
func TestGTKBubbleGapFollowsTheListWidth(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct{ width, gap int }{{360, bubbleGapNarrow}, {600, bubbleGapWide}} {
		t.Run(fmt.Sprintf("%dpx", tc.width), func(t *testing.T) {
			v, b := chatWindowSized(t, tc.width)
			c := v.channel
			b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "hello"})
			waitUntil(t, "anna's message", func() bool { return len(c.hist.items) >= 1 })
			onMain(func() { c.appendOwn(rowStyle{kind: rowMessage, sender: "me", content: "hi", session: 1, own: true}) })
			var otherEnd, ownStart int
			var narrow bool
			var page float64
			ok := false
			for deadline := time.Now().Add(5 * time.Second); !ok && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				onMain(func() {
					otherEnd = gtk.BaseWidget(gtk.BaseWidget(withClass(c.hist.items[0].row, "bubble")).Parent()).MarginEnd()
					ownStart = gtk.BaseWidget(gtk.BaseWidget(withClass(c.hist.items[1].row, "bubble")).Parent()).MarginStart()
					narrow, page = c.narrow, c.scroll.HAdjustment().PageSize()
				})
				ok = otherEnd == tc.gap && ownStart == tc.gap
			}
			if !ok {
				t.Errorf("gap beside other people's bubbles %d px, beside one's own %d px, want %d (narrow %v, list %v px)", otherEnd, ownStart, tc.gap, narrow, page)
			}
		})
	}
}

// The chat-messages setting switches every conversation between bubbles
// and classic lines: the same messages, and a view at the bottom stays
// there.
func TestGTKChatMessagesSettingSwitchesTheLook(t *testing.T) {
	needGTK(t)
	v, b := chatWindow(t)
	st := settings.NewMemory()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	onMain(func() { v.UseSettings(ctx, st) })
	c := v.channel
	for i := range 30 {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: fmt.Sprintf("message %d", i)})
	}
	waitUntil(t, "the messages", func() bool { return len(c.hist.items) >= 30 })
	waitShown(t, c, "bubbles")
	for _, tc := range []struct {
		value   string
		bubbles bool
	}{{"classic", false}, {"bubbles", true}} {
		onMain(func() { st.SetChatMessages(tc.value) })
		waitUntil(t, tc.value+" rows", func() bool {
			return (withClass(c.hist.items[0].row, "bubble") != nil) == tc.bubbles
		})
		onMain(func() {
			if n := len(c.hist.items); n != 30 {
				t.Errorf("%s: %d rows, want 30", tc.value, n)
			}
			for i, r := range c.hist.items {
				if (withClass(r.row, "bubble") != nil) != tc.bubbles {
					t.Errorf("%s: row %d in the other look", tc.value, i)
				}
				if want := fmt.Sprintf("message %d", i); labelWithText(r.row, want) == nil {
					t.Errorf("%s: row %d lost its text %q", tc.value, i, want)
				}
			}
		})
		waitShown(t, c, tc.value)
	}
}

// A private conversation's header shows the person's avatar, name and
// channel right after the back button, also with a short name and
// channel, and "offline" once the person has left; in a 360 px
// window a very long name and channel are shortened, the window stays
// 360 px. The channel chat's
// header stays centred.
func TestGTKPrivateHeaderShowsThePersonAtTheStart(t *testing.T) {
	needGTK(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	long := strings.Repeat("Annabelle", 6)
	room := strings.Repeat("Spieleabend ", 6)
	var v *View
	var win *gtk.Window
	onMain(func() {
		v = NewView(ctx, b, &sentRecorder{})
		win = gtk.NewWindow()
		win.SetDefaultSize(360, 500)
		win.SetChild(v.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(bus.Connected{SelfSession: 1,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root", Permissions: perms(textAllowed)},
			{ID: 5, Name: room, Permissions: perms(textAllowed)}},
		Users: []bus.UserInfo{{Session: 1, Name: "me", Channel: 0}, {Session: 7, Name: long, Channel: 5},
			{Session: 8, Name: "Bo", Channel: 0}},
	})
	waitUntil(t, "the connection", func() bool { return v.bus.State().SelfSession == 1 })
	var dm *conversation
	onMain(func() {
		key := keyForUser(bus.UserInfo{Session: 7, Name: long})
		v.openDM(key, long)
		dm = v.dms[key]
	})
	waitUntil(t, "the header laid out", func() bool { return dm.name.Width() > 0 && dm.person.Width() > 0 })
	waitFrames(t, dm.header, 2)
	onMain(func() {
		if dm.name.Text() != long || dm.where.Text() != "in "+room || !dm.where.Visible() {
			t.Errorf("header %q / %q (shown %v), want %q / %q", dm.name.Text(), dm.where.Text(), dm.where.Visible(), long, "in "+room)
		}
		if !dm.name.Layout().IsEllipsized() || !dm.where.Layout().IsEllipsized() {
			t.Errorf("name ellipsized %v, channel ellipsized %v; want both shortened", dm.name.Layout().IsEllipsized(), dm.where.Layout().IsEllipsized())
		}
		minW, _, _, _ := gtk.BaseWidget(win).Measure(gtk.OrientationHorizontal, -1)
		if minW > 360 || win.Width() > 360 {
			t.Errorf("window needs %d px (now %d px), want at most 360", minW, win.Width())
		}
		// Right after the back button: the avatar's start is within the
		// back button's width of the header's start.
		at, ok := gtk.BaseWidget(dm.person).ComputePoint(dm.header, graphene.NewPointAlloc())
		if !ok || at.X() > 60 {
			t.Errorf("avatar at x=%v (ok %v), want right after the back button", at.X(), ok)
		}
		if v.channel.header.TitleWidget() == nil || v.channel.name != nil {
			t.Error("the channel chat's header lost its centred title")
		}
	})
	var short *conversation
	onMain(func() {
		key := keyForUser(bus.UserInfo{Session: 8, Name: "Bo"})
		v.openDM(key, "Bo")
		short = v.dms[key]
	})
	waitUntil(t, "the short header laid out", func() bool { return short.name.Width() > 0 && short.person.Width() > 0 })
	waitFrames(t, short.header, 2)
	onMain(func() {
		at, ok := gtk.BaseWidget(short.person).ComputePoint(short.header, graphene.NewPointAlloc())
		if !ok || at.X() > 60 {
			t.Errorf("short name: avatar at x=%v (ok %v), want right after the back button", at.X(), ok)
		}
	})
	// Bo leaves: the name stays, the second line says so.
	b.Emit(bus.UserRemoved{Session: 8})
	waitUntil(t, "Bo offline", func() bool { return short.where.Text() == "offline" })
	onMain(func() {
		if short.name.Text() != "Bo" || !short.where.Visible() {
			t.Errorf("offline header %q / %q (shown %v), want %q / %q", short.name.Text(), short.where.Text(), short.where.Visible(), "Bo", "offline")
		}
	})
}
