package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/clicktest"
)

// What is selected in a message comes into the message field with its
// formatting, however it gets there; other programs get plain text, with inner
// items indented.
func TestGTKChatExcerptsKeepFormatting(t *testing.T) {
	needGTK(t)
	const doc = `<h2>Plan</h2>Meet <b>at</b> <a href="https://example.org/">home</a>` +
		`<ol><li>one<ul><li><i>two</i></li></ul></li><li>three</li></ol>` +
		`<table><tr><td>k</td><td>v <u>w</u></td></tr></table>`
	for _, c := range []struct {
		name string
		text int    // which of the message's texts, in the order of BuildText
		part string // of it
		want string
		// others is what other programs get.
		others string
	}{
		{"paragraph", 0, "Plan\nMeet at home", `<h2>Plan</h2><p>Meet <b>at</b> <a href="https://example.org/">home</a></p>`, "Plan\nMeet at home"},
		{"words", 0, "at ho", `<p><b>at</b> <a href="https://example.org/">ho</a></p>`, "at ho"},
		{"list", 1, "1. one\n◦ two\n2. thr", `<ol><li>one<ul><li><i>two</i></li></ul></li><li>thr</li></ol>`, "1. one\n  ◦ two\n2. thr"},
		{"cut item", 1, "ne\n◦ tw", `<ol><li>ne<ul><li><i>tw</i></li></ul></li></ol>`, "ne\n  ◦ tw"},
		{"cell", 3, "v w", `<p>v <u>w</u></p>`, "v w"},
	} {
		for _, way := range []string{"copy", "middle", "drag"} {
			t.Run(c.name+" by "+way, func(t *testing.T) {
				l := lookBubbles
				if way == "middle" {
					l = lookClassic
				}
				_, b, win, conv := keyChat(t, l)
				b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: doc})
				var r *chatRow
				waitUntil(t, "the message", func() bool {
					if len(conv.hist.items) < 4 {
						return false
					}
					r = conv.hist.items[3]
					return win.IsActive() && len(r.selectable) == 4 && r.texts[0].Width() > 0
				})
				var w gtk.Widgetter
				field := conv.composer.ed
				onMain(func() {
					focusRow(t, win, conv, 3)
					conv.onKey(gdk.KEY_Return, 0)
					for range c.text {
						moveFocus(win, true)
					}
					w = win.Focus()
					from := -1
					switch v := gtk.BaseWidget(w).Cast().(type) {
					case *gtk.Label:
						if from = strings.Index(v.Text(), c.part); from >= 0 {
							v.SelectRegion(from, from+len(c.part)) // all ASCII
						}
					case *gtk.TextView:
						buf := v.Buffer()
						all := buf.Text(buf.StartIter(), buf.EndIter(), false)
						if from = strings.Index(all, c.part); from >= 0 {
							from = len([]rune(all[:from]))
							buf.SelectRange(buf.IterAtOffset(from), buf.IterAtOffset(from+len([]rune(c.part))))
						}
					}
					if from < 0 {
						t.Errorf("%q is not in the text with the focus", c.part)
					}
					if way == "copy" {
						gtk.BaseWidget(w).Emit("copy-clipboard")
					}
				})
				if way == "drag" {
					waitAtRest(t, win)
				}
				var x, y, fx, fy int
				waitUntil(t, "the places", func() (ok bool) {
					fx, fy, ok = clicktest.Center(conv.composer.view)
					x, y = excerptPoint(w)
					return ok && win.PrimaryClipboard().IsLocal()
				})
				switch way {
				case "copy":
					var others string
					read := false
					onMain(func() {
						clip := win.Clipboard()
						clip.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
							others, _ = clip.ReadTextFinish(res)
							read = true
						})
					})
					waitUntil(t, "the text for others", func() bool { return read })
					if others != c.others {
						t.Errorf("others get %q, want %q", others, c.others)
					}
					onMain(func() { conv.composer.view.Emit("paste-clipboard") })
				case "middle":
					if err := clicktest.MiddleClick(fx, fy); err != nil {
						t.Fatal(err)
					}
				case "drag":
					if err := clicktest.Drag(x, y, fy); err != nil {
						t.Fatal(err)
					}
				}
				var got string
				waitUntil(t, "the text in the field", func() bool { got = field.HTML(); return got != "" })
				if got != c.want {
					t.Errorf("%s, want %s", got, c.want)
				}
				onMain(func() {
					if field.Undo(); field.HTML() != "" || field.CanUndo() {
						t.Errorf("taken back it is %s", field.HTML())
					}
				})
				if way == "drag" {
					// The first press after text was dropped is not one for GTK.
					if err := clicktest.Click(fx, fy); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

// Whatever Murmel shows of a message or a description can be copied with its
// formatting.
func TestGTKChatEveryTextKeepsFormatting(t *testing.T) {
	needGTK(t)
	const doc = `one <b>two</b>`
	v, b, _ := chatWindowWith(t)
	shows := func(what string, box func() gtk.Widgetter) {
		t.Helper()
		var l gtk.Widgetter
		waitUntil(t, what, func() bool {
			if w := box(); w != nil {
				l = findWidget(w, func(w gtk.Widgetter) bool {
					l, ok := gtk.BaseWidget(w).Cast().(*gtk.Label)
					return ok && l.Text() == "one two"
				})
			}
			return l != nil
		})
		onMain(func() {
			label := gtk.BaseWidget(l).Cast().(*gtk.Label)
			label.SetSelectable(true)
			label.SelectRegion(0, -1)
			label.Emit("copy-clipboard")
			field := v.channel.composer.ed
			field.Load(nil)
			v.channel.composer.view.Emit("paste-clipboard")
		})
		var got string
		waitUntil(t, "the paste of "+what, func() bool { got = v.channel.composer.ed.HTML(); return got != "" })
		if got != "<p>one <b>two</b></p>" {
			t.Errorf("%s: pasted %s", what, got)
		}
		onMain(func() { v.channel.composer.ed.Load(nil) })
	}
	last := func(c func() *conversation) func() gtk.Widgetter {
		return func() gtk.Widgetter {
			if c := c(); c != nil && len(c.hist.items) > 0 {
				return c.hist.items[len(c.hist.items)-1].row
			}
			return nil
		}
	}
	channel := func() *conversation { return v.channel }

	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 0, Name: "Root", Description: doc}, Changed: bus.ChannelChangeDescription})
	shows("the description on its page", func() gtk.Widgetter { return v.channel.info.pageText })
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{0}, Message: doc})
	shows("a message", last(channel))
	b.Emit(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: doc})
	shows("a private message", last(func() (c *conversation) {
		for _, c = range v.dms {
			break
		}
		return c
	}))
	onMain(func() {
		v.sender = &sentRecorder{}
		v.send(v.channel, 0, doc, "one two")
	})
	shows("an own message", last(channel))
	onMain(func() { v.reset() })
	const self = 1
	b.Emit(bus.Connected{SelfSession: self, Welcome: doc, Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 4, Name: "Quiet"}},
		Users: []bus.UserInfo{{Session: self, Name: "me", Channel: 0}}})
	shows("the welcome message", last(channel))
}

// waitAtRest waits until win has kept its layout for some frames; a new window
// is laid out again with each of its first ones. If that happens as a drag of
// text begins, GTK moves the pointer once more, and the label selects from the
// start of its selection to there instead of keeping it.
func waitAtRest(t *testing.T, win *gtk.Window) {
	t.Helper()
	const rest = 5
	frames := 0
	onMain(func() {
		surface := gdk.BaseSurface(win.Surface())
		laidOut := surface.ConnectLayout(func(int, int) { frames = 0 })
		win.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			if frames++; frames < rest {
				return true
			}
			surface.HandlerDisconnect(laidOut)
			return false
		})
	})
	waitUntil(t, "the window to be at rest", func() bool { return frames >= rest })
}

// excerptPoint is a place on the screen at the start of what is selected in w.
func excerptPoint(w gtk.Widgetter) (x, y int) {
	cx, cy, _ := clicktest.Center(w)
	left, top := cx-gtk.BaseWidget(w).Width()/2, cy-gtk.BaseWidget(w).Height()/2
	switch v := gtk.BaseWidget(w).Cast().(type) {
	case *gtk.Label:
		start, _, _ := v.SelectionBounds() // all ASCII
		ox, oy := v.LayoutOffsets()
		at := v.Layout().IndexToPos(start)
		return left + ox + (at.X()+at.Width()/4)/pango.SCALE, top + oy + (at.Y()+at.Height()/2)/pango.SCALE
	case *gtk.TextView:
		start, _, _ := v.Buffer().SelectionBounds()
		at := v.IterLocation(start)
		bx, by := v.BufferToWindowCoords(gtk.TextWindowWidget, at.X(), at.Y())
		return left + bx + 3, top + by + at.Height()/2
	}
	return cx, cy
}
