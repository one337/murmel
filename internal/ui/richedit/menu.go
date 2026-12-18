package richedit

import (
	"context"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/rowmenu"
	"github.com/one337/murmel/internal/ui/weakref"
)

// menuGroup is the prefix of the context menu's actions on the view.
const menuGroup = "richedit"

// menuAction is one entry of the editor's context menu: what it does and
// when it is available.
type menuAction struct {
	name    string
	enabled func(e *Editor) bool
	run     func(e *Editor)
}

// menuActions are the context menu's actions. The text commands go to the
// view's own keybinding signals, so they behave as GTK's menu entries do;
// undo and redo use the editor's history.
var menuActions = []menuAction{
	{"cut", func(e *Editor) bool { return e.editable() && e.buffer.HasSelection() },
		func(e *Editor) { e.view.Emit("cut-clipboard") }},
	{"copy", func(e *Editor) bool { return e.buffer.HasSelection() },
		func(e *Editor) { e.view.Emit("copy-clipboard") }},
	{"paste", func(e *Editor) bool {
		return canPaste(e) || e.editable() && e.pastes != nil && e.pastes(e.view.Clipboard().Formats())
	},
		func(e *Editor) { e.view.Emit("paste-clipboard") }},
	{"paste-plain", canPaste, func(e *Editor) { e.pastePlain() }},
	{"delete", func(e *Editor) bool { return e.editable() && e.buffer.HasSelection() },
		func(e *Editor) { e.buffer.DeleteSelection(true, e.editable()) }},
	{"select-all", func(e *Editor) bool { return e.buffer.CharCount() > 0 },
		func(e *Editor) { e.view.Emit("select-all", true) }},
	{"insert-emoji", func(e *Editor) bool { return e.editable() },
		func(e *Editor) { e.view.Emit("insert-emoji") }},
	{"undo", func(e *Editor) bool { return e.editable() && e.CanUndo() }, func(e *Editor) { e.Undo() }},
	{"redo", func(e *Editor) bool { return e.editable() && e.CanRedo() }, func(e *Editor) { e.Redo() }},
	// Only one of inserting and editing a link shows (hidden-when in
	// menuModel): on a link the menu edits it.
	{"insert-link", func(e *Editor) bool { return e.formats() && !e.onLink() }, func(e *Editor) { e.openLinkDialog() }},
	{"edit-link", func(e *Editor) bool { return e.formats() && e.onLink() }, func(e *Editor) { e.openLinkDialog() }},
	{"remove-link", func(e *Editor) bool { return e.editable() && e.onLink() }, func(e *Editor) { e.RemoveLink() }},
}

// lineActions are the menu's entries with a check mark: whether the lines
// at the cursor are headings or list items.
var lineActions = []struct {
	name   string
	tag    func(e *Editor) *gtk.TextTag
	toggle func(e *Editor)
}{
	{"heading", func(e *Editor) *gtk.TextTag { return e.heading }, (*Editor).ToggleHeading},
	{"list", func(e *Editor) *gtk.TextTag { return e.item }, (*Editor).ToggleList},
}

func (e *Editor) editable() bool { return e.view.Editable() }

// canPaste reports whether the clipboard has text to paste.
func canPaste(e *Editor) bool {
	return e.editable() && e.view.Clipboard().Formats().ContainGType(coreglib.TypeString)
}

// pastePlain puts the clipboard's text at the cursor, in place of the
// selection, without bold, italic or links: as one step in the history.
func (e *Editor) pastePlain() {
	if !e.editable() {
		return
	}
	ws := e.self
	clip := e.view.Clipboard()
	clip.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
		text, err := clip.ReadTextFinish(res)
		if e := ws.Value(); e != nil && err == nil && text != "" && e.editable() {
			e.insertPlain(text)
		}
	})
}

func (e *Editor) insertPlain(text string) {
	e.buffer.BeginUserAction()
	e.typing.bold, e.typing.italic = false, false
	e.buffer.DeleteSelection(true, true)
	from := e.buffer.IterAtMark(e.buffer.GetInsert()).Offset()
	e.buffer.InsertInteractiveAtCursor(text, true)
	to := e.buffer.IterAtMark(e.buffer.GetInsert()).Offset()
	e.removeLinks(e.buffer.IterAtOffset(from), e.buffer.IterAtOffset(to))
	e.buffer.EndUserAction()
	e.syncButtons()
	e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
}

// installMenu adds the context menu's actions to the view and opens the
// menu where GTK opens its own (rowmenu.AttachText).
func (e *Editor) installMenu() {
	ws := e.self
	group := gio.NewSimpleActionGroup()
	e.menuActions = map[string]*gio.SimpleAction{}
	for _, a := range menuActions {
		act := gio.NewSimpleAction(a.name, nil)
		run := a.run
		act.ConnectActivate(func(*glib.Variant) {
			if e := ws.Value(); e != nil {
				run(e)
			}
		})
		group.AddAction(act)
		e.menuActions[a.name] = act
	}
	for _, a := range lineActions {
		act := gio.NewSimpleActionStateful(a.name, nil, glib.NewVariantBoolean(false))
		toggle := a.toggle
		act.ConnectActivate(func(*glib.Variant) {
			if e := ws.Value(); e != nil && e.formats() {
				toggle(e)
			}
		})
		group.AddAction(act)
		e.menuActions[a.name] = act
	}
	e.view.InsertActionGroup(menuGroup, group)
	// The menu is built and attached when the view is realized, not when
	// it opens: GTK adds a menu's section separators from an idle, and a
	// popover opened at once keeps the size it had without them (the last
	// entry cut off). With the menu attached beforehand they are there.
	e.view.ConnectRealize(func() {
		if e := ws.Value(); e != nil {
			e.attachMenu()
		}
	})
	rowmenu.AttachText(e.view, func(at gdk.Rectangle, pointer bool) {
		if e := ws.Value(); e != nil {
			e.openMenu(at, pointer)
		}
	})
}

// menuModel is the context menu: the text commands of GTK's own menu and
// pasting without formatting, then undo and redo; each entry with its
// shortcut.
func menuModel() *gio.Menu {
	item := func(label, action, accel string) *gio.MenuItem {
		it := gio.NewMenuItem(label, menuGroup+"."+action)
		it.SetAttributeValue("accel", glib.NewVariantString(accel))
		return it
	}
	section := func(items ...*gio.MenuItem) *gio.Menu {
		m := gio.NewMenu()
		for _, it := range items {
			m.AppendItem(it)
		}
		return m
	}
	model := gio.NewMenu()
	model.AppendSection("", section(
		item(i18n.Tr("Cut"), "cut", "<Control>x"),
		item(i18n.Tr("Copy"), "copy", "<Control>c"),
		item(i18n.Tr("Paste"), "paste", "<Control>v"),
		item(i18n.Tr("Paste Without Formatting"), "paste-plain", "<Shift><Control>v"),
		item(i18n.Tr("Delete"), "delete", "Delete"),
	))
	model.AppendSection("", section(
		item(i18n.Tr("Select All"), "select-all", "<Control>a"),
		item(i18n.Tr("Insert Emoji"), "insert-emoji", "<Control>period"),
	))
	model.AppendSection("", section(
		item(i18n.Tr("Undo"), "undo", "<Control>z"),
		item(i18n.Tr("Redo"), "redo", "<Shift><Control>z"),
	))
	// One model for every place: entries that do not apply hide. A menu
	// whose model changes between openings would keep the size it first
	// had in an Adwaita window.
	hidden := func(it *gio.MenuItem) *gio.MenuItem {
		it.SetAttributeValue("hidden-when", glib.NewVariantString("action-disabled"))
		return it
	}
	model.AppendSection("", section(
		hidden(item(i18n.Tr("Insert Link…"), "insert-link", "<Control>k")),
		hidden(item(i18n.Tr("Edit Link…"), "edit-link", "<Control>k")),
		hidden(gio.NewMenuItem(i18n.Tr("Remove Link"), menuGroup+".remove-link")),
		item(i18n.Tr("Heading"), "heading", "<Shift><Control>h"),
		item(i18n.Tr("Bullet List"), "list", "<Shift><Control>l"),
	))
	return model
}

// syncMenu sets the menu's entries for the cursor and the selection.
func (e *Editor) syncMenu() {
	for _, a := range menuActions {
		e.menuActions[a.name].SetEnabled(a.enabled(e))
	}
	for _, a := range lineActions {
		act := e.menuActions[a.name]
		act.SetEnabled(e.formats())
		act.SetState(glib.NewVariantBoolean(e.allLines(a.tag(e))))
	}
}

// openMenu opens the context menu pointing at at. Opened by the pointer
// outside the selection, the menu first moves the cursor there, as GTK's
// menu does, so that pasting goes where the click was.
func (e *Editor) openMenu(at gdk.Rectangle, pointer bool) {
	if e.menu == nil {
		return // not realized: nothing to open a menu on
	}
	if pointer {
		bx, by := e.view.WindowToBufferCoords(gtk.TextWindowWidget, at.X(), at.Y())
		if it, ok := e.view.IterAtLocation(bx, by); ok {
			start, end, sel := e.buffer.SelectionBounds()
			if !sel || it.Compare(start) < 0 || it.Compare(end) > 0 {
				e.buffer.PlaceCursor(it)
			}
		}
	}
	e.syncMenu()
	e.menu.SetPointingTo(&at)
	e.menu.Popup()
}

// attachMenu builds the context menu and attaches it to the view, where it
// stays until the view is unrealized. It leaves the view then whether or
// not the editor still exists: GTK never finishes freeing a text view with
// a child it did not add itself.
func (e *Editor) attachMenu() {
	if e.menu != nil {
		return
	}
	pm := gtk.NewPopoverMenuFromModel(menuModel())
	pm.SetHasArrow(false)
	pm.SetHAlign(gtk.AlignStart)
	pm.SetPosition(gtk.PosBottom)
	pm.SetParent(e.view)
	e.menu = pm

	ws, menu, view := e.self, weakref.New(pm), weakref.New(e.view)
	var unrealized coreglib.SignalHandle
	unrealized = e.view.ConnectUnrealize(func() {
		menu.Do(func(m *gtk.PopoverMenu) {
			m.Popdown()
			m.Unparent()
		})
		if e := ws.Value(); e != nil {
			e.menu = nil
		}
		view.Do(func(v *gtk.TextView) { v.HandlerDisconnect(unrealized) })
	})
}
