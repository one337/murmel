package richedit

import (
	"math"
	"math/bits"
	"strconv"
	"strings"
	"time"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	gioglib "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richtext"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Editor is a text view with the formatting of the document model. The editor that shows it
// places the view, the buttons and the swatch.
// The closures of its widgets and its buffer reach it through a weak
// pointer (see internal/ui/weakref): it lives as long as its owner holds
// it.
type Editor struct {
	self   weak.Pointer[Editor]
	view   *gtk.TextView
	buffer *gtk.TextBuffer

	formatTags
	itemTags
	heading, item, bulletTag *gtk.TextTag
	// levels mark a heading's level when it is not 2 (Line.Level) and give
	// it the size of that level.
	levels   [7]*gtk.TextTag
	links    map[uintptr]string // link tag → href
	linkTags []*gtk.TextTag
	// swatch is an invisible box whose style colour is the link colour
	// (style.css): a text tag cannot use CSS.
	swatch *gtk.Box
	// backdrop tells what the text stands on; swatches holds both.
	backdrop *richtext.Backdrop
	swatches *gtk.Box
	images   map[uintptr]Line // texture or anchor → its image, table or separator line
	imagePx  int
	// placeholders stand in for images Murmel cannot show, and show tables
	// and separator lines; placeholderW is the space they were fitted to.
	placeholders []placeholder
	// saidFixed is the anchor of the table or separator line that screen
	// readers were last told the cursor is at, 0 while it is elsewhere.
	saidFixed    uintptr
	placeholderW int
	// tables are the tables in the text that can be edited; cell is the
	// cell being edited, nil for none (tableedit.go). outer is the editor
	// with the table when this one is the field in a cell.
	tables []*shownTable
	cell   *cellEdit
	outer  weak.Pointer[Editor]
	// scrolling is in how many more frames the text scrolls to the cursor in
	// the open cell.
	scrolling int
	// hist is the undo history; original is the text as loaded, in the
	// form HTML writes it.
	hist     history
	original string
	// src is the HTML the text came from (LoadHTML), nil if there is none
	// to keep.
	src *source
	// originTags mark which line of src text is from (Line.origin): a pair
	// for each binary digit of its number, one for 0 and one for 1. They
	// change nothing on screen, but go along when text is moved. A tag for
	// each line would make long texts slow, and with one for each digit
	// text typed between two lines could get the number of a third.
	originTags [][2]*gtk.TextTag
	// menuActions are the context menu's actions (menu.go); menu is the
	// menu itself while the view is realized, cellMenu the one for table
	// cells. The menus act on the open cell if there is one. menuInCell:
	// cellMenu is open.
	menuActions    map[string]*gio.SimpleAction
	actions        *gio.SimpleActionGroup // the same ones
	menu, cellMenu *gtk.PopoverMenu
	menuInCell     bool
	image          imageEntry // SetImageEntry

	boldBtn, italicBtn *gtk.ToggleButton
	styles             []styleButton // the buttons that switch a formatting
	listBtn            *gtk.MenuButton
	tableBtn           *gtk.Button
	typing             Format // of what is typed next
	// replaced is the format of the selected text just deleted: what is typed
	// in its place gets that. When a key is typed, GTK deletes the selection
	// first, in a user action of its own. Not what is pasted (pasteNext),
	// which has its own.
	replaced  *Format
	pasteNext bool
	pending   struct {
		active    bool
		offset, n int
	}
	// deleting is the deletion under way; listIn: the user action under way
	// may have brought parts of a list in; stepFrom is where a step by one
	// character starts, -1 for none (bullet.go).
	deleting deletion
	listIn   bool
	stepFrom int

	// copied is what the clipboard has from here (clipboard.go).
	copied copied
	// pasteAgain: the paste under way has no table (pastehtml.go).
	pasteAgain bool

	busy    bool // the editor itself is changing the buffer
	changed func()
	// plain: the text takes no formatting (SetFormatting).
	plain bool
	// pastes tells whether the clipboard holds something other than text
	// that the owner takes on a paste (SetPastes).
	pastes func(*gdk.ContentFormats) bool
}

// placeholder is a widget in the text, the width it would like and the
// height it asks for.
type placeholder struct {
	box           weakref.Ref[*gtk.Box]
	width, height int
}

// New returns an empty editor; images in it are at most imagePx wide.
func New(imagePx int) *Editor { return newEditor(imagePx, weak.Pointer[Editor]{}) }

// newEditor returns an editor, for a cell of a table in outer if there is
// one.
func newEditor(imagePx int, outer weak.Pointer[Editor]) *Editor {
	e := &Editor{
		imagePx: imagePx,
		outer:   outer,
		links:   map[uintptr]string{},
		images:  map[uintptr]Line{},

		stepFrom: -1,
	}
	e.self = weak.Make(e)
	ws := e.self
	e.hist.now = time.Now
	e.buffer = gtk.NewTextBuffer(nil)
	// The editor keeps its own history (history.go).
	e.buffer.SetEnableUndo(false)
	e.heading = e.newTag("heading", "weight", 700)
	glib.BaseObject(e.heading).SetObjectProperty("scale", richtext.HeadingSize(2))
	glib.BaseObject(e.heading).SetObjectProperty("pixels-above-lines", 6)
	for l := 1; l <= 6; l++ {
		if l != 2 {
			e.levels[l] = e.newTag("level"+strconv.Itoa(l), "scale", richtext.HeadingSize(l))
		}
	}
	e.item = gtk.NewTextTag("item")
	e.buffer.TagTable().Add(e.item)
	e.newItemTags()
	e.bulletTag = gtk.NewTextTag("bullet")
	e.buffer.TagTable().Add(e.bulletTag)
	e.swatch = gtk.NewBox(gtk.OrientationHorizontal, 0)
	e.swatch.AddCSSClass("link-color-swatch")
	e.backdrop = richtext.NewBackdrop()
	e.swatches = gtk.NewBox(gtk.OrientationHorizontal, 0)
	e.swatches.SetVisible(false)
	e.swatches.Append(e.swatch)
	e.swatches.Append(e.backdrop.Box)
	e.newFormatTags() // after the heading's: the size of a text in it counts

	e.buffer.ConnectInsertText(func(at *gtk.TextIter, text string, _ int) {
		e := ws.Value()
		if e == nil || e.busy {
			return
		}
		e.beforeInsert(at.Offset(), text)
		e.pending.active = true
		e.pending.offset = at.Offset()
		e.pending.n = len([]rune(text))
	})
	e.buffer.ConnectChanged(e.on(func(e *Editor) {
		if !e.pending.active && !e.deleting.active || e.busy {
			e.notify() // else once the text is formatted, see below
		}
	}))
	e.buffer.ConnectDeleteRange(func(start, end *gtk.TextIter) {
		if e := ws.Value(); e != nil && !e.busy {
			e.beforeDelete(start, end)
			e.planDelete(start, end)
			if from, to, ok := e.buffer.SelectionBounds(); ok && e.hist.actions > 0 && !e.pasteNext && from.Equal(start) && to.Equal(end) {
				f, _ := e.formatAt(start)
				e.replaced = &f
			}
		}
	})
	e.buffer.ConnectBeginUserAction(e.on(func(e *Editor) { e.hist.beginAction() }))
	e.buffer.ConnectEndUserAction(e.on(func(e *Editor) {
		e.hist.endAction()
		if e.hist.actions == 0 {
			e.tidyPasted()
			e.pasteNext = false
		}
	}))
	e.buffer.ConnectMarkSet(func(_ *gtk.TextIter, mark *gtk.TextMark) {
		if e := ws.Value(); e != nil && mark.Name() == "insert" {
			// Not the signal's iterator: typing may have changed the
			// buffer since GTK made it (afterInsert).
			if !e.busy {
				e.busy = true
				e.keepOffBullet()
				e.busy = false
				e.cursorMoved(e.buffer.IterAtMark(mark).Offset())
				e.sayFixed()
				e.replaced = nil
			}
			e.syncButtons()
		}
	})

	e.view = gtk.NewTextViewWithBuffer(e.buffer)
	e.view.SetWrapMode(gtk.WrapWordChar)
	// Tab indents a list item and goes through a table (onKey); elsewhere it
	// moves the focus on. HTML has no tabs.
	e.view.SetAcceptsTab(false)
	// Formatting the inserted text changes the buffer again, so it waits
	// until the view, connected before, has told screen readers of the
	// insertion. at is GTK's own iterator: whoever inserts goes on with it
	// (a paste of several pieces), so it must point behind the text again.
	glib.BaseObject(e.buffer).ConnectAfter("insert-text", func(at *gtk.TextIter, _ string, _ int) {
		e := ws.Value()
		if e == nil || !e.pending.active || e.busy {
			return
		}
		e.pending.active = false
		at.Assign(e.afterInsert(e.pending.offset, e.pending.n))
		e.notify()
	})
	// Likewise once the view has told of a deletion.
	glib.BaseObject(e.buffer).ConnectAfter("delete-range", func(start, end *gtk.TextIter) {
		e := ws.Value()
		if e == nil || !e.deleting.active || e.busy {
			return
		}
		at := e.buffer.CreateMark("", start, false)
		e.afterDelete()
		start.Assign(e.buffer.IterAtMark(at))
		end.Assign(start)
		e.buffer.DeleteMark(at)
		e.notify()
	})
	e.view.ConnectMoveCursor(func(step gtk.MovementStep, _ int, _ bool) {
		if e := ws.Value(); e != nil {
			e.stepFrom = -1
			if step == gtk.MovementVisualPositions || step == gtk.MovementLogicalPositions {
				e.stepFrom = e.buffer.IterAtMark(e.buffer.GetInsert()).Offset()
			}
		}
	})
	glib.BaseObject(e.view).ConnectAfter("move-cursor", func(gtk.MovementStep, int, bool) {
		if e := ws.Value(); e != nil {
			e.stepFrom = -1
		}
	})
	// Before the view: its own Ctrl+Z belongs to GTK's history.
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		e := ws.Value()
		return e != nil && e.onKey(keyval, state)
	})
	e.view.AddController(keys)
	// The open cell closes when the text around it gets the focus, not when
	// a button or a dialog does.
	focus := gtk.NewEventControllerFocus()
	focusRef := weakref.New(focus)
	focus.NotifyProperty("is-focus", e.on(func(e *Editor) {
		focusRef.Do(func(c *gtk.EventControllerFocus) {
			switch {
			case !c.IsFocus():
			case e.cell != nil && e.menuInCell:
				e.cell.ed.view.GrabFocus()
			default:
				e.closeCell()
			}
		})
	}))
	e.view.AddController(focus)
	// The text does not have the focus yet when the controller is told.
	e.view.NotifyProperty("has-focus", e.on((*Editor).showCursor))
	if e.outer.Value() == nil {
		e.installMenu() // it is for the cells as well
	}
	e.watchClipboard()
	// Placeholders follow the width of the text area. A text view tells
	// no change of its size; in a scrolled window its horizontal
	// adjustment does (the page size is the width).
	fit := func() {
		if e := ws.Value(); e != nil && len(e.placeholders) > 0 {
			e.fitPlaceholders()
		}
	}
	var adjWatch glib.SignalHandle
	var adjRef *weakref.Ref[*gtk.Adjustment]
	e.view.NotifyProperty("hadjustment", func() {
		if adjRef != nil {
			adjRef.Do(func(adj *gtk.Adjustment) { adj.HandlerDisconnect(adjWatch) })
			adjRef = nil
		}
		if e := ws.Value(); e != nil {
			if adj := e.view.HAdjustment(); adj != nil {
				r := weakref.New(adj)
				adjRef = &r
				adjWatch = adj.ConnectChanged(fit)
			}
		}
	})

	e.boldBtn = e.styleToggle("format-text-bold-symbolic", i18n.Tr("Bold (Ctrl+B)"), e.formatTags.bold, func(f *Format) *bool { return &f.Bold })
	e.italicBtn = e.styleToggle("format-text-italic-symbolic", i18n.Tr("Italic (Ctrl+I)"), e.formatTags.italic, func(f *Format) *bool { return &f.Italic })
	e.styleToggle("format-text-underline-symbolic", i18n.Tr("Underline (Ctrl+U)"), e.formatTags.underline, func(f *Format) *bool { return &f.Underline })

	e.listBtn = e.newListButton()
	e.tableBtn = e.newTableButton()

	// Link marks follow the link colour while the view is shown.
	var styleWatch []glib.SignalHandle
	sm := adw.StyleManagerGetDefault()
	// A change of style is announced before the new style is computed:
	// the swatch has the new colour only after that.
	recolour := func() {
		gioglib.IdleAdd(func() {
			if e := ws.Value(); e != nil {
				e.recolourLinks()
			}
		})
	}
	e.backdrop.WhileShown(e.view, e.on((*Editor).showColors))
	e.view.ConnectMap(func() {
		recolour()
		for _, prop := range []string{"dark", "accent-color-rgba", "high-contrast"} {
			styleWatch = append(styleWatch, sm.NotifyProperty(prop, recolour))
		}
	})
	e.view.ConnectUnmap(func() {
		for _, h := range styleWatch {
			sm.HandlerDisconnect(h)
		}
		styleWatch = nil
	})
	return e
}

// breakItem breaks the line inside a list item (Alt+Enter); elsewhere it
// starts a new line, as Enter does.
func (e *Editor) breakItem() {
	if !e.editable() {
		return
	}
	e.buffer.BeginUserAction()
	defer e.buffer.EndUserAction()
	e.buffer.DeleteSelection(true, true)
	text := "\n"
	if e.lineTag(e.buffer.IterAtMark(e.buffer.GetInsert()).Line()) == e.item {
		text = ItemBreak
	}
	e.view.Emit("insert-at-cursor", text)
	e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
}

// onKey handles the editor's shortcuts.
func (e *Editor) onKey(keyval uint, state gdk.ModifierType) bool {
	e.pasteNext = false // what comes now is not the paste
	e.replaced = nil    // nor in place of what the last key deleted
	if e.cellFocused() {
		return false // the key goes to the field in the cell
	}
	if o := e.outer.Value(); o != nil && o.onCellKey(keyval, state) {
		return true
	}
	mods := state & gtk.AcceleratorGetDefaultModMask()
	switch keyval {
	case gdk.KEY_Tab, gdk.KEY_KP_Tab, gdk.KEY_ISO_Left_Tab:
		if mods&^gdk.ShiftMask != 0 {
			return false
		}
		by := 1
		if mods != 0 {
			by = -1
		}
		return e.enterTable(by < 0) || e.MoveItems(by)
	}
	if state&gtk.AcceleratorGetDefaultModMask() == gdk.AltMask &&
		(keyval == gdk.KEY_Return || keyval == gdk.KEY_KP_Enter || keyval == gdk.KEY_ISO_Enter) {
		e.breakItem()
		return true
	}
	if state&gdk.ControlMask == 0 {
		return false
	}
	shift := state&gdk.ShiftMask != 0
	switch keyval {
	case gdk.KEY_z, gdk.KEY_Z:
		if shift {
			e.root().Redo()
		} else {
			e.root().Undo()
		}
	case gdk.KEY_y, gdk.KEY_Y:
		e.root().Redo()
	case gdk.KEY_BackSpace:
		// Not the word before the item.
		return e.backspaceItem()
	case gdk.KEY_v, gdk.KEY_V:
		if !shift {
			return false // GTK's own paste
		}
		e.pastePlain()
	case gdk.KEY_b, gdk.KEY_B:
		e.switchStyle(0)
	case gdk.KEY_i, gdk.KEY_I:
		e.switchStyle(1)
	case gdk.KEY_u, gdk.KEY_U:
		if shift {
			return false // an input method's, for a character by its number
		}
		e.switchStyle(2)
	case gdk.KEY_k, gdk.KEY_K:
		if shift {
			return false
		}
		e.openLinkDialog()
	case gdk.KEY_m, gdk.KEY_M:
		if shift {
			return false
		}
		if e.formats() {
			e.RemoveFormat()
		}
	case gdk.KEY_h, gdk.KEY_H:
		if !shift {
			return false
		}
		if e.formats() {
			e.ToggleHeading()
		}
	case gdk.KEY_l, gdk.KEY_L:
		if !shift {
			return false
		}
		if e.formats() {
			e.ToggleList()
		}
	case gdk.KEY_n, gdk.KEY_N:
		if !shift {
			return false
		}
		if e.formats() {
			e.ToggleNumbers()
		}
	case gdk.KEY_t, gdk.KEY_T:
		if !shift {
			return false
		}
		e.InsertTable()
	default:
		return false
	}
	return true
}

// View is the text view.
func (e *Editor) View() *gtk.TextView { return e.view }

// Buffer is the view's text buffer.
func (e *Editor) Buffer() *gtk.TextBuffer { return e.buffer }

// Swatch must be placed on the same background as the view: the colours in
// the text depend on it.
func (e *Editor) Swatch() *gtk.Box { return e.swatches }

// BoldButton formats the selection, or what is typed next, bold.
func (e *Editor) BoldButton() *gtk.ToggleButton { return e.boldBtn }

// ItalicButton formats the selection, or what is typed next, italic.
func (e *Editor) ItalicButton() *gtk.ToggleButton { return e.italicBtn }

// FormatButtons are the buttons that format text, in the order of a toolbar.
func (e *Editor) FormatButtons() []gtk.Widgetter {
	var all []gtk.Widgetter
	for _, s := range e.styles {
		all = append(all, s.btn)
	}
	return append(all, e.listBtn)
}

// TableButton inserts a table.
func (e *Editor) TableButton() *gtk.Button { return e.tableBtn }

// OnChange sets what runs after every change of the text or its
// formatting.
func (e *Editor) OnChange(f func()) { e.changed = f }

// SetFormatting allows or refuses formatting (allowed at first): without
// it the shortcuts do nothing and the menu offers none. The owner hides
// the buttons.
func (e *Editor) SetFormatting(on bool) {
	e.closeCell()
	e.plain = !on
}

// SetEditable locks the text, which then has no cursor, or unlocks it.
func (e *Editor) SetEditable(on bool) {
	if !on {
		e.closeCell()
	}
	e.view.SetEditable(on)
	e.showCursor()
	e.listBtn.SetSensitive(on)
	e.tableBtn.SetSensitive(on && e.cell == nil)
}

// formats reports whether the user can format the text.
func (e *Editor) formats() bool { return e.editable() && !e.plain }

// SetPastes sets what tells whether the owner takes a clipboard with these
// formats on a paste (images, files); text is always taken.
func (e *Editor) SetPastes(f func(*gdk.ContentFormats) bool) { e.pastes = f }

func (e *Editor) notify() {
	if e.changed != nil {
		e.changed()
	}
}

// on returns a callback that runs fn with the editor while it exists.
func (e *Editor) on(fn func(e *Editor)) func() {
	ws := e.self
	return func() {
		if e := ws.Value(); e != nil {
			fn(e)
		}
	}
}

func (e *Editor) newTag(name, prop string, value any) *gtk.TextTag {
	t := gtk.NewTextTag(name)
	glib.BaseObject(t).SetObjectProperty(prop, value)
	e.buffer.TagTable().Add(t)
	return t
}

func key(o any) uintptr { return glib.BaseObject(o.(glib.Objector)).Native() }

// styleButton switches a formatting: in is its place in a Format.
type styleButton struct {
	btn *gtk.ToggleButton
	in  func(f *Format) *bool
}

// switchStyle presses the button for the nth style.
func (e *Editor) switchStyle(n int) {
	if b := e.styles[n].btn; e.formats() {
		b.SetActive(!b.Active())
	}
}

// showStyles shows f on the buttons.
func (e *Editor) showStyles(f Format) {
	busy := e.busy
	e.busy = true
	for _, s := range e.styles {
		s.btn.SetActive(*s.in(&f))
	}
	e.busy = busy
}

// styleToggle formats the selection, or what is typed next without one.
func (e *Editor) styleToggle(icon, tooltip string, tag *gtk.TextTag, in func(f *Format) *bool) *gtk.ToggleButton {
	b := gtk.NewToggleButton()
	b.AddCSSClass("flat")
	b.SetIconName(icon)
	b.SetTooltipText(tooltip)
	n := len(e.styles)
	e.styles = append(e.styles, styleButton{b, in})
	self := weakref.New(b)
	b.ConnectToggled(e.on(func(e *Editor) {
		b, ok := self.Get()
		if !ok || e.busy {
			return
		}
		on := b.Active()
		if c := e.cell; c != nil {
			c.ed.styles[n].btn.SetActive(on)
			return
		}
		*in(&e.typing) = on
		if start, end, ok := e.buffer.SelectionBounds(); ok {
			e.checkpoint()
			if on {
				e.buffer.ApplyTag(tag, start, end)
			} else {
				e.buffer.RemoveTag(tag, start, end)
			}
			e.notify()
		}
		e.syncOuter()
		e.view.GrabFocus()
	}))
	return b
}

// syncOuter shows the formatting at the cursor in the open cell on the
// buttons of the editor with the table.
func (e *Editor) syncOuter() {
	o := e.outer.Value()
	if o == nil || o.cell == nil || o.cell.ed != e {
		return
	}
	o.showStyles(e.typing)
}

// syncButtons shows the formatting at the cursor.
func (e *Editor) syncButtons() {
	if len(e.styles) == 0 || e.cell != nil {
		return
	}
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if !it.StartsLine() {
		it.BackwardChar()
	}
	e.typing, _ = e.formatAt(it)
	e.showStyles(e.typing)
	e.syncOuter()
}

// afterInsert formats typed text like its surroundings: the pending
// formatting, the line's heading/list tag, and a new list item after
// Enter in a list (Enter on an empty item ends the list: the item itself
// becomes a paragraph). It returns where the inserted text ends now.
func (e *Editor) afterInsert(offset, n int) *gtk.TextIter {
	e.busy = true
	defer func() { e.busy = false }()
	start := e.buffer.IterAtOffset(offset)
	end := e.buffer.IterAtOffset(offset + n)
	// Right gravity: behind the bullet of an item made there.
	mark := e.buffer.CreateMark("", end, false)
	defer e.buffer.DeleteMark(mark)
	if e.replaced != nil {
		e.typing, e.replaced = *e.replaced, nil
	}
	e.clearFormat(start, end)
	e.applyFormat(e.typing, start, end)
	// Text dropped into a bullet is no part of it.
	e.buffer.RemoveTag(e.bulletTag, start, end)
	text := e.buffer.Text(start, end, true)
	firstLine := start.Line()
	if n > 1 && e.hist.actions > 0 {
		e.listIn = true // GTK marks pasted text after this
	}
	if l := end.Line(); !e.hasBullet(l) {
		if i, ok := e.itemOf(l); ok && e.textBefore(start) {
			e.setKind(l, lineKind{tag: e.item, item: i})
			e.renumber()
			start = e.buffer.IterAtOffset(offset)
		}
	}
	kind := e.kindBefore(start)
	if kind.tag == e.item && !e.hasBullet(firstLine) {
		// GTK is pasting: the text of an item came without its marker. What
		// the lines are shows at the end (tidyPasted).
		e.listIn = true
		return e.buffer.IterAtMark(mark)
	}
	switch kind.tag {
	case e.item:
		e.tagItem(firstLine, kind.item)
	case e.heading:
		e.applyLine(firstLine, e.heading)
	}
	if !strings.Contains(text, "\n") {
		if kind.tag == e.item {
			e.renumber()
		}
		return e.buffer.IterAtMark(mark)
	}
	lastLine := e.buffer.IterAtMark(mark).Line()
	switch kind.tag {
	case e.item:
		if text == "\n" && e.lineText(firstLine) == "" && e.lineText(lastLine) == "" {
			// Enter on an empty item: it goes on in the list around, or the
			// list ends, without a new line.
			e.buffer.Delete(e.buffer.IterAtOffset(offset), e.buffer.IterAtOffset(offset+n))
			if d := kind.item.Depth - 1; d >= 0 {
				e.makeItem(firstLine, Item{Depth: d, Mark: e.markAt(firstLine, d, kind.item.Numbered(), func(Item) bool { return true })})
			} else {
				e.clearLine(firstLine)
			}
			e.renumber()
			return e.buffer.IterAtMark(mark)
		}
		next := kind.item
		next.Restart, next.Number = false, 0
		for l := firstLine + 1; l <= lastLine; l++ {
			e.makeItem(l, next)
		}
	case e.heading:
		for l := firstLine + 1; l <= lastLine; l++ {
			e.clearLine(l)
		}
	}
	e.renumber()
	return e.buffer.IterAtMark(mark)
}

// textBefore reports whether it is where the marker of its line would be.
func (e *Editor) textBefore(it *gtk.TextIter) bool {
	start, _ := e.lineBounds(it.Line())
	for ; start.Compare(it) < 0; start.ForwardChar() {
		if !start.HasTag(e.bulletTag) {
			return false
		}
	}
	return true
}

// lineBounds returns the start and end (before the newline) of line.
func (e *Editor) lineBounds(line int) (*gtk.TextIter, *gtk.TextIter) {
	start, _ := e.buffer.IterAtLine(line)
	end := start.Copy()
	if !end.EndsLine() {
		end.ForwardToLineEnd()
	}
	return start, end
}

// lineTag is the line's heading or item tag (nil for a paragraph).
func (e *Editor) lineTag(line int) *gtk.TextTag {
	start, end := e.lineBounds(line)
	for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
		if it.HasTag(e.heading) {
			return e.heading
		}
		if it.HasTag(e.item) {
			return e.item
		}
	}
	return nil
}

// lineText is the line's text without the bullet.
func (e *Editor) lineText(line int) string {
	start, end := e.lineBounds(line)
	start.ForwardChars(e.markerLen(line))
	return strings.TrimSpace(e.buffer.Text(start, end, true))
}

func (e *Editor) applyLine(line int, tag *gtk.TextTag) {
	level := 0
	if tag == e.heading {
		level = e.headingLevel(line)
	}
	start, end := e.lineBounds(line)
	end.ForwardChar() // include the newline so the margin covers the line
	e.buffer.ApplyTag(tag, start, end)
	if level != 0 {
		e.buffer.ApplyTag(e.levels[level], start, end)
	}
}

// headingLevel is the level the line's heading had when read (0: h2).
func (e *Editor) headingLevel(line int) int {
	start, end := e.lineBounds(line)
	for it := start.Copy(); it.Compare(end) <= 0; it.ForwardChar() {
		for l, tag := range e.levels {
			if tag != nil && it.HasTag(tag) {
				return l
			}
		}
		if it.Compare(end) == 0 {
			break
		}
	}
	return 0
}

// removeLevels takes the level marks off start–end.
func (e *Editor) removeLevels(start, end *gtk.TextIter) {
	for _, tag := range e.levels {
		if tag != nil {
			e.buffer.RemoveTag(tag, start, end)
		}
	}
}

// clearLine makes line a plain paragraph (removing a bullet).
func (e *Editor) clearLine(line int) {
	start, end := e.lineBounds(line)
	if n := e.markerLen(line); n > 0 {
		bEnd := start.Copy()
		bEnd.ForwardChars(n)
		e.buffer.Delete(start, bEnd)
		start, end = e.lineBounds(line)
	}
	end.ForwardChar()
	e.buffer.RemoveTag(e.heading, start, end)
	e.removeLevels(start, end)
	e.untagItem(start, end)
}

func (e *Editor) lineRange(line int) (*gtk.TextIter, *gtk.TextIter) {
	start, end := e.lineBounds(line)
	end.ForwardChar()
	return start, end
}

// ToggleHeading makes the selected lines (or the cursor's line) headings,
// or paragraphs again if they all are headings.
func (e *Editor) ToggleHeading() {
	all := e.allHeadings()
	e.changeLines(func(l int) {
		if e.clearLine(l); !all && e.lineText(l) != "" {
			e.applyLine(l, e.heading)
		}
	})
}

// changeLines runs change on the selected lines (or the cursor's line) that
// are no images, as one step.
func (e *Editor) changeLines(change func(line int)) {
	e.checkpoint()
	e.busy = true
	defer func() { e.busy = false }()
	first, last := e.selectedLines()
	for l := first; l <= last; l++ {
		if !e.isImageLine(l) {
			change(l)
		}
	}
	e.renumber()
	e.notify()
}

// allHeadings reports whether every selected line (or the cursor's line) is
// a heading.
func (e *Editor) allHeadings() bool {
	first, last := e.selectedLines()
	for l := first; l <= last; l++ {
		if e.lineTag(l) != e.heading {
			return false
		}
	}
	return true
}

func (e *Editor) isImageLine(line int) bool {
	start, _ := e.lineBounds(line)
	return e.imageAt(start) != nil
}

// imageAt is the image or placeholder at it, nil if there is none.
func (e *Editor) imageAt(it *gtk.TextIter) *Line {
	var k uintptr
	if p := it.Paintable(); p != nil {
		k = key(p)
	} else if a := it.ChildAnchor(); a != nil {
		k = key(a)
	} else {
		return nil
	}
	if l, ok := e.images[k]; ok {
		return &l
	}
	return nil
}

// hasImage reports whether an image or placeholder lies between start and
// end.
func (e *Editor) hasImage(start, end *gtk.TextIter) bool {
	for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
		if it.Paintable() != nil || it.ChildAnchor() != nil {
			return true
		}
	}
	return false
}

// --- links ---------------------------------------------------------------

// linkTag is the underlined mark of links to href, in the link colour.
func (e *Editor) linkTag(href string) *gtk.TextTag {
	for _, tag := range e.linkTags {
		if e.links[key(tag)] == href {
			return tag
		}
	}
	tag := gtk.NewTextTag("")
	glib.BaseObject(tag).SetObjectProperty("underline", pango.UnderlineSingle)
	if c := e.swatch.Color(); c != nil {
		glib.BaseObject(tag).SetObjectProperty("foreground", c.String())
	}
	e.buffer.TagTable().Add(tag)
	e.links[key(tag)] = href
	e.linkTags = append(e.linkTags, tag)
	return tag
}

// recolourLinks gives every link mark the current link colour.
func (e *Editor) recolourLinks() {
	c := e.swatch.Color()
	if c == nil {
		return
	}
	for _, tag := range e.linkTags {
		glib.BaseObject(tag).SetObjectProperty("foreground", c.String())
	}
}

// SelectedLink reports whether text is selected and the address of the
// link at the selection's start ("" for none).
func (e *Editor) SelectedLink() (href string, selected bool) {
	start, _, ok := e.buffer.SelectionBounds()
	if !ok {
		return "", false
	}
	href, _ = e.linkAt(start)
	return href, true
}

// SetLink links the selected text to href, or removes its links for "".
// Without a selection it does nothing.
func (e *Editor) SetLink(href string) {
	if !e.buffer.HasSelection() {
		return
	}
	e.checkpoint()
	start, end, _ := e.buffer.SelectionBounds()
	e.removeLinks(start, end)
	if href != "" {
		e.buffer.ApplyTag(e.linkTag(href), start, end)
	}
	e.notify()
}

// onLink reports whether the selection holds a link or, without one,
// whether the cursor touches a link.
func (e *Editor) onLink() bool {
	_, tag := e.linkUnder()
	return tag != nil
}

// linkUnder is a link in the selection or, without one, the link the
// cursor touches: the one after it, else the one before it.
func (e *Editor) linkUnder() (string, *gtk.TextTag) {
	start, end, ok := e.buffer.SelectionBounds()
	if ok {
		for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
			if href, tag := e.linkAt(it); tag != nil {
				return href, tag
			}
		}
		return "", nil
	}
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if href, tag := e.linkAt(it); tag != nil {
		return href, tag
	}
	if !it.StartsLine() && it.BackwardChar() {
		return e.linkAt(it)
	}
	return "", nil
}

// RemoveLink takes the links off the selection or, without one, the whole
// link the cursor touches.
func (e *Editor) RemoveLink() {
	_, tag := e.linkUnder()
	if tag == nil {
		return
	}
	e.checkpoint()
	start, end, ok := e.buffer.SelectionBounds()
	if ok {
		e.removeLinks(start, end)
	} else {
		start, end = e.tagRange(tag)
		e.buffer.RemoveTag(tag, start, end)
	}
	e.notify()
}

// tagRange is the stretch of tag the cursor touches.
func (e *Editor) tagRange(tag *gtk.TextTag) (*gtk.TextIter, *gtk.TextIter) {
	start := e.buffer.IterAtMark(e.buffer.GetInsert())
	if !start.HasTag(tag) {
		start.BackwardChar()
	}
	end := start.Copy()
	if !start.StartsTag(tag) {
		start.BackwardToTagToggle(tag)
	}
	end.ForwardToTagToggle(tag)
	return start, end
}

func (e *Editor) linkAt(it *gtk.TextIter) (string, *gtk.TextTag) {
	for _, t := range it.Tags() {
		if href, ok := e.links[key(t)]; ok {
			return href, t
		}
	}
	return "", nil
}

func (e *Editor) removeLinks(start, end *gtk.TextIter) {
	for k := range e.links {
		e.buffer.TagTable().ForEach(func(t *gtk.TextTag) {
			if key(t) == k {
				e.buffer.RemoveTag(t, start, end)
			}
		})
	}
}

// --- images ----------------------------------------------------------------

// InsertImageAtCursor puts the image file data on its own line at the
// cursor; it reports false if data is no image.
func (e *Editor) InsertImageAtCursor(data []byte) bool {
	if e.cell != nil {
		return e.cell.ed.InsertImageAtCursor(data)
	}
	// The check that texture makes first, without decoding twice.
	if !richtext.CheckImage(data, richtext.MaxImageSide) {
		return false
	}
	e.checkpoint()
	e.busy = true
	defer func() { e.busy = false }()
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if n := e.markerLen(it.Line()); n > 0 && it.LineOffset() == n {
		it.SetLineOffset(0) // the start of an item is that of its line
	}
	if !it.StartsLine() {
		it.ForwardToLineEnd()
		e.buffer.Insert(it, "\n")
	}
	if !e.insertImage(it, Line{Kind: ImageLine, Image: data}) {
		return false
	}
	if !it.EndsLine() || it.IsEnd() {
		e.buffer.Insert(it, "\n")
	}
	e.notify()
	return true
}

// insertImage inserts a scaled-down view of the image at it (advancing
// it). An image read from HTML that Murmel cannot show gets a placeholder;
// an image without attributes (inserted in the editor) must be readable.
func (e *Editor) insertImage(it *gtk.TextIter, l Line) bool {
	if l.Kind == FixedLine {
		// A table in a cell cannot be edited there.
		if t := readTable(l.Raw); t != nil && e.outer.Value() == nil {
			e.addTable(it, l, t)
			return true
		}
		e.insertWidget(it, l, newFixed(l, e.imagePx))
		return true
	}
	if tex := e.texture(l.Image); tex != nil {
		e.images[key(tex)] = l
		e.buffer.InsertPaintable(it, tex)
		return true
	}
	if len(l.Attrs) == 0 {
		return false
	}
	box, h := newPlaceholder(l, e.fitting(e.imagePx))
	e.insertWidget(it, l, stand{box, e.imagePx, h})
	return true
}

// stand is a widget that stands in the text for a line, the width it would
// like and the height it asks for (-1: what it needs).
type stand struct {
	box           *gtk.Box
	width, height int
}

func (e *Editor) insertWidget(it *gtk.TextIter, l Line, s stand) *gtk.TextChildAnchor {
	anchor := e.buffer.CreateChildAnchor(it)
	e.images[key(anchor)] = l
	s.box.SetSizeRequest(e.fitting(s.width), s.height)
	e.placeholders = append(e.placeholders, placeholder{weakref.New(s.box), s.width, s.height})
	e.view.AddChildAtAnchor(s.box, anchor)
	return anchor
}

// fitting is w, but no wider than the text area (that of images as long as
// it has no size).
func (e *Editor) fitting(w int) int {
	if e.view.Width() == 0 {
		return min(w, max(1, e.imagePx))
	}
	return min(w, max(1, e.view.Width()-e.view.LeftMargin()-e.view.RightMargin()))
}

// fitPlaceholders gives the placeholders the width of the text area when
// it changes.
func (e *Editor) fitPlaceholders() {
	w := e.fitting(math.MaxInt32)
	if w == e.placeholderW {
		return
	}
	e.placeholderW = w
	live := e.placeholders[:0]
	for _, p := range e.placeholders {
		if box, ok := p.box.Get(); ok && box.Parent() != nil {
			box.SetSizeRequest(e.fitting(p.width), p.height)
			live = append(live, p)
		}
	}
	e.placeholders = live
}

// texture is a view of the image file data at most imagePx wide, nil if
// Murmel does not show it.
func (e *Editor) texture(data []byte) *gdk.Texture {
	// Only what Murmel shows elsewhere: the formats and sizes it checks
	// before GTK decodes anything.
	if !richtext.CheckImage(data, richtext.MaxImageSide) {
		return nil
	}
	loader := gdkpixbuf.NewPixbufLoader()
	if err := loader.Write(data); err != nil {
		_ = loader.Close()
		return nil
	}
	if err := loader.Close(); err != nil {
		return nil
	}
	pb := loader.Pixbuf()
	if pb == nil {
		return nil
	}
	if w, h := pb.Width(), pb.Height(); w > e.imagePx {
		pb = pb.ScaleSimple(e.imagePx, max(1, h*e.imagePx/w), gdkpixbuf.InterpBilinear)
	}
	return gdk.NewTextureForPixbuf(pb) //nolint:staticcheck // no Go binding for glycin yet; GTK 4.24 still has it
}

// --- model <-> buffer ------------------------------------------------------

// Load puts lines into the buffer in place of its text; the history
// starts afresh.
func (e *Editor) Load(lines []Line) { e.show(lines, nil) }

// LoadHTML is Load for a text in HTML. What the user does not change in it
// is saved as it was, with formatting the editor does not know.
func (e *Editor) LoadHTML(s string) {
	if src := readSource(s); src != nil {
		e.show(src.lines, src)
	} else {
		e.Load(Parse(s))
	}
}

// show replaces the text with lines, which are from src (nil: no source).
func (e *Editor) show(lines []Line, src *source) {
	e.src = src
	for _, pair := range e.originTags {
		e.buffer.TagTable().Remove(pair[0])
		e.buffer.TagTable().Remove(pair[1])
	}
	e.originTags = nil
	if src != nil {
		for range bits.Len(uint(len(lines))) {
			pair := [2]*gtk.TextTag{gtk.NewTextTag(""), gtk.NewTextTag("")}
			e.buffer.TagTable().Add(pair[0])
			e.buffer.TagTable().Add(pair[1])
			e.originTags = append(e.originTags, pair)
		}
	}
	e.busy = true
	e.clear()
	e.load(lines)
	e.buffer.PlaceCursor(e.buffer.StartIter())
	e.keepOffBullet()
	e.busy = false
	e.hist.undo, e.hist.redo, e.hist.group = nil, nil, noGroup
	e.original = e.HTML()
	e.syncButtons()
}

// load appends lines to the buffer.
func (e *Editor) load(lines []Line) {
	for i, l := range lines {
		if i > 0 {
			e.buffer.Insert(e.buffer.EndIter(), "\n")
		}
		line := e.buffer.EndIter().Line()
		if l.Kind == ImageLine || l.Kind == FixedLine {
			e.insertImage(e.buffer.EndIter(), l)
			continue
		}
		e.insertRuns(e.buffer.EndIter(), l)
		switch l.Kind {
		case HeadingLine:
			e.applyLine(line, e.heading)
			if l.Level >= 1 && l.Level <= 6 && e.levels[l.Level] != nil {
				ls, le := e.lineRange(line)
				e.buffer.ApplyTag(e.levels[l.Level], ls, le)
			}
		case ItemLine:
			e.makeItem(line, l.Item)
		}
	}
	e.renumber()
}

// insertRuns inserts the text of l at it, which then points behind it.
func (e *Editor) insertRuns(it *gtk.TextIter, l Line) {
	from := it.Offset()
	for _, r := range l.Runs {
		off := it.Offset()
		e.buffer.Insert(it, r.Text)
		start := e.buffer.IterAtOffset(off)
		e.buffer.RemoveAllTags(start, it)
		e.applyFormat(r.Format, start, it)
		if r.Link != "" {
			e.buffer.ApplyTag(e.linkTag(r.Link), start, it)
		}
	}
	if l.origin > 0 {
		start := e.buffer.IterAtOffset(from)
		for i, pair := range e.originTags {
			e.buffer.ApplyTag(pair[l.origin>>i&1], start, it)
		}
	}
}

// lineOrigin is the line of the source all of the text of line is from, 0
// if there is none.
func (e *Editor) lineOrigin(line int) int {
	if len(e.originTags) == 0 {
		return 0
	}
	start, end := e.lineBounds(line)
	start.ForwardChars(e.markerLen(line))
	n := 0
	for i, pair := range e.originTags {
		digit := 0
		if start.HasTag(pair[1]) {
			digit = 1
		} else if !start.HasTag(pair[0]) {
			return 0
		}
		if it := start.Copy(); it.ForwardToTagToggle(pair[digit]) && it.Compare(end) < 0 {
			return 0
		}
		n |= digit << i
	}
	return n
}

const itemBreakRune = 0x2028 // ItemBreak

// Lines reads the buffer back into the document model.
func (e *Editor) Lines() []Line {
	var out []Line
	for l := 0; l < e.buffer.LineCount(); l++ {
		start, end := e.lineBounds(l)
		line := Line{origin: e.lineOrigin(l)}
		switch e.lineTag(l) {
		case e.heading:
			line.Kind = HeadingLine
			line.Level = e.headingLevel(l)
		case e.item:
			line.Kind = ItemLine
			line.Item, _ = e.itemOf(l)
		}
		var cur Run
		var text []rune
		flush := func() {
			if len(text) > 0 {
				cur.Text = string(text)
				line.Runs = append(line.Runs, cur)
				text = text[:0]
			}
		}
		for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
			if it.Paintable() != nil || it.ChildAnchor() != nil {
				flush()
				if len(line.Runs) > 0 {
					out = append(out, line)
				}
				if img := e.imageAt(it); img != nil {
					out = append(out, *img)
				}
				line = Line{Kind: line.Kind, Item: line.Item}
				line.Restart, line.Number = false, 0
				continue
			}
			if it.Char() == 0xFFFC {
				// An object-replacement character without its image.
				continue
			}
			if it.HasTag(e.bulletTag) {
				continue
			}
			if it.Char() == itemBreakRune && line.Kind != ItemLine {
				// Only an item holds line breaks; it is one no more.
				flush()
				if len(line.Runs) > 0 || line.Kind == ParaLine {
					out = append(out, line)
				}
				line = Line{Kind: line.Kind, Level: line.Level}
				continue
			}
			if len(text) == 0 || it.TogglesTag(nil) {
				f, href := e.formatAt(it)
				if f != cur.Format || href != cur.Link {
					flush()
					cur = Run{Format: f, Link: href}
				}
			}
			text = append(text, rune(it.Char())) //nolint:gosec // a Unicode code point from GTK
		}
		flush()
		line.trimBreaks()
		if len(line.Runs) > 0 || line.Kind == ParaLine && !e.isImageLine(l) {
			out = append(out, line)
		}
	}
	return trimLines(out)
}

// HTML is the edited text.
func (e *Editor) HTML() string {
	if e.src != nil {
		return e.src.write(e.Lines())
	}
	return HTML(e.Lines())
}

// Changed reports whether the text differs from the one loaded, compared
// as HTML writes them: a change taken back again is no change, and a text
// that HTML writes in other tags than it came in is no change either.
func (e *Editor) Changed() bool { return e.HTML() != e.original }
