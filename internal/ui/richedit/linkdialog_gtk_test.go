package richedit

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

// shownAdw returns an editor loaded with html in a libadwaita window, the
// host the editor's dialogs open in.
func shownAdw(t *testing.T, html string) (*Editor, *adw.Window) {
	t.Helper()
	return shownAdwSized(t, html, 640, 480)
}

// shownAdwSized is shownAdw with a window of w×h.
func shownAdwSized(t *testing.T, html string, w, h int) (*Editor, *adw.Window) {
	t.Helper()
	var e *Editor
	var win *adw.Window
	onMain(func() {
		e = New(320)
		e.Load(Parse(html))
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		box.Append(e.BoldButton())
		box.Append(e.ItalicButton())
		box.Append(e.View())
		box.Append(e.Swatch())
		win = adw.NewWindow()
		win.SetDefaultSize(w, h)
		win.SetContent(box)
		win.Present()
		e.View().GrabFocus()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	return e, win
}

// linkDialog waits until the link dialog shows in win and returns it.
func linkDialog(t *testing.T, win *adw.Window) *adw.AlertDialog {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var d *adw.AlertDialog
		onMain(func() {
			if v := win.VisibleDialog(); v != nil {
				d, _ = coreglib.BaseObject(v).Cast().(*adw.AlertDialog)
			}
		})
		if d != nil {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatal("no link dialog opened")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// noDialog waits until win shows no dialog.
func noDialog(t *testing.T, win *adw.Window) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var open bool
		onMain(func() { open = win.VisibleDialog() != nil })
		if !open {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the link dialog stayed open")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// dialogParts are the dialog's fields by title and its hint line.
type dialogParts struct {
	rows map[string]*adw.EntryRow
	hint *gtk.Label
}

func partsOf(d *adw.AlertDialog) dialogParts {
	p := dialogParts{rows: map[string]*adw.EntryRow{}}
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		switch v := coreglib.BaseObject(w).Cast().(type) {
		case *adw.EntryRow:
			p.rows[v.Title()] = v
			return
		case *gtk.Label:
			if v.HasCSSClass("caption") {
				p.hint = v
			}
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(d.ExtraChild())
	return p
}

// typeInto types s into a dialog field as the keyboard does (its text's
// insert-at-cursor keybinding signal), after what is there.
func typeInto(row *adw.EntryRow, s string) {
	row.SetPosition(-1)
	row.Delegate().Emit("insert-at-cursor", s)
}

// clickButton clicks the response button labelled label, as the user does.
func clickButton(t *testing.T, d *adw.AlertDialog, label string) {
	t.Helper()
	var find func(w gtk.Widgetter) *gtk.Button
	find = func(w gtk.Widgetter) *gtk.Button {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if b, ok := coreglib.BaseObject(c).Cast().(*gtk.Button); ok && b.Label() == label {
				return b
			}
			if b := find(c); b != nil {
				return b
			}
		}
		return nil
	}
	b := find(d)
	if b == nil {
		t.Errorf("no button %q in the link dialog", label)
		return
	}
	b.Emit("clicked")
}

// focusIn waits until the window's focus is in the text field of row.
func focusIn(t *testing.T, win *adw.Window, row *adw.EntryRow, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var ok bool
		onMain(func() {
			f := win.Focus()
			ok = f != nil && coreglib.BaseObject(f).Native() == coreglib.BaseObject(row.Delegate()).Native()
		})
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("%s: the focus is not in the field", what)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func linkRuns(t *testing.T, e *Editor) []string {
	t.Helper()
	var out []string
	for _, l := range lines(t, e) {
		for _, r := range l.Runs {
			if r.Link != "" {
				out = append(out, r.Text+"→"+r.Link)
			}
		}
	}
	return out
}

func wantRuns(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Errorf("%s: links %q, want %q", what, got, want)
	}
}

// Ctrl+K without a selection and away from a link asks for the text and
// the address, with the focus in the text field; Insert puts the text in
// as a link to the finished address, one step to undo.
func TestGTKLinkDialogInsertsNewText(t *testing.T) {
	needGTK(t)
	e, win := shownAdw(t, "<p>Regeln im</p>")
	onMain(func() {
		e.View().Clipboard().SetContent(nil)
		cursorToEnd(e)
		typeText(e, " ")
		pressKey(t, e, gdk.KEY_k, gdk.ControlMask)
	})
	d := linkDialog(t, win)
	var p dialogParts
	onMain(func() { p = partsOf(d) })
	text, addr := p.rows[i18n.Tr("Link Text")], p.rows[i18n.Tr("Address")]
	if text == nil || addr == nil || len(p.rows) != 2 {
		t.Fatalf("fields %v, want Link Text and Address", p.rows)
	}
	focusIn(t, win, text, "new link")
	onMain(func() {
		if d.Heading() != i18n.Tr("Insert Link") {
			t.Errorf("heading %q", d.Heading())
		}
		if d.ResponseEnabled("ok") {
			t.Error("Insert is enabled with empty fields")
		}
		typeInto(text, "Wiki")
		if d.ResponseEnabled("ok") {
			t.Error("Insert is enabled without an address")
		}
		typeInto(addr, "wiki.example.org")
		if !d.ResponseEnabled("ok") {
			t.Error("Insert is disabled with text and address")
		}
		if want := "https://wiki.example.org"; !p.hint.IsVisible() || !strings.Contains(p.hint.Text(), want) {
			t.Errorf("hint %q (shown %v), want the finished address %s", p.hint.Text(), p.hint.IsVisible(), want)
		}
		clickButton(t, d, i18n.Tr("_Insert"))
	})
	noDialog(t, win)
	wantRuns(t, "inserted", linkRuns(t, e), "Wiki→https://wiki.example.org")
	onMain(func() {
		if got := bufferText(e); got != "Regeln im Wiki" {
			t.Errorf("text %q", got)
		}
		e.Undo()
		if got := bufferText(e); got != "Regeln im " {
			t.Errorf("one undo left %q, want the text before", got)
		}
	})
}

// With a selection the dialog asks for the address only, the focus in it;
// the link covers the whole selection, also over several lines (one link
// per line) and over a link it holds in part (replaced); an image line
// stays without a link.
func TestGTKLinkDialogOnTheSelection(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name, html string
		from, to   int
		action     string
		prefill    string
		want       []string
	}{
		{"plain", "<p>eins zwei drei</p>", 5, 9, "insert-link", "", []string{"zwei→https://neu.example.org"}},
		{"lines", "<p>eins</p><p>zwei</p>", 0, 9, "insert-link", "",
			[]string{"eins→https://neu.example.org", "zwei→https://neu.example.org"}},
		{"part of a link", `<p>eins <a href="https://alt.example.org/">zwei</a>, drei</p>`, 0, 7, "edit-link",
			"https://alt.example.org/", []string{"eins zw→https://neu.example.org", "ei→https://alt.example.org/"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, win := shownAdw(t, c.html)
			onMain(func() {
				e.View().Clipboard().SetContent(nil)
				selectRange(e, c.from, c.to)
				pressMenuKey(e, gdk.KEY_Menu, 0)
				if !e.menuActions[c.action].Enabled() {
					t.Errorf("menu entry %s not offered", c.action)
				}
				e.View().ActivateAction(menuGroup+"."+c.action, nil)
				closeMenus(e)
			})
			d := linkDialog(t, win)
			var p dialogParts
			onMain(func() { p = partsOf(d) })
			addr := p.rows[i18n.Tr("Address")]
			if addr == nil || len(p.rows) != 1 {
				t.Fatalf("fields %v, want Address only", p.rows)
			}
			focusIn(t, win, addr, c.name)
			onMain(func() {
				if got := addr.Text(); got != c.prefill {
					t.Errorf("address %q, want %q", got, c.prefill)
				}
				addr.SetText("")
				typeInto(addr, "https://neu.example.org")
				label := i18n.Tr("_Insert")
				if c.prefill != "" {
					label = i18n.Tr("_Save")
				}
				clickButton(t, d, label)
			})
			noDialog(t, win)
			wantRuns(t, c.name, linkRuns(t, e), c.want...)
			var before []string
			for _, r := range linkRuns(t, e) {
				if !strings.Contains(r, "neu.example.org") {
					before = append(before, r)
				}
			}
			if c.prefill != "" {
				before = []string{"zwei→" + c.prefill}
			}
			onMain(func() { e.Undo() })
			wantRuns(t, c.name+", one undo", linkRuns(t, e), before...)
		})
	}
}

// On a link without a selection, Ctrl+K edits the whole link: the address
// filled in, Save gives the whole link the new address. Remove Link takes
// off the whole link there, with a selection only the selected part.
func TestGTKLinkDialogEditsAndRemovesTheLinkAtTheCursor(t *testing.T) {
	needGTK(t)
	e, win := shownAdw(t, `<p>im <a href="https://alt.example.org/">Wiki hier</a>, ende</p>`)
	onMain(func() {
		// Right after the link's end the cursor is on it too.
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(12))
		if !e.onLink() {
			t.Error("the cursor right after the link is not on it")
		}
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(14))
		if e.onLink() {
			t.Error("the cursor after the comma is on the link")
		}
		// Editing a link does not take the clipboard.
		e.View().Clipboard().SetText("https://clip.example.org/")
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(6))
		pressKey(t, e, gdk.KEY_k, gdk.ControlMask)
	})
	d := linkDialog(t, win)
	var p dialogParts
	onMain(func() { p = partsOf(d) })
	addr := p.rows[i18n.Tr("Address")]
	if addr == nil || len(p.rows) != 1 {
		t.Fatalf("fields %v, want Address only", p.rows)
	}
	focusIn(t, win, addr, "edit")
	time.Sleep(300 * time.Millisecond) // time for a clipboard read
	onMain(func() {
		if d.Heading() != i18n.Tr("Edit Link") || addr.Text() != "https://alt.example.org/" {
			t.Errorf("heading %q, address %q", d.Heading(), addr.Text())
		}
		addr.SetText("")
		typeInto(addr, "neu.example.org")
		clickButton(t, d, i18n.Tr("_Save"))
	})
	noDialog(t, win)
	wantRuns(t, "edited", linkRuns(t, e), "Wiki hier→https://neu.example.org")
	onMain(func() {
		selectRange(e, 3, 7)
		pressMenuKey(e, gdk.KEY_Menu, 0)
		e.View().ActivateAction(menuGroup+".remove-link", nil)
		closeMenus(e)
	})
	wantRuns(t, "part removed", linkRuns(t, e), " hier→https://neu.example.org")
	onMain(func() {
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(10))
		pressMenuKey(e, gdk.KEY_Menu, 0)
		e.View().ActivateAction(menuGroup+".remove-link", nil)
		closeMenus(e)
	})
	wantRuns(t, "link at the cursor removed", linkRuns(t, e))
	onMain(func() {
		e.Undo()
	})
	wantRuns(t, "after one undo", linkRuns(t, e), " hier→https://neu.example.org")
}

// A kind of address Murmel does not open shows the error below the field,
// as the field's description, with Insert disabled; the dialog keeps its
// width with and without the line, in a wide window too (where a dialog
// could grow); Cancel changes nothing and gives the focus back to the
// text.
func TestGTKLinkDialogRefusesUnsafeAddresses(t *testing.T) {
	needGTK(t)
	e, win := shownAdwSized(t, "<p>eins zwei</p>", 1280, 800)
	onMain(func() {
		e.View().Clipboard().SetContent(nil)
		selectRange(e, 0, 4)
		pressKey(t, e, gdk.KEY_k, gdk.ControlMask)
	})
	d := linkDialog(t, win)
	var p dialogParts
	onMain(func() { p = partsOf(d) })
	addr := p.rows[i18n.Tr("Address")]
	frameAfter(d)
	// The dialog widget spans its host; its content shows its width.
	var w0 int
	onMain(func() { w0 = gtk.BaseWidget(d.ExtraChild()).Width() })
	onMain(func() {
		typeInto(addr, "javascript:alert(1)")
		if d.ResponseEnabled("ok") {
			t.Error("Insert enabled for javascript:")
		}
		if !p.hint.IsVisible() || !p.hint.HasCSSClass("error") || !addr.HasCSSClass("error") ||
			!strings.Contains(p.hint.Text(), "mailto, steam") {
			t.Errorf("hint %q (shown %v, error %v), field error %v", p.hint.Text(), p.hint.IsVisible(), p.hint.HasCSSClass("error"), addr.HasCSSClass("error"))
		}
		if !gtk.TestAccessibleHasProperty(addr.Delegate(), gtk.AccessiblePropertyDescription) {
			t.Error("the error is not the address field's description")
		}
	})
	frameAfter(d)
	onMain(func() {
		if w := gtk.BaseWidget(d.ExtraChild()).Width(); w != w0 {
			t.Errorf("the dialog is %d px wide with the error, %d px without", w, w0)
		}
		addr.SetText("")
		if gtk.TestAccessibleHasProperty(addr.Delegate(), gtk.AccessiblePropertyDescription) {
			t.Error("the emptied address field still has a description")
		}
		typeInto(addr, "steam://run/440")
		if !d.ResponseEnabled("ok") || p.hint.HasCSSClass("error") || !strings.Contains(p.hint.Text(), "asks") {
			t.Errorf("steam: enabled %v, hint %q", d.ResponseEnabled("ok"), p.hint.Text())
		}
		clickButton(t, d, i18n.Tr("_Cancel"))
	})
	noDialog(t, win)
	wantRuns(t, "cancelled", linkRuns(t, e))
	onMain(func() {
		if !e.View().HasFocus() {
			t.Error("the text has no focus after Cancel")
		}
	})
}

// A new link takes an address from the clipboard, once, unless something
// was typed into the address before it arrived; nothing about the
// clipboard or the addresses goes into the log.
func TestGTKLinkDialogTakesTheClipboardOnce(t *testing.T) {
	needGTK(t)
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	e, win := shownAdw(t, "<p>eins</p>")
	onMain(func() {
		e.View().Clipboard().SetText("https://clip.example.org/x")
		cursorToEnd(e)
		pressKey(t, e, gdk.KEY_k, gdk.ControlMask)
	})
	d := linkDialog(t, win)
	var p dialogParts
	onMain(func() { p = partsOf(d) })
	addr := p.rows[i18n.Tr("Address")]
	deadline := time.Now().Add(2 * time.Second)
	for {
		var got string
		onMain(func() { got = addr.Text() })
		if got == "https://clip.example.org/x" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("address %q, want the clipboard's", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	onMain(func() {
		if p.hint.Text() != i18n.Tr("From the clipboard") {
			t.Errorf("hint %q", p.hint.Text())
		}
		clickButton(t, d, i18n.Tr("_Cancel"))
	})
	noDialog(t, win)
	// Typed before the clipboard arrives: the typed address stays.
	onMain(func() {
		pressKey(t, e, gdk.KEY_k, gdk.ControlMask)
		if v := win.VisibleDialog(); v != nil {
			if d, ok := coreglib.BaseObject(v).Cast().(*adw.AlertDialog); ok {
				typeInto(partsOf(d).rows[i18n.Tr("Address")], "getippt.example.org")
			}
		}
	})
	d = linkDialog(t, win)
	time.Sleep(300 * time.Millisecond)
	onMain(func() {
		p = partsOf(d)
		if got := p.rows[i18n.Tr("Address")].Text(); got != "getippt.example.org" {
			t.Errorf("address %q, want the typed one", got)
		}
		typeInto(p.rows[i18n.Tr("Link Text")], "Seite")
		clickButton(t, d, i18n.Tr("_Insert"))
	})
	noDialog(t, win)
	wantRuns(t, "typed", linkRuns(t, e), "Seite→https://getippt.example.org")
	if s := logged.String(); strings.Contains(s, "example.org") {
		t.Errorf("an address went into the log:\n%s", s)
	}
}

// Heading and bullet list: the menu marks them for the lines at the
// cursor, a heading of every level; Shift+Ctrl+H and Shift+Ctrl+L switch
// them, each one step to undo, and one replaces the other.
func TestGTKHeadingAndListFromMenuAndKeys(t *testing.T) {
	needGTK(t)
	e := shown(t, "<h1>eins</h1><h4>zwei</h4><p>drei</p><ul><li>vier</li></ul>")
	state := func(name string) bool {
		pressMenuKey(e, gdk.KEY_Menu, 0)
		v := e.menuActions[name].State()
		closeMenus(e)
		return v != nil && v.Boolean()
	}
	at := func(line int) { it, _ := e.Buffer().IterAtLine(line); e.Buffer().PlaceCursor(it) }
	onMain(func() {
		for line, want := range [][2]bool{{true, false}, {true, false}, {false, false}, {false, true}} {
			at(line)
			if h, l := state("heading"), state("list"); h != want[0] || l != want[1] {
				t.Errorf("line %d: heading %v list %v, want %v %v", line, h, l, want[0], want[1])
			}
		}
		at(3)
		pressKey(t, e, gdk.KEY_H, gdk.ControlMask|gdk.ShiftMask)
	})
	want := func(what string, kinds ...Kind) {
		t.Helper()
		got := lines(t, e)
		for i, k := range kinds {
			if i >= len(got) || got[i].Kind != k {
				t.Errorf("%s: lines %+v, want kinds %v", what, got, kinds)
				return
			}
		}
	}
	want("heading on a list item", HeadingLine, HeadingLine, ParaLine, HeadingLine)
	onMain(func() {
		if got := e.lineText(3); got != "vier" {
			t.Errorf("the item's text as a heading: %q", got)
		}
		pressKey(t, e, gdk.KEY_L, gdk.ControlMask|gdk.ShiftMask)
	})
	want("list on a heading", HeadingLine, HeadingLine, ParaLine, ItemLine)
	onMain(func() { e.Undo() })
	want("one undo", HeadingLine, HeadingLine, ParaLine, HeadingLine)
	onMain(func() { e.Undo() })
	want("two undos", HeadingLine, HeadingLine, ParaLine, ItemLine)
	onMain(func() {
		at(2)
		pressMenuKey(e, gdk.KEY_Menu, 0)
		e.View().ActivateAction(menuGroup+".heading", nil)
		closeMenus(e)
	})
	want("heading from the menu", HeadingLine, HeadingLine, HeadingLine, ItemLine)
	if got := lines(t, e); len(got) > 2 && got[2].Level != 0 && got[2].Level != 2 {
		t.Errorf("a new heading has level %d, want h2", got[2].Level)
	}
}
