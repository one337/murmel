package chat

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/richtext"
)

// keyChat is a chat window in look l with three messages from anna; the
// newest has two links and an image.
func keyChat(t *testing.T, l look) (*View, *bus.Bus, *gtk.Window, *conversation) {
	t.Helper()
	v, b, win := chatWindowWith(t)
	onMain(func() { v.setLook(l) })
	for _, m := range []string{"first", "second",
		`See <a href="https://a.example/">A</a> and <a href="https://b.example/">B</a>` +
			`<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 40, 30)) + `"/>`} {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: m})
	}
	c := v.channel
	waitUntil(t, "the messages", func() bool { return len(c.hist.items) == 3 })
	// GTK orders the Tab stops by their position: wait for the layout,
	// until the image is shown with its size.
	waitUntil(t, "the image laid out", func() bool {
		img := findWidget(c.hist.items[2].row, func(w gtk.Widgetter) bool {
			return coreglib.BaseObject(w).Type().IsA(gtk.GTypeButton)
		})
		return img != nil && gtk.BaseWidget(img).Mapped() && gtk.BaseWidget(img).Width() > 0
	})
	return v, b, win, c
}

// stop names where the focus is: "row i", "text i" (a label of message
// i), "image i", "composer", or what else it is.
func stop(win *gtk.Window, c *conversation) string {
	f := win.Focus()
	if f == nil {
		return "none"
	}
	if sameWidget(f, c.composer.view) {
		return "composer"
	}
	row := focusedRow(f, c.list)
	if row == nil {
		return coreglib.BaseObject(f).Type().Name()
	}
	i := row.Index()
	switch {
	case sameWidget(f, row):
		return fmt.Sprintf("row %d", i)
	case coreglib.BaseObject(f).Type().IsA(gtk.GTypeLabel):
		return fmt.Sprintf("text %d", i)
	case coreglib.BaseObject(f).Type().IsA(gtk.GTypeButton):
		return fmt.Sprintf("image %d", i)
	}
	return fmt.Sprintf("%s in row %d", coreglib.BaseObject(f).Type().Name(), i)
}

// tabWalk moves the focus with Tab (forward) or Shift+Tab from the start
// of the window until it reaches the composer, and lists the stops in the
// scrollback on the way.
func tabWalk(t *testing.T, win *gtk.Window, c *conversation, forward bool) []string {
	t.Helper()
	var stops []string
	onMain(func() {
		win.SetFocus(nil)
		for range 60 {
			moveFocus(win, forward)
			s := stop(win, c)
			if s == "composer" {
				return
			}
			if strings.HasPrefix(s, "row ") || strings.HasPrefix(s, "text ") || strings.HasPrefix(s, "image ") ||
				strings.Contains(s, " in row ") {
				stops = append(stops, s)
			}
		}
		t.Errorf("Tab never reached the message field; stops %v", stops)
	})
	return stops
}

// moveFocus moves the keyboard focus as Tab (forward) or Shift+Tab does.
func moveFocus(win *gtk.Window, forward bool) {
	dir := gtk.DirTabBackward
	if forward {
		dir = gtk.DirTabForward
	}
	coreglib.BaseObject(win).Emit("move-focus", dir)
}

// selectableTexts lists the messages whose text is selectable.
func selectableTexts(c *conversation) []int {
	var out []int
	for i, r := range c.hist.items {
		for _, l := range r.texts {
			if l.Selectable() {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// A message is one stop for Tab: Tab enters the scrollback at the newest
// message, then reaches its two links and its image, then leaves; no
// other message and no text is a stop, and no text is selectable. In both
// looks.
func TestGTKChatMessageIsOneTabStop(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookBubbles, lookClassic} {
		_, _, win, c := keyChat(t, l)
		got := strings.Join(tabWalk(t, win, c, true), ", ")
		if want := "row 2, text 2, text 2, image 2"; got != want {
			t.Errorf("look %d: Tab stops %q, want %q", l, got, want)
		}
		var sel []int
		onMain(func() { sel = selectableTexts(c) })
		if len(sel) != 0 {
			t.Errorf("look %d: selectable texts %v after Tab", l, sel)
		}
	}
}

// The arrow keys (GtkListBox's move-cursor) go from message to message,
// Home to the oldest; Tab from there leaves the scrollback.
func TestGTKChatArrowsMoveBetweenMessages(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookBubbles, lookClassic} {
		_, _, win, c := keyChat(t, l)
		var got []string
		onMain(func() {
			win.SetFocus(nil)
			for moveFocus(win, true); !strings.HasPrefix(stop(win, c), "row"); moveFocus(win, true) {
				if stop(win, c) == "composer" {
					return
				}
			}
			got = append(got, stop(win, c))
			coreglib.BaseObject(c.list).Emit("move-cursor", gtk.MovementDisplayLines, -1, false, false)
			got = append(got, stop(win, c))
			coreglib.BaseObject(c.list).Emit("move-cursor", gtk.MovementBufferEnds, -1, false, false)
			got = append(got, stop(win, c))
			moveFocus(win, true)
			got = append(got, stop(win, c))
		})
		if want := "row 2, row 1, row 0, composer"; strings.Join(got, ", ") != want {
			t.Errorf("look %d: focus %v, want %s", l, got, want)
		}
	}
}

// Enter on a message makes its text selectable and puts the focus into
// it; Escape goes back to the message (the text is no longer selectable),
// Escape again to the message field. In both looks.
func TestGTKChatEnterFocusesTheText(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookBubbles, lookClassic} {
		_, _, win, c := keyChat(t, l)
		onMain(func() {
			focusRow(t, win, c, 1)
			// With a modifier, Enter and Escape are not the scrollback's.
			if c.onKey(gdk.KEY_Return, gdk.ShiftMask) || c.onKey(gdk.KEY_Escape, gdk.ControlMask) || stop(win, c) != "row 1" {
				t.Errorf("look %d: Shift+Enter or Ctrl+Escape taken (focus on %s)", l, stop(win, c))
			}
			if !c.onKey(gdk.KEY_Return, 0) {
				t.Errorf("look %d: Enter not handled", l)
			}
			if s := stop(win, c); s != "text 1" {
				t.Errorf("look %d: Enter: focus on %s, want text 1", l, s)
			}
			if sel := selectableTexts(c); len(sel) != 1 || sel[0] != 1 {
				t.Errorf("look %d: Enter: selectable texts %v, want [1]", l, sel)
			}
			if !c.onKey(gdk.KEY_Escape, 0) || stop(win, c) != "row 1" {
				t.Errorf("look %d: Escape in the text: focus on %s, want row 1", l, stop(win, c))
			}
			if sel := selectableTexts(c); len(sel) != 0 {
				t.Errorf("look %d: Escape: selectable texts %v", l, sel)
			}
			if !c.onKey(gdk.KEY_Escape, 0) || stop(win, c) != "composer" {
				t.Errorf("look %d: Escape on the message: focus on %s, want the composer", l, stop(win, c))
			}
			// Keys in the message field are not the scrollback's.
			if c.onKey(gdk.KEY_Escape, 0) || c.onKey(gdk.KEY_Return, 0) {
				t.Errorf("look %d: key in the message field taken", l)
			}
		})
	}
}

// A text made selectable by Enter is no longer selectable once the focus
// has left its message (Tab out of the scrollback, or onto another
// message).
func TestGTKChatTextSelectableOnlyWhileFocused(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookBubbles, lookClassic} {
		_, _, win, c := keyChat(t, l)
		onMain(func() {
			focusRow(t, win, c, 2)
			c.onKey(gdk.KEY_Return, 0)
			for range 10 {
				if stop(win, c) == "composer" {
					break
				}
				moveFocus(win, true)
			}
			if sel := selectableTexts(c); stop(win, c) != "composer" || len(sel) != 0 {
				t.Errorf("look %d: after Tab out (focus %s): selectable texts %v", l, stop(win, c), sel)
			}
		})
	}
}

// The middle button of the mouse pastes the text selected in a message into
// the message field. The text stays selected until the focus is back in the
// list: on the message itself or on another one.
func TestGTKChatMiddleClickPastesTheSelection(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookBubbles, lookClassic} {
		for _, message := range []string{"some words", "<ul><li>some words</li></ul>"} {
			_, _, win, c := keyChat(t, l)
			var r *chatRow
			onMain(func() {
				c.append(rowStyle{kind: rowMessage, sender: "anna", blocks: richtext.Parse(message)})
				r = c.hist.items[len(c.hist.items)-1]
			})
			waitUntil(t, "the window", func() bool { return win.IsActive() && r.texts[0].Width() > 0 })
			var want string
			onMain(func() {
				focusRow(t, win, c, 3)
				c.onKey(gdk.KEY_Return, 0)
				if v := listInFocus(win); v != nil {
					v.Buffer().SelectRange(v.Buffer().IterAtOffset(2), v.Buffer().EndIter())
				} else {
					r.texts[0].SelectRegion(0, 4)
				}
				want = map[bool]string{true: "some words", false: "some"}[strings.HasPrefix(message, "<ul>")]
			})
			var x, y int
			waitUntil(t, "the message field", func() bool {
				var ok bool
				x, y, ok = clicktest.Center(c.composer.view)
				return ok && win.PrimaryClipboard().IsLocal()
			})
			if err := clicktest.MiddleClick(x, y); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the pasted text", func() bool { return fieldTextNow(c.composer) != "" })
			onMain(func() {
				if got := fieldTextNow(c.composer); got != want || stop(win, c) != "composer" {
					t.Errorf("look %d, %s: pasted %q, want %q; the focus is on %s", l, message, got, want, stop(win, c))
				}
				if !r.selected() {
					t.Errorf("look %d, %s: no longer selected", l, message)
				}
				for range 20 {
					if moveFocus(win, true); focusedRow(win.Focus(), c.list) != nil {
						break
					}
					if !r.selected() {
						t.Errorf("look %d, %s: no longer selected on %s", l, message, stop(win, c))
						break
					}
				}
				if got := stop(win, c); got != "row 3" || r.selected() || c.textRow != nil {
					t.Errorf("look %d, %s: back on %s, selected %v", l, message, got, r.selected())
				}
				// Left with the keyboard after that, it is selected no longer.
				c.onKey(gdk.KEY_Return, 0)
				if c.composer.view.GrabFocus(); c.textRow != nil {
					t.Errorf("look %d, %s: still selectable without a press", l, message)
				}
				// Nor after a press with nothing selected.
				focusRow(t, win, c, 3)
				c.onKey(gdk.KEY_Return, 0)
				if v := listInFocus(win); v != nil {
					v.Buffer().PlaceCursor(v.Buffer().StartIter())
				} else {
					r.texts[0].SelectRegion(0, 0)
				}
			})
			if err := clicktest.Click(x, y); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the focus in the message field", func() bool { return stop(win, c) == "composer" })
			onMain(func() {
				if c.textRow != nil {
					t.Errorf("look %d, %s: still selectable with nothing selected", l, message)
				}
			})
		}
	}
}

// Tab into the scrollback comes back to the message focused last there,
// also after the messages were built anew in the other look.
func TestGTKChatTabReturnsToTheLastMessage(t *testing.T) {
	needGTK(t)
	v, _, win, c := keyChat(t, lookBubbles)
	onMain(func() {
		focusRow(t, win, c, 1)
		c.onKey(gdk.KEY_Escape, 0) // to the message field
	})
	if got := tabWalk(t, win, c, true); len(got) == 0 || got[0] != "row 1" {
		t.Errorf("Tab after leaving message 1: stops %v, want row 1 first", got)
	}
	onMain(func() { v.setLook(lookClassic) })
	if got := tabWalk(t, win, c, true); len(got) == 0 || got[0] != "row 1" {
		t.Errorf("Tab after the look changed: stops %v, want row 1 first", got)
	}
}

// A press on a message makes its text selectable before the text sees
// the press (so the same drag selects it), and only that message's.
func TestGTKChatPressMakesTheTextSelectable(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookBubbles, lookClassic} {
		_, _, _, c := keyChat(t, l)
		var press *gtk.GestureClick
		onMain(func() {
			ctrls := c.list.ObserveControllers()
			for i := uint(0); i < ctrls.NItems(); i++ {
				if g, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok && g.PropagationPhase() == gtk.PhaseCapture && g.Button() == 0 {
					press = g
				}
			}
		})
		if press == nil {
			t.Fatalf("look %d: the list has no capture-phase click gesture for every button", l)
		}
		// Positions are known after the layout: the newest text lies below
		// the oldest.
		waitUntil(t, "the layout", func() bool {
			at := func(i int) float32 {
				p, ok := c.hist.items[i].texts[0].ComputePoint(c.list, graphene.NewPointAlloc())
				if !ok {
					return -1
				}
				return p.Y()
			}
			return at(0) >= 0 && at(2) > at(0)+10
		})
		for _, i := range []int{0, 2} {
			onMain(func() {
				text := c.hist.items[i].texts[0]
				from := graphene.NewPointAlloc()
				from.Init(2, 2)
				p, ok := text.ComputePoint(c.list, from)
				if !ok {
					t.Fatalf("look %d: no position for the text of message %d", l, i)
				}
				coreglib.BaseObject(press).Emit("pressed", 1, float64(p.X()), float64(p.Y()))
				if sel := selectableTexts(c); len(sel) != 1 || sel[0] != i {
					t.Errorf("look %d: press on message %d: selectable texts %v", l, i, sel)
				}
			})
		}
	}
}

// Enter and Escape reach the scrollback before the focused widget (a key
// controller in the capture phase).
func TestGTKChatKeysAreCaptured(t *testing.T) {
	needGTK(t)
	_, _, _, c := keyChat(t, lookBubbles)
	onMain(func() {
		ctrls := c.list.ObserveControllers()
		for i := uint(0); i < ctrls.NItems(); i++ {
			if k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey); ok && k.PropagationPhase() == gtk.PhaseCapture {
				return
			}
		}
		t.Error("the list has no key controller in the capture phase")
	})
}

// focusRow moves the focus with Tab to the newest message and with the
// arrow keys to message i.
func focusRow(t *testing.T, win *gtk.Window, c *conversation, i int) {
	t.Helper()
	win.SetFocus(nil)
	for moveFocus(win, true); !strings.HasPrefix(stop(win, c), "row "); moveFocus(win, true) {
		if stop(win, c) == "composer" {
			t.Fatal("Tab never reached a message")
		}
	}
	for range len(c.hist.items) {
		if stop(win, c) == fmt.Sprintf("row %d", i) {
			return
		}
		coreglib.BaseObject(c.list).Emit("move-cursor", gtk.MovementDisplayLines, -1, false, false)
	}
	t.Fatalf("the arrow keys never reached message %d (focus on %s)", i, stop(win, c))
}

// Escape in the menu of a text (a popover) is the menu's: the scrollback
// leaves it alone.
func TestGTKChatEscapeInATextMenuIsTheMenus(t *testing.T) {
	needGTK(t)
	_, _, win, c := keyChat(t, lookBubbles)
	onMain(func() {
		focusRow(t, win, c, 1)
		c.onKey(gdk.KEY_Return, 0)
		c.hist.items[1].texts[0].ActivateAction("menu.popup", nil)
	})
	waitUntil(t, "the text's menu", func() bool {
		f := win.Focus()
		return f != nil && inPopover(f, c.hist.items[1].row)
	})
	onMain(func() {
		if c.onKey(gdk.KEY_Escape, 0) {
			t.Error("Escape in the text's menu taken by the scrollback")
		}
	})
}

// A message that was focused last and then dropped out of the scrollback
// (the oldest goes when it is full) is forgotten: Tab enters at the
// newest message.
func TestGTKChatTabAfterTheFocusedMessageWasDropped(t *testing.T) {
	needGTK(t)
	_, b, win, c := keyChat(t, lookBubbles)
	onMain(func() {
		c.hist.limit = 3
		focusRow(t, win, c, 0)
		c.onKey(gdk.KEY_Escape, 0)
	})
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "fourth"})
	waitUntil(t, "the fourth message", func() bool {
		return len(c.hist.items) == 3 && c.hist.items[2].st.content == "fourth"
	})
	if got := tabWalk(t, win, c, true); len(got) == 0 || got[0] != "row 2" {
		t.Errorf("Tab after the focused message was dropped: stops %v, want row 2 first", got)
	}
}

// A message shown from plain text (no formatting parsed) follows the text
// mode too: not selectable, unless made so. In both looks.
func TestGTKChatPlainTextFollowsTheTextMode(t *testing.T) {
	needGTK(t)
	onMain(func() {
		st := rowStyle{kind: rowMessage, sender: "anna", content: "plain words"}
		for name, r := range map[string]*chatRow{"classic": newRow(st, senderOpts{}),
			"bubbles": newBubbleRow(st, bubbleOpts{})} {
			text := labelWithText(r.row, "plain words")
			if text == nil || len(r.texts) != 1 || !sameWidget(r.texts[0], text) || text.Selectable() {
				t.Errorf("%s: the text is not the row's one text, or selectable", name)
				continue
			}
			r.setTextMode(true)
			if !text.Selectable() {
				t.Errorf("%s: text mode on: the text is not selectable", name)
			}
		}
	})
}
