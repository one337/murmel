package richedit

import (
	"context"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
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
func menuActions() []menuAction {
	return []menuAction{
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
		{"undo", func(e *Editor) bool { return e.editable() && e.root().CanUndo() }, func(e *Editor) { e.root().Undo() }},
		{"redo", func(e *Editor) bool { return e.editable() && e.root().CanRedo() }, func(e *Editor) { e.root().Redo() }},
		// Only one of inserting and editing a link shows (hidden-when in
		// menuModel): on a link the menu edits it.
		{"insert-link", func(e *Editor) bool { return e.formats() && !e.onLink() }, func(e *Editor) { e.openLinkDialog() }},
		{"edit-link", func(e *Editor) bool { return e.formats() && e.onLink() }, func(e *Editor) { e.openLinkDialog() }},
		{"remove-link", func(e *Editor) bool { return e.editable() && e.onLink() }, func(e *Editor) { e.RemoveLink() }},
		{"indent", func(e *Editor) bool { return e.canMove(1) }, func(e *Editor) { e.MoveItems(1) }},
		{"outdent", func(e *Editor) bool { return e.canMove(-1) }, func(e *Editor) { e.MoveItems(-1) }},
		{"remove-format", (*Editor).canRemoveFormat, (*Editor).RemoveFormat},
		{"insert-table", func(e *Editor) bool { return e.formats() }, func(e *Editor) { e.InsertTable() }},
		{"insert-image", func(e *Editor) bool {
			im := e.root().image
			return e.editable() && im.insert != nil && im.available()
		}, func(e *Editor) { e.root().image.insert() }},
	}
}

// checkActions are the menu's entries with a check mark: how the text at
// the cursor looks and whether its lines are headings or list items.
var checkActions = []struct {
	name   string
	on     func(e *Editor) bool
	toggle func(e *Editor)
}{
	{"bold", styleOn(0), switchStyle(0)},
	{"italic", styleOn(1), switchStyle(1)},
	{"underline", styleOn(2), switchStyle(2)},
	{"heading", (*Editor).allHeadings, (*Editor).ToggleHeading},
	{"list", func(e *Editor) bool { return e.allItems(false) }, (*Editor).ToggleList},
	{"numbers", func(e *Editor) bool { return e.allItems(true) }, (*Editor).ToggleNumbers},
}

func styleOn(n int) func(e *Editor) bool {
	return func(e *Editor) bool { return e.styles[n].btn.Active() }
}

func switchStyle(n int) func(e *Editor) { return func(e *Editor) { e.switchStyle(n) } }

// imageEntry is the menu's entry for an image, which the owner inserts.
type imageEntry struct {
	label     string
	available func() bool
	insert    func()
}

// SetImageEntry adds label to what the context menu can insert, shown while
// available reports true: insert asks for an image and puts it where the
// owner has its images. It must be called before the view is shown.
func (e *Editor) SetImageEntry(label string, available func() bool, insert func()) {
	e.image = imageEntry{label, available, insert}
}

func (e *Editor) editable() bool { return e.view.Editable() }

// canPaste reports whether the clipboard has text to paste.
func canPaste(e *Editor) bool {
	return e.editable() && e.view.Clipboard().Formats().ContainGType(coreglib.TypeString)
}

// pastePlain puts the clipboard's text at the cursor, in place of the
// selection, without formatting or links: as one step in the history.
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
	e.buffer.DeleteSelection(true, true)
	e.typing, e.replaced = Format{}, nil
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
	for _, a := range menuActions() {
		act := gio.NewSimpleAction(a.name, nil)
		run := a.run
		act.ConnectActivate(func(*glib.Variant) {
			if e := ws.Value(); e != nil {
				run(e.active())
			}
		})
		group.AddAction(act)
		e.menuActions[a.name] = act
	}
	for _, a := range checkActions {
		act := gio.NewSimpleActionStateful(a.name, nil, glib.NewVariantBoolean(false))
		toggle := a.toggle
		act.ConnectActivate(func(*glib.Variant) {
			if e := ws.Value(); e != nil && e.formats() {
				toggle(e.active())
			}
		})
		group.AddAction(act)
		e.menuActions[a.name] = act
	}
	for _, a := range tableActions() {
		act := gio.NewSimpleAction(a.name, nil)
		run := a.run
		act.ConnectActivate(func(*glib.Variant) {
			if e := ws.Value(); e != nil && e.cell != nil {
				run(e, e.cell.table, e.cell.table.shape.Cells[e.cell.at])
			}
		})
		group.AddAction(act)
	}
	e.view.InsertActionGroup(menuGroup, group)
	e.actions = group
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

// menuModel is the context menu, each entry with its shortcut: on a link
// first what changes it, then the text commands of GTK's own menu and
// pasting without formatting, undo and redo, and submenus with the formats
// and with what can be inserted. image is the entry that asks for an image
// (SetImageEntry). In a table cell the menu has the table's own entries.
func menuModel(inCell bool, image string) *gio.Menu {
	plain := func(label, action string) *gio.MenuItem { return gio.NewMenuItem(label, menuGroup+"."+action) }
	item := func(label, action, accel string) *gio.MenuItem {
		it := plain(label, action)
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
	// One model for every place: entries that do not apply hide.
	hidden := func(it *gio.MenuItem) *gio.MenuItem {
		it.SetAttributeValue("hidden-when", glib.NewVariantString("action-disabled"))
		return it
	}

	format := gio.NewMenu()
	format.AppendSection("", section(
		item(i18n.Tr("Bold"), "bold", "<Control>b"),
		item(i18n.Tr("Italic"), "italic", "<Control>i"),
		item(i18n.Tr("Underline"), "underline", "<Control>u"),
	))
	format.AppendSection("", section(
		item(i18n.Tr("Heading"), "heading", "<Shift><Control>h"),
		item(i18n.Tr("Bullet List"), "list", "<Shift><Control>l"),
		item(i18n.Tr("Numbered List"), "numbers", "<Shift><Control>n"),
		hidden(item(i18n.Tr("Indent"), "indent", "Tab")),
		hidden(item(i18n.Tr("Outdent"), "outdent", "<Shift>Tab")),
	))
	format.AppendSection("", section(
		item(i18n.Tr("Remove Formatting"), "remove-format", "<Control>m"),
	))

	insert := section(
		// TRANSLATORS: Entry of the submenu "Insert".
		item(i18n.Tr("Emoji"), "insert-emoji", "<Control>period"),
		// TRANSLATORS: Entry of the submenu "Insert"; a dialog asks for the address.
		hidden(item(i18n.Tr("Link…"), "insert-link", "<Control>k")),
	)
	if !inCell {
		insert.AppendItem(item(i18n.Tr("Table"), "insert-table", "<Shift><Control>t"))
	}
	insert.AppendItem(hidden(plain(image, "insert-image")))

	model := gio.NewMenu()
	model.AppendSection("", section(
		hidden(item(i18n.Tr("Edit Link…"), "edit-link", "<Control>k")),
		hidden(plain(i18n.Tr("Remove Link"), "remove-link")),
	))
	model.AppendSection("", section(
		item(i18n.Tr("Cut"), "cut", "<Control>x"),
		item(i18n.Tr("Copy"), "copy", "<Control>c"),
		item(i18n.Tr("Paste"), "paste", "<Control>v"),
		item(i18n.Tr("Paste Without Formatting"), "paste-plain", "<Shift><Control>v"),
		item(i18n.Tr("Delete"), "delete", "Delete"),
	))
	model.AppendSection("", section(
		item(i18n.Tr("Select All"), "select-all", "<Control>a"),
	))
	model.AppendSection("", section(
		item(i18n.Tr("Undo"), "undo", "<Control>z"),
		item(i18n.Tr("Redo"), "redo", "<Shift><Control>z"),
	))
	more := section(
		// TRANSLATORS: Submenu of a text's context menu: bold, heading, lists and so on.
		gio.NewMenuItemSubmenu(i18n.Tr("Format"), format),
		// TRANSLATORS: Submenu of a text's context menu: what can be put into the text (emoji, link, table, image).
		gio.NewMenuItemSubmenu(i18n.Tr("Insert"), insert),
	)
	model.AppendSection("", more)
	if !inCell {
		return model
	}
	table := gio.NewMenu()
	table.AppendSection("", section(
		plain(i18n.Tr("Insert Row Above"), "row-above"),
		plain(i18n.Tr("Insert Row Below"), "row-below"),
		plain(i18n.Tr("Insert Column Before"), "column-before"),
		plain(i18n.Tr("Insert Column After"), "column-after"),
	))
	table.AppendSection("", section(
		plain(i18n.Tr("Delete Row"), "delete-row"),
		plain(i18n.Tr("Delete Column"), "delete-column"),
		plain(i18n.Tr("Delete Table"), "delete-table"),
	))
	// TRANSLATORS: Submenu of the context menu in a table (its rows and
	// columns), and the entry of the submenu "Insert" for a new one.
	more.AppendItem(gio.NewMenuItemSubmenu(i18n.Tr("Table"), table))
	return model
}

// syncMenu sets the menu's entries for the cursor and the selection.
func (e *Editor) syncMenu() {
	in := e.active()
	for _, a := range menuActions() {
		e.menuActions[a.name].SetEnabled(a.enabled(in))
	}
	for _, a := range checkActions {
		act := e.menuActions[a.name]
		act.SetEnabled(e.formats())
		act.SetState(glib.NewVariantBoolean(a.on(in)))
	}
}

// openMenu opens the context menu pointing at at. Opened by the pointer
// outside the selection, the menu first moves the cursor there, as GTK's
// menu does, so that pasting goes where the click was. In a table cell it
// opens the cell and is the menu for that.
func (e *Editor) openMenu(at gdk.Rectangle, pointer bool) {
	if e.menu == nil {
		return // not realized: nothing to open a menu on
	}
	in, menu := e, e.menu
	switch {
	case pointer:
		if ed, opened := e.cellForMenu(at.X(), at.Y()); ed != nil {
			in, menu = ed, e.cellMenu
			if opened {
				e.cursorToPoint(e.view, float64(at.X()), float64(at.Y()))
				break
			}
		} else if e.cell != nil {
			e.view.GrabFocus() // the menu is for the text: this closes the cell
		}
		if p, ok := e.view.ComputePoint(in.view, graphene.NewPointAlloc().Init(float32(at.X()), float32(at.Y()))); ok {
			in.cursorForMenu(int(p.X()), int(p.Y()))
		}
	case e.cellFocused():
		in, menu = e.cell.ed, e.cellMenu
		at = rowmenu.TextCursor(in.view)
		if p, ok := in.view.ComputePoint(e.view, graphene.NewPointAlloc().Init(float32(at.X()), float32(at.Y()))); ok {
			at = gdk.NewRectangle(int(p.X()), int(p.Y()), at.Width(), at.Height())
		}
	}
	e.menuInCell = in != e
	e.syncMenu()
	if p, ok := e.view.ComputePoint(menu.Parent(), graphene.NewPointAlloc().Init(float32(at.X()), float32(at.Y()))); ok {
		at = gdk.NewRectangle(int(p.X()), int(p.Y()), at.Width(), at.Height())
	}
	menu.SetPointingTo(&at)
	menu.Popup()
}

// renewMenu builds a menu that has closed anew, once the chosen entry has
// done its work: a submenu then opens at its title, not at the entry chosen
// last, which may not be offered the next time. It comes before the next
// key or click, so that GTK has added the separators when the menu opens.
func (e *Editor) renewMenu(inCell bool) {
	ws := e.self
	glib.IdleAddPriority(glib.PriorityHigh, func() {
		e := ws.Value()
		if e == nil {
			return
		}
		m := e.menu
		if inCell {
			m = e.cellMenu
		}
		if m != nil && !m.Visible() {
			m.SetMenuModel(menuModel(inCell, e.image.label))
		}
	})
}

// cursorForMenu moves the cursor to the point x, y of the view if that is
// outside the selection.
func (e *Editor) cursorForMenu(x, y int) {
	bx, by := e.view.WindowToBufferCoords(gtk.TextWindowWidget, x, y)
	if it, ok := e.view.IterAtLocation(bx, by); ok {
		start, end, sel := e.buffer.SelectionBounds()
		if !sel || it.Compare(start) < 0 || it.Compare(end) > 0 {
			e.buffer.PlaceCursor(it)
		}
	}
}

// menuParent is what the view's menus are attached to: the nearest widget
// around the view with a layout manager, which gives a popover its new size
// when a submenu opens. A text view would leave it as large as it was
// (gtk_popover_present).
func menuParent(view *gtk.TextView) gtk.Widgetter {
	for w := view.Parent(); w != nil; w = gtk.BaseWidget(w).Parent() {
		if gtk.BaseWidget(w).LayoutManager() != nil {
			return w
		}
	}
	return view
}

// attachMenu builds the context menu, and the one for table cells, and
// attaches them around the view, where they stay until the view is
// unrealized. They leave then whether or not the editor still exists: GTK
// never finishes freeing a widget with a child it did not add itself.
func (e *Editor) attachMenu() {
	if e.menu != nil {
		return
	}
	parent := menuParent(e.view)
	attach := func(inCell bool) *gtk.PopoverMenu {
		pm := gtk.NewPopoverMenuFromModel(menuModel(inCell, e.image.label))
		pm.SetHasArrow(false)
		pm.SetHAlign(gtk.AlignStart)
		pm.SetPosition(gtk.PosBottom)
		pm.InsertActionGroup(menuGroup, e.actions)
		pm.SetParent(parent)
		// GTK would give the focus to the parent, which takes none.
		pm.ConnectClosed(e.on(func(e *Editor) {
			e.view.GrabFocus()
			e.renewMenu(inCell)
		}))
		return pm
	}
	e.menu, e.cellMenu = attach(false), attach(true)
	// From the view the focus goes back into the cell.
	e.cellMenu.ConnectClosed(e.on(func(e *Editor) {
		ws := e.self
		glib.IdleAdd(func() {
			e := ws.Value()
			if e == nil {
				return
			}
			e.menuInCell = false
			if e.cell == nil || e.view.Root() == nil {
				return
			}
			// Unless an entry has taken it elsewhere, e.g. into a dialog.
			if f := e.view.Root().Focus(); f == nil || key(f) == key(e.view) {
				e.Focus()
			}
		})
	}))

	ws, menu, cellMenu, view := e.self, weakref.New(e.menu), weakref.New(e.cellMenu), weakref.New(e.view)
	var unrealized coreglib.SignalHandle
	unrealized = e.view.ConnectUnrealize(func() {
		for _, r := range []weakref.Ref[*gtk.PopoverMenu]{menu, cellMenu} {
			r.Do(func(m *gtk.PopoverMenu) {
				m.Popdown()
				m.Unparent()
			})
		}
		if e := ws.Value(); e != nil {
			e.menu, e.cellMenu = nil, nil
		}
		view.Do(func(v *gtk.TextView) { v.HandlerDisconnect(unrealized) })
	})
}
