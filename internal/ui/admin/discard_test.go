package admin

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/closeguard"
	"github.com/one337/murmel/internal/ui/richedit"
)

// discardEditor is a channel editor in a window of its own, with the ACL
// loaded; the server answers every ACL request with the same ACL, and the
// test sees what saving sends.
type discardEditor struct {
	e     *channelEditor
	d     *adw.Dialog
	win   *adw.Window
	mu    sync.Mutex
	edits []bus.ChannelEditRequested
	saves []bus.ACLSaveRequested
	// server is the ACL the server answers with after the first request
	// (the opening dialog's always gets discardACL).
	server bus.ACLFetched
	asked  int
}

// discardACL has an own rule and an own group, so that the Groups and
// Permissions pages have something to change.
var discardACL = bus.ACLFetched{ChannelID: 5, Inherits: true, Rules: []bus.ACLRuleInfo{ownRule},
	Groups: []bus.ACLGroupInfo{{Name: "team", InheritUsers: true, Inheritable: true}}}

// openDiscardEditor opens the editor for info (ID 5) in a window width
// wide; narrow windows show Cancel as an icon.
func openDiscardEditor(t *testing.T, info bus.ChannelInfo, width int) *discardEditor {
	t.Helper()
	info.ID = 5
	b := bus.New(nil)
	t.Cleanup(b.Close)
	b.Emit(bus.Connected{SelfSession: 1, ChannelListeners: true, Channels: []bus.ChannelInfo{info}})
	for deadline := time.Now().Add(2 * time.Second); b.State().Connection != bus.StateConnected; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
	}
	x := &discardEditor{server: discardACL}
	t.Cleanup(bus.Subscribe(b, func(ev bus.ChannelEditRequested) { x.mu.Lock(); x.edits = append(x.edits, ev); x.mu.Unlock() }))
	t.Cleanup(bus.Subscribe(b, func(ev bus.ACLSaveRequested) { x.mu.Lock(); x.saves = append(x.saves, ev); x.mu.Unlock() }))
	t.Cleanup(bus.Subscribe(b, func(bus.ACLRequested) {
		x.mu.Lock()
		x.asked++
		now := x.server
		if x.asked == 1 {
			now = discardACL
		}
		x.mu.Unlock()
		b.Emit(now)
	}))
	onMain(func() {
		x.win = adw.NewWindow()
		x.win.SetSizeRequest(width, 700)
		x.win.Present()
		x.e, x.d = newChannelEditor(b, info, PageGeneral)
		x.d.Present(x.win)
	})
	waitFor(t, "the ACL and the description to load", func() bool { return x.e.work != nil && x.e.desc != nil })
	t.Cleanup(func() {
		onMain(func() {
			if q := x.e.discard; q != nil && q.Parent() != nil {
				q.ForceClose()
			}
			if q := x.e.conflict; q != nil && q.Parent() != nil {
				q.ForceClose()
			}
			if x.d.Parent() != nil {
				x.d.ForceClose()
			}
			x.win.Destroy()
		})
	})
	return x
}

// sent returns what saving sent, after the bus has delivered it.
func (x *discardEditor) sent() ([]bus.ChannelEditRequested, []bus.ACLSaveRequested) {
	time.Sleep(200 * time.Millisecond)
	onMain(func() {})
	x.mu.Lock()
	defer x.mu.Unlock()
	return slices.Clone(x.edits), slices.Clone(x.saves)
}

func (x *discardEditor) open() bool {
	var open bool
	onMain(func() { open = x.d.Parent() != nil })
	return open
}

// question returns the open question before closing, or nil.
func (x *discardEditor) question() *adw.AlertDialog {
	var q *adw.AlertDialog
	onMain(func() {
		if x.e.discard != nil && x.e.discard.Parent() != nil {
			q = x.e.discard
		}
	})
	return q
}

// testPNG is a small PNG file.
func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 48, 32))
	for x := range 48 {
		for y := range 32 {
			img.Set(x, y, color.RGBA{200, 120, 40, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// typeAtEnd types text at the end of the description, as the keyboard
// does (one user action).
func typeAtEnd(e *channelEditor, text string) {
	b := e.desc.ed.Buffer()
	b.PlaceCursor(b.EndIter())
	b.BeginUserAction()
	b.InsertInteractiveAtCursor(text, true)
	b.EndUserAction()
}

// titledRow finds the row of type T titled title below w.
func titledRow[T interface {
	gtk.Widgetter
	Title() string
}](w gtk.Widgetter, title string) T {
	r, _ := findRow[T](w, title)
	return r
}

func findRow[T interface {
	gtk.Widgetter
	Title() string
}](w gtk.Widgetter, title string) (T, bool) {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r, ok := coreglib.BaseObject(c).Cast().(T); ok && r.Title() == title {
			return r, true
		}
		if r, ok := findRow[T](c, title); ok {
			return r, true
		}
	}
	var zero T
	return zero, false
}

// discardChanges are the changes on every page that closing must not lose
// without asking; each runs on the main loop.
func discardChanges(t *testing.T) []struct {
	name   string
	desc   string // the description the channel has (default <b>Welcome</b>)
	change func(e *channelEditor)
} {
	img := testPNG(t)
	return []struct {
		name   string
		desc   string
		change func(e *channelEditor)
	}{
		{"name", "", func(e *channelEditor) { e.name.SetText("Lobby 2") }},
		{"position", "", func(e *channelEditor) { e.position.SetValue(3) }},
		{"maximum users", "", func(e *channelEditor) { e.maxUsers.SetValue(8) }},
		{"password", "", func(e *channelEditor) { e.password.SetText("geheim") }},
		{"description text", "", func(e *channelEditor) { typeAtEnd(e, " neu") }},
		{"description bold", "<p>plain</p>", func(e *channelEditor) {
			b := e.desc.ed.Buffer()
			b.SelectRange(b.StartIter(), b.EndIter())
			e.desc.ed.BoldButton().Emit("clicked")
		}},
		{"description image", "", func(e *channelEditor) {
			b := e.desc.ed.Buffer()
			b.PlaceCursor(b.EndIter())
			if !e.desc.ed.InsertImageAtCursor(img) {
				t.Error("image not inserted")
			}
		}},
		{"description placeholder deleted", `<p>a</p><img src="https://example.org/x.png"/><p>c</p>`, func(e *channelEditor) {
			b := e.desc.ed.Buffer()
			start, _ := b.IterAtLine(1)
			end := start.Copy()
			end.ForwardChar()
			b.BeginUserAction()
			b.DeleteInteractive(start, end, true)
			b.EndUserAction()
		}},
		{"group added", "", func(e *channelEditor) {
			add := titledRow[*adw.EntryRow](e.groupsBox, "New group name")
			add.SetText("helpers")
			add.Emit("apply")
		}},
		{"permissions inherited", "", func(e *channelEditor) {
			titledRow[*adw.SwitchRow](e.permsBox, "Inherit permissions from the parent channel").SetActive(false)
		}},
	}
}

// closeWays are the ways the user closes the channel dialog, with the
// window width each needs.
var closeWays = []struct {
	name  string
	width int
	ready func(x *discardEditor) bool // the way can be taken (its button is on screen)
	close func(x *discardEditor)
}{
	{"Cancel button", 1000,
		func(x *discardEditor) bool { return headerButtonLabelled(x.d, "Cancel") != nil },
		func(x *discardEditor) { headerButtonLabelled(x.d, "Cancel").Emit("clicked") }},
	{"close icon (narrow)", 360,
		func(x *discardEditor) bool { return headerButtonIcon(x.d, "window-close-symbolic") != nil },
		func(x *discardEditor) { headerButtonIcon(x.d, "window-close-symbolic").Emit("clicked") }},
	{"Escape", 1000, func(*discardEditor) bool { return true },
		func(x *discardEditor) { x.d.Close() }}, // what AdwDialog's Escape shortcut does
	{"window closed", 1000, func(*discardEditor) bool { return true },
		func(x *discardEditor) { x.win.Close() }}, // libadwaita hands it to the dialog
}

func headerButtonLabelled(d *adw.Dialog, label string) *gtk.Button {
	for _, b := range headerButtons(d) {
		if b.Label() == label {
			return b
		}
	}
	return nil
}

func headerButtonIcon(d *adw.Dialog, icon string) *gtk.Button {
	for _, b := range headerButtons(d) {
		if b.IconName() == icon {
			return b
		}
	}
	return nil
}

// Every way of closing asks before a change on any page is lost: the
// question appears, the dialog (and its window) stay, nothing is sent.
func TestGTKClosingWithChangesAsks(t *testing.T) {
	needGTK(t)
	for _, way := range closeWays {
		for _, c := range discardChanges(t) {
			t.Run(way.name+"/"+c.name, func(t *testing.T) {
				x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: descOr(c.desc)}, way.width)
				waitFor(t, "the way to close", func() bool { return way.ready(x) })
				onMain(func() {
					c.change(x.e)
					way.close(x)
				})
				if x.question() == nil {
					t.Fatal("closed without asking")
				}
				onMain(func() {
					if x.d.Parent() == nil {
						t.Error("the dialog closed behind the question")
					}
					if !x.win.IsVisible() {
						t.Error("the window closed")
					}
				})
				if edits, saves := x.sent(); len(edits) != 0 || len(saves) != 0 {
					t.Errorf("sent %d edits, %d ACL writes while asking", len(edits), len(saves))
				}
			})
		}
	}
}

func descOr(desc string) string {
	if desc == "" {
		return "<b>Welcome</b>"
	}
	return desc
}

// The question: Save Changes?, with Continue Editing (default, also
// Escape; not "Cancel", which the header's button already says), Discard
// (destructive) and Save (suggested).
func TestGTKClosingQuestion(t *testing.T) {
	needGTK(t)
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, 1000)
	onMain(func() {
		x.e.name.SetText("Lobby 2")
		x.d.Close()
	})
	q := x.question()
	if q == nil {
		t.Fatal("no question")
	}
	onMain(func() {
		if q.Heading() != "Save Changes?" || q.Body() != "Changes to this channel that are not saved will be lost." {
			t.Errorf("heading %q, body %q", q.Heading(), q.Body())
		}
		for id, label := range map[string]string{"cancel": "_Continue Editing", "discard": "_Discard", "save": "_Save"} {
			if got := q.ResponseLabel(id); got != label {
				t.Errorf("response %s: %q, want %q", id, got, label)
			}
		}
		if q.DefaultResponse() != "cancel" || q.CloseResponse() != "cancel" {
			t.Errorf("default %q, close %q; want cancel for both", q.DefaultResponse(), q.CloseResponse())
		}
		if q.ResponseAppearance("discard") != adw.ResponseDestructive || q.ResponseAppearance("save") != adw.ResponseSuggested {
			t.Error("Discard is not destructive or Save not suggested")
		}
		// Closing again while it is open adds no second question.
		x.d.Close()
		if n := x.win.Dialogs().NItems(); n != 2 {
			t.Errorf("%d dialogs open after closing again, want 2 (dialog and question)", n)
		}
	})
}

// Discard closes the dialog and sends nothing.
func TestGTKClosingDiscardSendsNothing(t *testing.T) {
	needGTK(t)
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, 1000)
	onMain(func() {
		x.e.name.SetText("Lobby 2")
		typeAtEnd(x.e, " neu")
		x.d.Close()
	})
	q := x.question()
	if q == nil {
		t.Fatal("no question")
	}
	onMain(func() { clickResponse(t, q, "_Discard") })
	waitFor(t, "the dialog to close", func() bool { return x.d.Parent() == nil })
	if edits, saves := x.sent(); len(edits) != 0 || len(saves) != 0 {
		t.Errorf("sent %d edits, %d ACL writes after Discard", len(edits), len(saves))
	}
}

// Continue Editing (and Escape on the question) keeps the dialog with every input;
// closing again asks again.
func TestGTKClosingCancelKeepsTheInput(t *testing.T) {
	needGTK(t)
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, 1000)
	var typed string
	onMain(func() {
		x.e.name.SetText("Lobby 2")
		typeAtEnd(x.e, " neu")
		typed = x.e.desc.HTML()
		x.d.Close()
	})
	q := x.question()
	if q == nil {
		t.Fatal("no question")
	}
	onMain(func() { q.Close() }) // what Escape does
	waitFor(t, "the question to close", func() bool { return q.Parent() == nil })
	onMain(func() {
		if x.d.Parent() == nil {
			t.Fatal("the dialog closed")
		}
		if x.e.name.Text() != "Lobby 2" || x.e.desc.HTML() != typed || !x.e.desc.Changed() {
			t.Errorf("input changed: name %q, description %q", x.e.name.Text(), x.e.desc.HTML())
		}
		headerButtonLabelled(x.d, "Cancel").Emit("clicked")
	})
	if x.question() == nil {
		t.Error("closing again did not ask again")
	}
	if edits, saves := x.sent(); len(edits) != 0 || len(saves) != 0 {
		t.Errorf("sent %d edits, %d ACL writes", len(edits), len(saves))
	}
}

// Save saves as the Save button does (here with the check of the ACL
// before writing it) and closes.
func TestGTKClosingSaveSaves(t *testing.T) {
	needGTK(t)
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, 1000)
	onMain(func() {
		x.e.name.SetText("Lobby 2")
		titledRow[*adw.SwitchRow](x.e.permsBox, "Inherit permissions from the parent channel").SetActive(false)
		x.d.Close()
	})
	q := x.question()
	if q == nil {
		t.Fatal("no question")
	}
	onMain(func() { clickResponse(t, q, "_Save") })
	waitFor(t, "the dialog to close", func() bool { return x.d.Parent() == nil })
	edits, saves := x.sent()
	if len(edits) != 1 || edits[0].Name == nil || *edits[0].Name != "Lobby 2" || len(saves) != 1 || saves[0].Inherits {
		t.Errorf("sent edits %+v, ACL writes %+v; want the new name and the ACL without inheriting", edits, saves)
	}
}

// Save that cannot save (empty name) keeps the dialog open and sends
// nothing.
func TestGTKClosingSaveThatFailsStays(t *testing.T) {
	needGTK(t)
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, 1000)
	onMain(func() {
		x.e.name.SetText("")
		x.d.Close()
	})
	q := x.question()
	if q == nil {
		t.Fatal("no question")
	}
	onMain(func() { clickResponse(t, q, "_Save") })
	onMain(func() {
		if x.d.Parent() == nil {
			t.Fatal("the dialog closed")
		}
		if !x.e.name.HasCSSClass("error") {
			t.Error("the empty name is not marked")
		}
	})
	if edits, saves := x.sent(); len(edits) != 0 || len(saves) != 0 {
		t.Errorf("sent %d edits, %d ACL writes", len(edits), len(saves))
	}
}

// Without a change every way closes at once, with no question: also with
// a description written in another form than Murmel writes, a maximum
// the fields cannot show, and changes taken back.
func TestGTKClosingUnchangedAsksNothing(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name   string
		info   bus.ChannelInfo
		change func(e *channelEditor)
	}{
		{"nothing", bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, func(*channelEditor) {}},
		{"other client's description", bus.ChannelInfo{Name: "Lobby", Description: "<strong>Welcome</strong><br/>"}, func(*channelEditor) {}},
		{"maximum beyond the field", bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>", MaxUsers: 20000}, func(*channelEditor) {}},
		{"images Murmel does not show", bus.ChannelInfo{Name: "Lobby", Description: foreignImages}, func(*channelEditor) {}},
		{"Qt rich text document", bus.ChannelInfo{Name: "Lobby", Description: qtDocument}, func(*channelEditor) {}},
		{"empty lines as Murmel 0.8.0 wrote them", bus.ChannelInfo{Name: "Lobby", Description: oldEmptyLines}, func(*channelEditor) {}},
		{"empty lines of the official client", bus.ChannelInfo{Name: "Lobby", Description: officialEmptyLines}, func(*channelEditor) {}},
		{"changes taken back", bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, func(e *channelEditor) {
			e.name.SetText("Lobby 2")
			e.name.SetText("Lobby")
			typeAtEnd(e, " neu")
			e.desc.ed.Undo()
		}},
	} {
		for _, way := range closeWays {
			t.Run(c.name+"/"+way.name, func(t *testing.T) {
				x := openDiscardEditor(t, c.info, way.width)
				waitFor(t, "the way to close", func() bool { return way.ready(x) })
				onMain(func() {
					c.change(x.e)
					way.close(x)
				})
				waitFor(t, "the dialog to close", func() bool { return x.d.Parent() == nil })
				if x.question() != nil {
					t.Error("asked without a change")
				}
				if edits, saves := x.sent(); len(edits) != 0 || len(saves) != 0 {
					t.Errorf("sent %d edits, %d ACL writes", len(edits), len(saves))
				}
			})
		}
	}
}

// Closing through the question (Discard) frees the editor, its dialog and
// the question as closing without changes does; the guard the window
// asks holds none of them.
func TestGTKChannelEditorClosedByDiscardIsFreed(t *testing.T) {
	needGTK(t)
	win := testWindow(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	var w leakWatch
	for range cycles {
		var q *adw.AlertDialog
		onMain(func() {
			e, dialog := newChannelEditor(b, bus.ChannelInfo{ID: 1, Name: "Lobby", Description: "<b>Hi</b>"}, "")
			watchStruct(&w, e)
			w.object(dialog)
			dialog.Present(win)
			e.name.SetText("Lobby 2")
			dialog.Close()
			q = e.discard
		})
		if q == nil {
			t.Fatal("no question")
		}
		onMain(func() {
			w.object(q)
			clickResponse(t, q, "_Discard")
		})
		q = nil
	}
	w.check(t, "channel editor closed by Discard")
}

// clickResponse clicks the response button labelled label in q, as the
// user does (emitting "response" alone would leave q open).
func clickResponse(t *testing.T, q *adw.AlertDialog, label string) {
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
	b := find(q)
	if b == nil {
		t.Errorf("no button %q in the question", label) // on the main loop: no Fatal
		return
	}
	b.Emit("clicked")
}

// The window learns once how the question ended, through closeguard:
// closed after Discard or a save, open after Cancel, a save that cannot
// save, or Keep Editing / Reload when the permissions were changed
// elsewhere. Afterwards it learns nothing more: a later Save in the
// dialog does not finish what the window was waiting for (quitting).
func TestGTKSettleReportsTheOutcome(t *testing.T) {
	needGTK(t)
	changedElsewhere := discardACL
	changedElsewhere.Rules = []bus.ACLRuleInfo{ownRule, denySubs}
	for _, c := range []struct {
		name      string
		elsewhere bool     // the server's ACL changed since the dialog opened
		emptyName bool     // the name is emptied (saving cannot save)
		answers   []string // the buttons clicked, in the questions as they come
		closed    bool
	}{
		{"Continue Editing", false, false, []string{"_Continue Editing"}, false},
		{"Discard", false, false, []string{"_Discard"}, true},
		{"Save", false, false, []string{"_Save"}, true},
		{"Save without a name", false, true, []string{"_Save"}, false},
		{"Save, Keep Editing", true, false, []string{"_Save", "_Keep Editing"}, false},
		{"Save, Reload", true, false, []string{"_Save", "_Reload"}, false},
		{"Save, Save Anyway", true, false, []string{"_Save", "_Save Anyway"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: "<b>Welcome</b>"}, 1000)
			if c.elsewhere {
				x.mu.Lock()
				x.server = changedElsewhere
				x.mu.Unlock()
			}
			var results []bool
			onMain(func() {
				titledRow[*adw.SwitchRow](x.e.permsBox, "Inherit permissions from the parent channel").SetActive(false)
				if c.emptyName {
					x.e.name.SetText("")
				}
				closeguard.Settle(x.d, func(closed bool) { results = append(results, closed) })
			})
			for i, label := range c.answers {
				var q *adw.AlertDialog
				waitFor(t, "question "+label, func() bool {
					q = x.e.discard
					if i > 0 {
						q = x.e.conflict
					}
					return q != nil && q.Parent() != nil
				})
				if i == 0 {
					// Closing the dialog again meanwhile (as Escape would, were
					// the question not in front) keeps whoever waits.
					onMain(func() { x.d.Close() })
				}
				onMain(func() { clickResponse(t, q, label) })
			}
			waitFor(t, "the outcome", func() bool { return len(results) > 0 })
			if results[0] != c.closed {
				t.Errorf("outcome closed=%v, want %v", results[0], c.closed)
			}
			if c.closed {
				waitFor(t, "the dialog to close", func() bool { return x.d.Parent() == nil })
			} else if !x.open() {
				t.Error("the dialog closed")
			}
			if !c.closed {
				// A later save in the dialog itself.
				waitFor(t, "the questions to close", func() bool {
					return (x.e.discard == nil || x.e.discard.Parent() == nil) && (x.e.conflict == nil || x.e.conflict.Parent() == nil)
				})
				x.mu.Lock()
				x.server = discardACL
				x.mu.Unlock()
				onMain(func() {
					x.e.name.SetText("Lobby 2")
					x.e.saveBtn.Emit("clicked")
				})
				waitFor(t, "the dialog to close after saving", func() bool { return x.d.Parent() == nil })
			}
			onMain(func() {})
			if len(results) != 1 {
				t.Errorf("told %d times (%v), want once", len(results), results)
			}
		})
	}
}

// foreignImages has images Murmel shows as placeholders (B148): one on the
// web and one in a format it does not decode, each with attributes.
const foreignImages = `<p>Regeln</p><img src="https://example.org/karte.png" alt="Karte" width="100" height="40"/>` +
	`<img src="data:image/webp;base64,UklGRhIAAABXRUJQVlA4" alt="Logo" class="logo"/><p>Ende</p>`

// qtDocument is a description as Qt's rich text writes it
// (QTextDocument::toHtml), as clients built on Qt may send it.
const qtDocument = `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.0//EN" "http://www.w3.org/TR/REC-html40/strict.dtd">
<html><head><meta name="qrichtext" content="1" /><style type="text/css">
p, li { white-space: pre-wrap; }
</style></head><body style=" font-family:'Sans Serif'; font-size:9pt; font-weight:400; font-style:normal;">
<p style=" margin-top:0px; margin-bottom:0px; margin-left:0px; margin-right:0px; -qt-block-indent:0; text-indent:0px;">Willkommen im <span style=" font-weight:600;">Kanal</span></p></body></html>`

// The same description with empty lines as Murmel 0.8.0 saved it and as
// the official client does.
const (
	oldEmptyLines      = "<p>Rules</p><br/><p>Be kind</p><br/><ul><li>one</li></ul><br/><p>End</p>"
	officialEmptyLines = "Rules\n" + `<p style="-qt-paragraph-type:empty"><br/></p>` + "\n<p>Be kind</p>\n<p><br/></p>\n" +
		`<ul style="margin-top: 0px; -qt-list-indent: 1;"><li style=" margin-top:12px;">one</li></ul>` +
		"\n" + `<p style="margin-bottom:12px; margin-top:12px"><br/></p>` + "\n<p>End</p>"
)

// A description in another form than Murmel writes is not sent when the
// other changes are discarded, nor when they are saved: only the changed
// name goes out.
func TestGTKForeignDescriptionStaysUnsent(t *testing.T) {
	needGTK(t)
	for _, c := range []struct{ name, desc string }{
		{"images Murmel does not show", foreignImages},
		{"Qt rich text document", qtDocument},
		{"empty lines as Murmel 0.8.0 wrote them", oldEmptyLines},
		{"empty lines of the official client", officialEmptyLines},
	} {
		for _, answer := range []string{"_Discard", "_Save"} {
			t.Run(c.name+"/"+answer, func(t *testing.T) {
				x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: c.desc}, 1000)
				onMain(func() {
					x.e.name.SetText("Lobby 2")
					x.d.Close()
				})
				q := x.question()
				if q == nil {
					t.Fatal("no question")
				}
				onMain(func() { clickResponse(t, q, answer) })
				waitFor(t, "the dialog to close", func() bool { return x.d.Parent() == nil })
				edits, saves := x.sent()
				if len(saves) != 0 {
					t.Errorf("sent %d ACL writes", len(saves))
				}
				switch {
				case answer == "_Discard" && len(edits) != 0:
					t.Errorf("Discard sent %+v", edits)
				case answer == "_Save" && (len(edits) != 1 || edits[0].Description != nil):
					t.Errorf("Save sent %+v; want the name only, no description", edits)
				}
			})
		}
	}
}

// Changing a word of a description keeps its empty lines, also those
// another client wrote. Those away from the change stay as they were
// written; a line break next to it becomes a paragraph.
func TestGTKEmptyLinesSurviveSaving(t *testing.T) {
	needGTK(t)
	const shown = "<p>Rules</p><p><br/></p><p>Be kind</p><p><br/></p><ul><li>one</li></ul><p><br/></p><p>End new</p>"
	for _, c := range []struct{ name, desc, want string }{
		{"Murmel 0.8.0", oldEmptyLines, "<p>Rules</p><br/><p>Be kind</p><br/><ul><li>one</li></ul><p><br/></p><p>End new</p>"},
		{"official client", officialEmptyLines, strings.TrimSuffix(officialEmptyLines, "\n<p>End</p>") + "<p>End new</p>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: c.desc}, 1000)
			onMain(func() {
				typeAtEnd(x.e, " new")
				x.e.saveBtn.Emit("clicked")
			})
			waitFor(t, "the dialog to close after saving", func() bool { return x.d.Parent() == nil })
			edits, _ := x.sent()
			if len(edits) != 1 || edits[0].Description == nil {
				t.Fatalf("sent %+v, want one description", edits)
			}
			got := *edits[0].Description
			if got != c.want {
				t.Errorf("saved\n%s\nwant\n%s", got, c.want)
			}
			if got := richedit.HTML(richedit.Parse(got)); got != shown {
				t.Errorf("shows\n%s\nwant\n%s", got, shown)
			}
		})
	}
}
