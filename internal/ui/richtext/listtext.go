package richtext

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
	"weak"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/rowmenu"
	"github.com/one337/murmel/internal/ui/weakref"
)

// listText lets the text of several list items be selected in one go. GTK
// selects only within one label, and a label cannot indent the lines of a
// paragraph. So the items stay rows of labels, which are measured, drawn and
// read by screen readers, and behind them a text view has the same text at
// the same places in no colour: it takes the pointer and shows the selection.
type listText struct {
	rows  *gtk.Box
	view  *gtk.TextView
	items []listItem
	links []Link // of the whole message
	table *gio.Menu
	opt   Options
	// before is how many letters of the message stand before the list.
	before int

	markers *gtk.TextTag // on all markers

	filled int // how many items the view has the text of
	placed bool
	// href is the link that the menu is for.
	href       string
	over       string // the link under the pointer
	open, copy *gio.SimpleAction
	// held: a button was pressed on selected text, at heldX, heldY.
	held         bool
	heldX, heldY float64
}

// listItem is a paragraph of an item: where it is drawn, and the marks that
// put its text in the view there, on the line with the marker and the others.
type listItem struct {
	label       *gtk.Label
	marker      string
	markup      string
	links       []Link
	ranges      [][2]int
	first, rest *gtk.TextTag
	mark        *gtk.TextTag // on the marker
}

// newListText returns an empty list and the widget that shows it.
func newListText(all []Link) (*listText, *gtk.Overlay) {
	t := &listText{rows: gtk.NewBox(gtk.OrientationVertical, 4), view: gtk.NewTextView(), links: all}
	// A text view keeps a pixel for its cursor.
	t.rows.SetMarginEnd(1)
	t.markers = gtk.NewTextTag("")
	t.view.Buffer().TagTable().Add(t.markers)
	t.rows.SetCanTarget(false)
	v := t.view
	v.AddCSSClass("rich-select")
	v.SetEditable(false)
	v.SetAcceptsTab(false)
	v.SetWrapMode(gtk.WrapWordChar)
	v.Buffer().SetEnableUndo(false)
	// Nothing is typed here, so no input method has to know of it.
	v.SetObjectProperty("im-module", "gtk-im-context-simple")

	// Only the rows say how much space there has to be.
	behind := gtk.NewOverlay()
	behind.SetChild(gtk.NewBox(gtk.OrientationVertical, 0))
	behind.AddOverlay(v)
	root := gtk.NewOverlay()
	root.SetChild(behind)
	root.AddOverlay(t.rows)
	root.SetMeasureOverlay(t.rows, true)
	t.connect(weakref.Owned(root, t))
	return t, root
}

// add adds the row of a paragraph, whose text is in label.
func (t *listText) add(row *gtk.Box, label *gtk.Label, b Block) {
	t.rows.Append(row)
	t.items = append(t.items, listItem{label: label, marker: b.Marker, markup: b.Markup, links: b.Links})
	if t.view.Focusable() {
		t.fill()
	}
}

func (t *listText) connect(ws weak.Pointer[listText]) {
	with := func(f func(*listText)) func() {
		return func() {
			if t := ws.Value(); t != nil {
				f(t)
			}
		}
	}
	v := t.view
	resized := with(func(t *listText) {
		if t.placed = false; t.view.Focusable() {
			glib.IdleAdd(with((*listText).place)) // not while GTK is giving out the space
		}
	})
	coreglib.BaseObject(v.HAdjustment()).NotifyProperty("page-size", resized)
	coreglib.BaseObject(v.VAdjustment()).NotifyProperty("page-size", resized)

	// GTK would also offer the text with its marks.
	v.ConnectCopyClipboard(with(func(t *listText) {
		coreglib.BaseObject(t.view).StopEmission("copy-clipboard")
		if t.view.Buffer().HasSelection() {
			t.view.Clipboard().SetContent(t.excerpt().Content())
		}
	}))
	WatchSelection(v, func() bool {
		t := ws.Value()
		return t != nil && t.view.Buffer().HasSelection()
	}, func() (x Excerpt) {
		if t := ws.Value(); t != nil {
			x = t.excerpt()
		}
		return x
	})

	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(with(func(t *listText) { t.place(); t.showToReaders(true) }))
	focus.ConnectLeave(with(func(t *listText) { t.showToReaders(false) }))
	v.AddController(focus)

	point := func(x, y float64) {
		if t := ws.Value(); t != nil {
			// Before a press: GTK knows the lines of a long text only
			// some time later.
			t.place()
			t.pointAt(t.linkAt(int(x), int(y)))
		}
	}
	motion := gtk.NewEventControllerMotion()
	motion.ConnectEnter(point)
	motion.ConnectMotion(point)
	v.AddController(motion)
	t.connectDrag(ws)
	// GTK gives the view the pointer for text whenever its state changes.
	v.ConnectStateFlagsChanged(func(gtk.StateFlags) { with(func(t *listText) { t.pointAt(t.over) })() })
	// GTK forgets this when it first shows a widget.
	v.ConnectMap(func() {
		glib.IdleAdd(with(func(t *listText) { t.showToReaders(t.view.HasFocus()) }))
	})

	v.SetHasTooltip(true)
	v.ConnectQueryTooltip(func(x, y int, keyboard bool, tooltip *gtk.Tooltip) bool {
		t := ws.Value()
		if t == nil || keyboard {
			return false
		}
		href := t.linkAt(x, y)
		if href == "" {
			return false
		}
		tooltip.SetText(shownTarget(href))
		return true
	})
	t.connectLinks(ws)
}

// excerpt is the selected text.
func (t *listText) excerpt() Excerpt {
	b := t.view.Buffer()
	start, end, _ := b.SelectionBounds()
	x := t.opt.excerptOf(t.before+letterCount(t.unmarked(b.StartIter(), start)), t.unmarked(start, end))
	x.Raw = b.Text(start, end, false)
	if x.Rich == "" || start.Line() == end.Line() {
		x.Plain = x.Raw
	}
	return x
}

// unmarked is the text between start and end without the markers.
func (t *listText) unmarked(start, end *gtk.TextIter) string {
	b := t.view.Buffer()
	var text strings.Builder
	for l := start.Line(); l <= end.Line(); l++ {
		from, _ := b.IterAtLine(l)
		to := from.Copy()
		if !to.EndsLine() {
			to.ForwardToLineEnd()
		}
		if l > start.Line() {
			text.WriteByte('\n')
		}
		if from.HasTag(t.markers) {
			from.ForwardToTagToggle(t.markers)
		}
		if from.Compare(start) < 0 {
			from = start
		}
		if to.Compare(end) > 0 {
			to = end
		}
		if from.Compare(to) < 0 {
			text.WriteString(b.Text(from, to, false))
		}
	}
	return text.String()
}

// connectDrag gives the view the colour of the text for the moment in which
// GTK starts to drag what is selected: GTK makes the picture for the pointer
// from the view, whose own colour is none.
func (t *listText) connectDrag(ws weak.Pointer[listText]) {
	motion := gtk.NewEventControllerMotion()
	motion.SetPropagationPhase(gtk.PhaseCapture) // before GTK's own
	self := weakref.New(motion)
	motion.ConnectMotion(func(x, y float64) {
		t := ws.Value()
		if t == nil || !t.held {
			return
		}
		self.Do(func(m *gtk.EventControllerMotion) {
			t.held = m.CurrentEventState()&gdk.Button1Mask != 0
		})
		away := func(from, to float64) int { return int(math.Ceil(math.Abs(to - from))) }
		if !t.held || !t.view.DragCheckThreshold(0, 0, away(t.heldX, x), away(t.heldY, y)) {
			return
		}
		t.view.AddCSSClass("dragged")
		glib.IdleAddPriority(glib.PriorityHigh, func() {
			if t := ws.Value(); t != nil {
				t.view.RemoveCSSClass("dragged")
			}
		})
	})
	t.view.AddController(motion)
}

// selectedAt reports whether the text at x, y of the view is selected.
func (t *listText) selectedAt(x, y int) bool {
	start, end, ok := t.view.Buffer().SelectionBounds()
	if !ok {
		return false
	}
	it, _ := t.view.IterAtLocation(t.view.WindowToBufferCoords(gtk.TextWindowWidget, x, y))
	return it.InRange(start, end)
}

// connectLinks opens the link that is clicked, and has the menu for it.
func (t *listText) connectLinks(ws weak.Pointer[listText]) {
	group := gio.NewSimpleActionGroup()
	action := func(name string, f func(*listText)) *gio.SimpleAction {
		a := gio.NewSimpleAction(name, nil)
		a.SetEnabled(false)
		a.ConnectActivate(func(*glib.Variant) {
			if t := ws.Value(); t != nil && t.href != "" {
				f(t)
			}
		})
		group.AddAction(a)
		return a
	}
	t.open = action("open", func(t *listText) { openLink(t.view, t.href, t.links) })
	t.copy = action("copy", func(t *listText) { t.view.Clipboard().SetText(t.href) })
	t.view.InsertActionGroup("link", group)
	t.setMenu()

	click := gtk.NewGestureClick()
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(_ int, x, y float64) {
		if t := ws.Value(); t != nil {
			t.place()
			t.held, t.heldX, t.heldY = t.selectedAt(int(x), int(y)), x, y
			t.menuFor(t.linkAt(int(x), int(y)))
		}
	})
	self := weakref.New(click)
	// Not after dragging: GTK then ends the click.
	click.ConnectReleased(func(n int, x, y float64) {
		t := ws.Value()
		if t == nil || n != 1 {
			return
		}
		self.Do(func(g *gtk.GestureClick) {
			if href := t.linkAt(int(x), int(y)); g.CurrentButton() == gdk.BUTTON_PRIMARY && href != "" && href == t.href {
				openLink(t.view, href, t.links)
			}
		})
	})
	t.view.AddController(click)

	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if t := ws.Value(); t != nil && rowmenu.IsMenuKey(keyval, state) {
			at := rowmenu.TextCursor(t.view)
			t.menuFor(t.linkAt(at.X(), at.Y()+at.Height()/2))
		}
		return false
	})
	t.view.AddController(keys)
}

// setMenu adds to the menu of the view what labels have for links, and
// what the table around has.
func (t *listText) setMenu() {
	links := gio.NewMenu()
	for _, e := range [][2]string{{i18n.Tr("_Open Link"), "link.open"}, {i18n.Tr("Copy _Link Address"), "link.copy"}} {
		item := gio.NewMenuItem(e[0], e[1])
		item.SetAttributeValue("hidden-when", glib.NewVariantString("action-disabled"))
		links.AppendItem(item)
	}
	menu := gio.NewMenu()
	menu.AppendSection("", links)
	if t.table != nil {
		menu.AppendSection("", t.table)
	}
	t.view.SetExtraMenu(menu)
}

// menuFor makes href the link that the menu is for, "" for none.
func (t *listText) menuFor(href string) {
	t.href = href
	t.open.SetEnabled(href != "")
	t.copy.SetEnabled(href != "")
}

// pointAt gives the pointer the form for the link href, or for text.
func (t *listText) pointAt(href string) {
	t.over = href
	switch {
	case href != "":
		t.view.SetCursorFromName("pointer")
	case t.view.Focusable():
		t.view.SetCursorFromName("text")
	default:
		t.view.SetCursorFromName("default")
	}
}

// linkAt is the target of the link drawn at x, y of the view, "" elsewhere.
func (t *listText) linkAt(x, y int) string {
	for i := range t.items {
		it := &t.items[i]
		if len(it.links) == 0 {
			continue
		}
		at, ok := it.label.ComputeBounds(t.view)
		if !ok || y < int(at.Y()) || y >= int(at.Y()+at.Height()) {
			continue
		}
		if it.ranges == nil {
			it.ranges = linkRanges(it.markup)
		}
		return linkAt(it.label, it.ranges, it.links, x-int(at.X()), y-int(at.Y()))
	}
	return ""
}

// SetSelectable makes the text a stop for the keyboard, or not; then nothing
// in it stays selected.
func (t *listText) SetSelectable(on bool) {
	if on == t.view.Focusable() {
		return
	}
	t.view.SetFocusable(on)
	t.pointAt("")
	if on {
		t.fill()
		return
	}
	t.showToReaders(false) // it may still have the focus
	if b := t.view.Buffer(); b.HasSelection() {
		b.PlaceCursor(b.IterAtMark(b.GetInsert()))
	}
}

// showToReaders lets screen readers read the text in the view, which has the
// focus, or else the rows with their links: never both, the text would be
// read twice.
func (t *listText) showToReaders(view bool) {
	hidden := []gtk.AccessibleState{gtk.AccessibleStateHidden}
	t.view.UpdateState(hidden, []coreglib.Value{*coreglib.NewValue(!view)})
	t.rows.UpdateState(hidden, []coreglib.Value{*coreglib.NewValue(view)})
}

// fill puts the text into the view, as far as it is not there yet.
func (t *listText) fill() {
	if t.filled == len(t.items) {
		return
	}
	b := t.view.Buffer()
	for ; t.filled < len(t.items); t.filled++ {
		it := &t.items[t.filled]
		if t.filled > 0 {
			b.Insert(b.EndIter(), "\n")
		}
		from := b.CharCount()
		if it.marker != "" {
			b.Insert(b.EndIter(), it.marker+" ")
		}
		text := it.label.Text()
		m := t.colorless(it.markup)
		if _, shown, _, err := pango.ParseMarkup(m, 0); err == nil && shown == text {
			b.InsertMarkup(b.EndIter(), m)
		} else {
			b.Insert(b.EndIter(), text)
		}
		it.first, it.rest, it.mark = gtk.NewTextTag(""), gtk.NewTextTag(""), gtk.NewTextTag("")
		start := b.IterAtOffset(from)
		next := start.Copy()
		next.ForwardLine()
		b.TagTable().Add(it.first)
		b.TagTable().Add(it.rest)
		b.TagTable().Add(it.mark)
		b.ApplyTag(it.first, start, next)
		b.ApplyTag(it.rest, next, b.EndIter())
		if it.marker != "" {
			end := b.IterAtOffset(from + utf8.RuneCountInString(it.marker) + 1)
			b.ApplyTag(it.mark, start, end)
			b.ApplyTag(t.markers, start, end)
		}
	}
	b.PlaceCursor(b.StartIter())
}

var (
	colors  = regexp.MustCompile(` foreground="[^"]*" alpha="[^"]*"`)
	raised  = regexp.MustCompile(`<su[bp]>`)
	raises  = regexp.MustCompile(`</su[bp]>`)
	scripts = regexp.MustCompile(`<span(?: size="\d+%")?([^>]*) font_scale="\w+" baseline_shift="\w+">`)
)

// colorless is the markup of a label as the view takes it: without colours
// and links, and with raised and lowered text, which text views do not know,
// only in its size.
func (t *listText) colorless(markup string) string {
	markup = colors.ReplaceAllString(linkTags.ReplaceAllString(markup, ""), "")
	markup = raises.ReplaceAllString(raised.ReplaceAllString(markup, Look{Script: "sub"}.span()), "</span>")
	if !scripts.MatchString(markup) {
		return markup
	}
	width := func(markup string) float64 {
		l := t.view.CreatePangoLayout("")
		l.SetMarkup(markup)
		w, _ := l.Size()
		return float64(w)
	}
	// Pango makes only text after other text as small as it is in a sentence.
	const before, digits = "x", "0000000000"
	usual := max(width(before+digits)-width(before), 1)
	return scripts.ReplaceAllStringFunc(markup, func(span string) string {
		return fmt.Sprintf(`<span size="%.1f%%"%s>`, (width(before+span+digits+"</span>")-width(before))*100/usual, scripts.FindStringSubmatch(span)[1])
	})
}

// place puts the text of the view where the labels have it.
func (t *listText) place() {
	t.fill()
	if t.placed || t.view.Width() == 0 {
		return
	}
	t.placed = true
	bottom := 0 // where the lines of the view so far end
	for _, it := range t.items {
		at, ok := it.label.ComputeBounds(t.view)
		if !ok {
			return
		}
		w := 0
		if it.marker != "" {
			marker := t.view.CreatePangoLayout(it.marker + " ")
			scale := fitting(marker, it.label.Layout())
			it.mark.SetObjectProperty("scale", scale)
			marker.SetMarkup(fmt.Sprintf(`<span size="%.1f%%">%s </span>`, scale*100, glib.MarkupEscapeText(it.marker)))
			w, _ = marker.PixelSize()
		}
		x := int(math.Round(float64(at.X())))
		right := t.view.Width() - x - it.label.Width() - 1
		if !it.label.Layout().IsWrapped() {
			// It may not wrap here for being a little wider.
			if right -= 2; it.label.Justify() == gtk.JustifyLeft {
				right = 0
			}
		}
		_, down := it.label.LayoutOffsets()
		above := max(int(math.Round(float64(at.Y())))+down-bottom, 0)
		bottom += above + viewHeight(it.label.Layout())
		set := func(tag *gtk.TextTag, left, indent, above int) {
			tag.SetObjectProperty("left-margin", max(left, 0))
			tag.SetObjectProperty("right-margin", max(right, 0))
			// The lines after the first are further in by a negative indent.
			tag.SetObjectProperty("indent", indent)
			tag.SetObjectProperty("pixels-above-lines", above)
			tag.SetObjectProperty("justification", it.label.Justify())
		}
		set(it.first, x-w, -w, above)
		set(it.rest, x, 0, 0)
	}
}

// fitting is the size, up to 1, at which marker does not make the first line
// of text higher: small text has a lower line than its marker.
func fitting(marker, text *pango.Layout) float64 {
	_, m := marker.LineReadonly(0).Extents()
	_, l := text.LineReadonly(0).Extents()
	// Extents start at the baseline.
	return min(1, float64(l.Y())/float64(m.Y()), float64(l.Y()+l.Height())/float64(m.Y()+m.Height()))
}

// viewHeight is how high (px) a text view shows the text of layout: it rounds
// the height of every paragraph.
func viewHeight(layout *pango.Layout) int {
	sum, part := 0, 0
	round := func() {
		sum += (part + pango.SCALE/2) / pango.SCALE
		part = 0
	}
	for _, line := range layout.LinesReadonly() {
		if line.IsParagraphStart() {
			round()
		}
		_, logical := line.Extents()
		part += logical.Height()
	}
	round()
	return sum
}
