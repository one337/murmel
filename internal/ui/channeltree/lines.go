package channeltree

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/weakref"
)

// line is one piece of the tree lines left of a row, for one level above
// it.
type line uint8

const (
	// lineNone: the channel of this level has no more children below.
	lineNone line = iota
	// linePass: the line of a channel further up runs past the row.
	linePass
	// lineTee: the row's own channel's line, which goes on below it, with
	// a branch to the row.
	lineTee
	// lineEnd: the row is its channel's last child: the line ends in a
	// branch to the row.
	lineEnd
)

// rowGapPx is the room between two rows of the list (libadwaita's
// navigation-sidebar), which the lines bridge.
const rowGapPx = 2

// linesOf lists for every entry of walk (the rows in order) the lines left
// of it, one per level above it: the last is the line of the channel the
// row is in, the ones before it those of the channels further up.
func linesOf(walk []entry) [][]line {
	// last[i]: no later sibling (same depth before anything shallower).
	last := make([]bool, len(walk))
	var seen []bool
	for i := len(walk) - 1; i >= 0; i-- {
		d := walk[i].depth
		for len(seen) <= d {
			seen = append(seen, false)
		}
		last[i] = !seen[d]
		seen[d] = true
		for k := d + 1; k < len(seen); k++ {
			seen[k] = false
		}
	}
	out := make([][]line, len(walk))
	// ancestorLast[k]: whether the row at depth k the current row lies in
	// is its channel's last child.
	var ancestorLast []bool
	for i, e := range walk {
		d := e.depth
		if d > 0 {
			ls := make([]line, d)
			for c := 0; c < d-1; c++ {
				if c+1 < len(ancestorLast) && !ancestorLast[c+1] {
					ls[c] = linePass
				}
			}
			ls[d-1] = lineTee
			if last[i] {
				ls[d-1] = lineEnd
			}
			out[i] = ls
		}
		for len(ancestorLast) <= d {
			ancestorLast = append(ancestorLast, false)
		}
		ancestorLast[d] = last[i]
	}
	return out
}

// lineEndKind is where the branch to a row ends.
type lineEndKind uint8

const (
	// endChevron: before the row's chevron (a channel with something in
	// it).
	endChevron lineEndKind = iota
	// endName: before the channel's name (the chevron's place is empty).
	endName
	// endAvatar: before the avatar of a user or listener row.
	endAvatar
)

// rowLines draws the tree lines of one row. Its drawing area lies over
// the row's content (see rowContent), takes no input and no focus and is
// hidden from assistive technologies; it reaches rowGapPx below the row
// so that the lines run on to the next one.
type rowLines struct {
	host *gtk.Overlay
	area *gtk.DrawingArea
	// shown is what the area draws; the draw function holds it, not the
	// area or the row.
	shown *linesShown
}

// linesShown is what a row's lines show.
type linesShown struct {
	lines  []line
	end    lineEndKind
	person bool // a user or listener row: indented one level less
}

func (s *linesShown) equal(lines []line, end lineEndKind, person bool) bool {
	if s.end != end || s.person != person || len(s.lines) != len(lines) {
		return false
	}
	for i := range lines {
		if s.lines[i] != lines[i] {
			return false
		}
	}
	return true
}

// show shows lines (on) or hides them; the area is made when first shown.
func (r *rowLines) show(on bool, lines []line, end lineEndKind, person bool) {
	if !on {
		if r.area != nil {
			r.area.SetVisible(false)
		}
		return
	}
	if r.area == nil {
		r.shown = &linesShown{}
		r.area = newLinesArea(r.shown)
		r.host.AddOverlay(r.area)
	}
	if !r.area.Visible() {
		r.area.SetVisible(true)
	}
	if r.shown.equal(lines, end, person) {
		return
	}
	r.shown.lines = append(r.shown.lines[:0], lines...)
	r.shown.end, r.shown.person = end, person
	r.area.QueueDraw()
}

func newLinesArea(shown *linesShown) *gtk.DrawingArea {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkDrawingArea" id="area">
<property name="accessible-role">presentation</property></object></interface>`)
	area := b.GetObject("area").Cast().(*gtk.DrawingArea)
	area.AddCSSClass("tree-lines")
	area.SetCanTarget(false)
	area.SetCanFocus(false)
	area.SetFocusable(false)
	area.SetDrawFunc(func(area *gtk.DrawingArea, cr *cairo.Context, _, height int) {
		drawLines(area, cr, height, shown)
	})
	return area
}

// newLinesHost puts content into an overlay that can carry the row's lines
// (whose area is taller than the row, see placeLines).
func newLinesHost(content gtk.Widgetter) *gtk.Overlay {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkOverlay" id="host">
<property name="accessible-role">none</property></object></interface>`)
	host := b.GetObject("host").Cast().(*gtk.Overlay)
	host.SetChild(content)
	host.ConnectGetChildPosition(placeLines)
	return host
}

// placeLines gives the lines' area the row's width and its height plus
// the gap to the next row.
func placeLines(w gtk.Widgetter) (*gdk.Rectangle, bool) {
	host := gtk.BaseWidget(w).Parent()
	if host == nil {
		r := gdk.NewRectangle(0, 0, 0, 0)
		return &r, false
	}
	p := gtk.BaseWidget(host)
	r := gdk.NewRectangle(0, 0, p.Width(), p.Height()+rowGapPx)
	return &r, true
}

// drawLines draws shown in area, whose overlay holds the row's content box
// (its indent as margin, then the chevron or its empty place, then the
// name or the avatar). The positions come from that box when drawing: the
// line of the channel a row is in runs under that channel's chevron, which
// lies one indent before the row's own chevron place.
func drawLines(area *gtk.DrawingArea, cr *cairo.Context, height int, shown *linesShown) {
	if len(shown.lines) == 0 {
		return
	}
	parent := gtk.BaseWidget(area).Parent()
	if parent == nil {
		return
	}
	host, ok := coreglib.BaseObject(parent).Cast().(*gtk.Overlay)
	if !ok || host.Child() == nil {
		return
	}
	box := gtk.BaseWidget(host.Child())
	slot := box.FirstChild()
	if slot == nil {
		return
	}
	next := gtk.BaseWidget(slot).NextSibling()
	sb, ok := gtk.BaseWidget(slot).ComputeBounds(area)
	if !ok {
		return
	}
	dir := 1.0
	if area.Direction() == gtk.TextDirRTL {
		dir = -1
	}
	cx := float64(sb.X() + sb.Width()/2)
	// The row's own chevron place is at its depth; a user's or listener's
	// row is indented like its channel.
	own := len(shown.lines)
	if shown.person {
		own--
	}
	rowH := float64(height - rowGapPx)
	mid := float64(int(rowH/2)) + 0.5
	var end float64
	switch shown.end {
	case endChevron: // before the chevron's 16 px icon in the middle of its place
		end = cx - dir*(8+2)
	default: // before the name or the avatar
		gap := 4.0
		if shown.end == endAvatar {
			gap = 3
		}
		if next == nil {
			return
		}
		nb, ok := gtk.BaseWidget(next).ComputeBounds(area)
		if !ok {
			return
		}
		lead := float64(nb.X())
		if dir < 0 {
			lead = float64(nb.X() + nb.Width())
		}
		end = lead - dir*gap
	}

	strokeLines := func(alpha float64) {
		c := area.Color()
		cr.SetSourceRGBA(float64(c.Red()), float64(c.Green()), float64(c.Blue()), float64(c.Alpha())*alpha)
		cr.SetLineWidth(1)
		for i, l := range shown.lines {
			x := float64(int(cx-dir*float64(indentPerDepthPx*(own-i)))) + 0.5
			switch l {
			case linePass:
				cr.MoveTo(x, 0)
				cr.LineTo(x, float64(height))
			case lineTee:
				cr.MoveTo(x, 0)
				cr.LineTo(x, float64(height))
				cr.MoveTo(x, mid)
				cr.LineTo(end, mid)
			case lineEnd:
				cr.MoveTo(x, 0)
				cr.LineTo(x, mid)
				cr.LineTo(end, mid)
			}
		}
		cr.Stroke()
	}
	w, h := float64(area.Width()), float64(height)
	// Where the drag handle shows, it stands on a plate one pixel wider
	// than itself all round, and the lines end at the plate's edge: what
	// shows there is the row's own background, whatever its state.
	plate, hasPlate := (*graphene.Rect)(nil), false
	if shown.person {
		plate, hasPlate = handlePlate(area, slot)
	}
	clipPlate := func() {
		if !hasPlate {
			return
		}
		cr.NewPath()
		cr.Rectangle(0, 0, w, h)
		cr.Rectangle(float64(plate.X()-1), float64(plate.Y()-1), float64(plate.Width()+2), float64(plate.Height()+2))
		cr.SetFillRule(cairo.FillRuleEvenOdd)
		cr.Clip()
	}
	// Inside the visible area of a highlighted row (this one or a
	// neighbour the area reaches into) the lines are faint, so the row
	// stands out; outside it they are drawn as they are.
	lit := litRowsAround(area)
	cr.Save()
	if len(lit) > 0 {
		cr.NewPath()
		cr.Rectangle(0, 0, w, h)
		for _, r := range lit {
			roundedRect(cr, r)
		}
		cr.SetFillRule(cairo.FillRuleEvenOdd)
		cr.Clip()
	}
	clipPlate()
	strokeLines(1)
	cr.Restore()
	for _, r := range lit {
		cr.Save()
		cr.NewPath()
		roundedRect(cr, r)
		cr.SetFillRule(cairo.FillRuleWinding)
		cr.Clip()
		clipPlate()
		strokeLines(litLineAlpha)
		cr.Restore()
	}
}

// litLineAlpha is how strong the lines are inside a highlighted row,
// relative to elsewhere.
const litLineAlpha = 0.25

// rowRadiusPx is the corner radius of a row of libadwaita's
// navigation-sidebar list, inside which a highlighted row's colour shows.
const rowRadiusPx = 9

// rowLit reports whether row shows its highlight, as libadwaita's
// navigation-sidebar style and data/style.css colour it: selected,
// hovered, pressed or with its menu open where it can be activated, or a
// drop target while a user is dragged.
func rowLit(row *gtk.Widget) bool {
	f := row.StateFlags()
	switch {
	case f&gtk.StateFlagSelected != 0:
		return true
	case row.HasCSSClass("activatable") &&
		(f&(gtk.StateFlagPrelight|gtk.StateFlagActive) != 0 || row.HasCSSClass("has-open-popup")):
		return true
	}
	return row.HasCSSClass("drop-target") || row.HasCSSClass("drop-target-maybe")
}

// litRowsAround returns, in area's coordinates, the bounds of the
// highlighted rows among area's own row and the rows before and after it
// (area reaches into the gap between rows).
func litRowsAround(area *gtk.DrawingArea) []*graphene.Rect {
	row := area.Ancestor(gtk.GTypeListBoxRow)
	if row == nil {
		return nil
	}
	own := gtk.BaseWidget(row)
	var out []*graphene.Rect
	for _, r := range []gtk.Widgetter{nextRow(own, true), row, nextRow(own, false)} {
		if r == nil {
			continue
		}
		w := gtk.BaseWidget(r)
		if !w.Visible() || !rowLit(w) {
			continue
		}
		if b, ok := w.ComputeBounds(area); ok {
			out = append(out, b)
		}
	}
	return out
}

// roundedRect adds r with the rows' rounded corners to cr's path.
func roundedRect(cr *cairo.Context, r *graphene.Rect) {
	x, y, w, h := float64(r.X()), float64(r.Y()), float64(r.Width()), float64(r.Height())
	rad := min(rowRadiusPx, w/2, h/2)
	cr.NewSubPath()
	cr.Arc(x+w-rad, y+rad, rad, -math.Pi/2, 0)
	cr.Arc(x+w-rad, y+h-rad, rad, 0, math.Pi/2)
	cr.Arc(x+rad, y+h-rad, rad, math.Pi/2, math.Pi)
	cr.Arc(x+rad, y+rad, rad, math.Pi, 3*math.Pi/2)
	cr.ClosePath()
}

// handlePlate returns the bounds, in area's coordinates, of the drag
// handle's icon in slot (a user row's chevron place) while the handle shows: the
// user can be moved and the row is hovered or selected, as data/style.css
// shows it.
func handlePlate(area *gtk.DrawingArea, slot gtk.Widgetter) (*graphene.Rect, bool) {
	row := area.Ancestor(gtk.GTypeListBoxRow)
	if row == nil || gtk.BaseWidget(row).StateFlags()&(gtk.StateFlagPrelight|gtk.StateFlagSelected) == 0 {
		return nil, false
	}
	for c := gtk.BaseWidget(slot).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		if !w.HasCSSClass("user-drag-handle") || !w.HasCSSClass("movable") {
			continue
		}
		// The handle fills the chevron's place; its icon, at its
		// natural size, lies in the middle.
		b, ok := w.ComputeBounds(area)
		if !ok {
			return nil, false
		}
		_, iw, _, _ := w.Measure(gtk.OrientationHorizontal, -1)
		_, ih, _, _ := w.Measure(gtk.OrientationVertical, -1)
		x := b.X() + float32(int(b.Width()-float32(iw))/2)
		y := b.Y() + float32(int(b.Height()-float32(ih))/2)
		return graphene.RectAlloc().Init(x, y, float32(iw), float32(ih)), true
	}
	return nil, false
}

// redrawWhenLit draws the lines of row and of the rows before and after
// it again when row's highlight may have changed (see rowLit): the lines
// inside the highlight are faint, and the handle's plate shows with it.
// The closures hold row only weakly (see internal/ui/weakref).
func redrawWhenLit(row *gtk.ListBoxRow) {
	self := weakref.New(row)
	const shows = gtk.StateFlagPrelight | gtk.StateFlagSelected | gtk.StateFlagActive
	row.ConnectStateFlagsChanged(func(prev gtk.StateFlags) {
		self.Do(func(row *gtk.ListBoxRow) {
			if (row.StateFlags()^prev)&shows != 0 {
				redrawLinesAround(row)
			}
		})
	})
	coreglib.BaseObject(row).NotifyProperty("css-classes", func() {
		self.Do(redrawLinesAround)
	})
}

// redrawLinesAround draws the lines of row and its neighbours again.
func redrawLinesAround(row *gtk.ListBoxRow) {
	w := gtk.BaseWidget(row)
	for _, r := range []gtk.Widgetter{nextRow(w, true), row, nextRow(w, false)} {
		if a := linesAreaOf(r); a != nil && a.Visible() {
			a.QueueDraw()
		}
	}
}

// linesAreaOf returns the drawing area of row's lines, if it has one: row
// holds the wrapper of rowContent, whose overlay carries the area.
func linesAreaOf(row gtk.Widgetter) *gtk.DrawingArea {
	if row == nil {
		return nil
	}
	lr, ok := coreglib.BaseObject(row).Cast().(*gtk.ListBoxRow)
	if !ok || lr.Child() == nil {
		return nil
	}
	for c := gtk.BaseWidget(lr.Child()).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		host, ok := coreglib.BaseObject(c).Cast().(*gtk.Overlay)
		if !ok {
			continue
		}
		for o := gtk.BaseWidget(host).FirstChild(); o != nil; o = gtk.BaseWidget(o).NextSibling() {
			if a, ok := coreglib.BaseObject(o).Cast().(*gtk.DrawingArea); ok && gtk.BaseWidget(a).HasCSSClass("tree-lines") {
				return a
			}
		}
	}
	return nil
}

// redraw draws the lines again where they are shown.
func (r *rowLines) redraw() {
	if r.area != nil && r.area.Visible() {
		r.area.QueueDraw()
	}
}

// setLines shows the tree lines or hides them.
func (t *Tree) setLines(on bool) {
	if t.lines == on {
		return
	}
	t.lines = on
	t.refreshLines()
}

// refreshLines brings every row's lines in line with the rows the list
// shows, in their order and with their indent (which may lag behind the
// model while a rebuild waits for a drag or a menu).
func (t *Tree) refreshLines() {
	if !t.lines && !t.linesMade {
		return
	}
	type shownRow struct {
		lines  *rowLines
		end    lineEndKind
		person bool
	}
	ids := t.rowIdentities()
	var rows []shownRow
	var walk []entry
	for c := t.list.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		id, ok := ids[coreglib.BaseObject(c).Native()]
		if !ok {
			continue
		}
		switch {
		case id.listener:
			if r, ok := t.listenerRows[listenerKey{id.id, id.channel}]; ok {
				rows = append(rows, shownRow{&r.lines, endAvatar, true})
				walk = append(walk, entry{kind: entryListener, depth: r.depth + 1})
			}
		case id.user:
			if r, ok := t.userRows[id.id]; ok {
				rows = append(rows, shownRow{&r.lines, endAvatar, true})
				walk = append(walk, entry{kind: entryUser, depth: r.depth + 1})
			}
		default:
			if r, ok := t.channelRows[id.id]; ok {
				end := endName
				if r.kids {
					end = endChevron
				}
				rows = append(rows, shownRow{&r.lines, end, false})
				walk = append(walk, entry{kind: entryChannel, depth: r.depth})
			}
		}
	}
	var lines [][]line
	if t.lines {
		lines = linesOf(walk)
		t.linesMade = true
	}
	for i, r := range rows {
		var ls []line
		if t.lines {
			ls = lines[i]
		}
		r.lines.show(t.lines, ls, r.end, r.person)
	}
}
