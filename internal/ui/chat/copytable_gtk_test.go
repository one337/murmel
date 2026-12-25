package chat

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/gsignaltest"
	"github.com/one337/murmel/internal/ui/richtext"
)

// A table in a message is copied from the menu of the text in any of its
// cells, and from that of the table beside the text. Pasted into the message
// field it is the table without the sender's colors; others get its text.
func TestGTKCopyTableFromAMessage(t *testing.T) {
	needGTK(t)
	const (
		message = `<p>before</p><table bgcolor="#ff0000"><tr><th>Day</th><th><font color="#00ff00">Time</font></th></tr>` +
			`<tr><td>Fri<br>day</td><td><a href="javascript:x">20:00</a><img src="https://example.org/a.png"></td></tr><tr><td></td><td align="right">ü</td></tr></table><p>after</p>`
		want = `<table border="1" cellspacing="0" cellpadding="4"><tr><th>Day</th><th>Time</th></tr>` +
			`<tr><td>Fri<br/>day</td><td>20:00</td></tr><tr><td></td><td align="right">ü</td></tr></table>`
		wantText = "Day\tTime\nFri day\t20:00\n\tü"
	)
	_, c := attachChat(t)
	st := rowStyle{kind: rowMessage, sender: "anna", blocks: richtext.Parse(message)}
	for look, build := range map[string]func() *chatRow{
		"classic": func() *chatRow { return newRow(st, senderOpts{}) },
		"bubbles": func() *chatRow { return newBubbleRow(st, bubbleOpts{}) },
	} {
		var win *gtk.Window
		var r *chatRow
		onMain(func() {
			r = build()
			list := gtk.NewListBox()
			list.Append(r.row)
			win = gtk.NewWindow()
			win.SetDefaultSize(600, 400)
			win.SetChild(list)
			win.Present()
		})
		t.Cleanup(func() { onMain(win.Destroy) })
		waitUntil(t, "the row", func() bool { return r.row.Height() > 0 })

		var table *gtk.Widget
		onMain(func() {
			for i, l := range r.texts {
				if inTable := i > 0 && i < len(r.texts)-1; (l.ExtraMenu() != nil) != inTable {
					t.Errorf("%s: %q has an entry to copy the table: %v, want %v", look, l.Text(), !inTable, inTable)
				}
			}
			table = gtk.BaseWidget(r.texts[1].Ancestor(gtk.GTypeScrolledWindow))
			c.view.Clipboard().SetText("")
			if !r.texts[2].ActivateAction("table.copy", nil) {
				t.Errorf("%s: nothing to copy the table with", look)
			}
			c.view.Emit("paste-clipboard")
		})
		waitUntil(t, "the table in the message field", func() bool { return c.ed.HTML() != "" })
		var text, html *string
		onMain(func() {
			if got := c.ed.HTML(); got != want {
				t.Errorf("%s: pasted\n%s\nwant\n%s", look, got, want)
			}
			c.ed.Load(nil)
			clip := c.view.Clipboard()
			clip.ReadTextAsync(t.Context(), func(res gio.AsyncResulter) {
				s, _ := clip.ReadTextFinish(res)
				text = &s
			})
			clip.ReadAsync(t.Context(), []string{"text/html"}, 0, func(res gio.AsyncResulter) {
				_, stream, err := clip.ReadFinish(res)
				if err != nil {
					t.Errorf("no HTML: %v", err)
					html = new(string)
					return
				}
				gfileio.LoadStream(t.Context(), stream, 1<<16, func(data []byte, _ error) {
					s := string(data)
					html = &s
				})
			})
		})
		waitUntil(t, "the text of the table", func() bool { return text != nil && html != nil })
		if *text != wantText {
			t.Errorf("%s: the text is %q, want %q", look, *text, wantText)
		}
		if got := *html; got != `<meta http-equiv="content-type" content="text/html; charset=utf-8">`+want {
			t.Errorf("%s: others get\n%s", look, got)
		}

		// On a cell without text.
		open := func() (menus int) {
			for w := table.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
				if m, ok := gtk.BaseWidget(w).Cast().(*gtk.PopoverMenu); ok && m.IsVisible() {
					menus++
				}
			}
			return menus
		}
		onMain(func() {
			ctrls := table.ObserveControllers()
			for i := range ctrls.NItems() {
				if g, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok && g.Button() == gdk.BUTTON_SECONDARY {
					g.Emit("pressed", 1, 5.0, float64(table.Height()-5))
				}
			}
			if n := open(); n != 1 {
				t.Errorf("%s: a right click on an empty cell opens %d menus", look, n)
			}
		})

		// With the keyboard, while the focus is on the table.
		press := func(keyval, state uint) (handled bool) {
			ctrls := table.ObserveControllers()
			for i := range ctrls.NItems() {
				if k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey); ok && k.PropagationPhase() == gtk.PhaseBubble {
					handled = gsignaltest.EmitKeyPressed(k, keyval, 0, state) || handled
				}
			}
			return handled
		}
		for name, key := range map[string][2]uint{"Menu": {gdk.KEY_Menu, 0}, "Shift+F10": {gdk.KEY_F10, uint(gdk.ShiftMask)}} {
			onMain(func() {
				for w := table.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
					if m, ok := gtk.BaseWidget(w).Cast().(*gtk.PopoverMenu); ok {
						m.Popdown()
					}
				}
			})
			waitUntil(t, "no menu", func() bool { return open() == 0 })
			onMain(func() {
				if !press(key[0], key[1]) || open() != 1 {
					t.Errorf("%s: %s opens %d menus on the table", look, name, open())
				}
			})
		}
		onMain(func() {
			if press(gdk.KEY_F10, 0) {
				t.Errorf("%s: the table takes F10", look)
			}
		})
	}
}

// A table in a channel description can be copied as well.
func TestGTKCopyTableFromADescription(t *testing.T) {
	needGTK(t)
	v, b := chatWindow(t)
	const table = `<table><tr><td>a</td><td>b</td></tr></table>`
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 0, Name: "Root", Description: table}, Changed: bus.ChannelChangeDescription})
	info := v.channel.info
	waitUntil(t, "the description", func() bool { return info.content != nil })
	onMain(func() {
		for name, box := range map[string]gtk.Widgetter{"above the chat": info.content, "on its page": info.pageText} {
			n := 0
			var walk func(gtk.Widgetter)
			walk = func(w gtk.Widgetter) {
				if l, ok := w.(*gtk.Label); ok && l.ExtraMenu() != nil {
					n++
				}
				for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
					walk(gtk.BaseWidget(c).Cast().(gtk.Widgetter))
				}
			}
			walk(box)
			if n != 2 {
				t.Errorf("%s: %d cells have an entry to copy the table, want 2", name, n)
			}
		}
	})
}
