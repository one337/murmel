package channeltree

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

// filterField is the button beside the search field, the popover it opens
// to put a filter together, and the tags below that show the filter.
type filterField struct {
	button *gtk.MenuButton
	tags   *adw.WrapBox
	add    *gtk.Button
	reset  *gtk.Button
	list   *gtk.Box // the conditions
	rows   []*conditionRow
	checks []*filterCheck
	inside *gtk.CheckButton
	scroll *gtk.ScrolledWindow // around everything above inside
	fit    func()              // keeps the popover in the window
	// columns keep the fields of all conditions in line.
	columns [3]*gtk.SizeGroup
	changed func(filter)
	quiet   bool // several parts are being set at once
	shown   filter
}

// filterCheck is a check button and the part of the filter it sets.
type filterCheck struct {
	*gtk.CheckButton
	on func(*filter) *bool
}

// conditionRow is one condition to put together, with the word that joins
// it to the one before.
type conditionRow struct {
	box    *gtk.Box
	and    *gtk.Label
	fields [2]*gtk.DropDown // comparison, quantity
	number *gtk.Entry
	n      int
}

const maxFilterNumber = 999

func newFilterField(changed func(filter)) *filterField {
	f := &filterField{changed: changed, tags: adw.NewWrapBox(), list: gtk.NewBox(gtk.OrientationVertical, 6)}
	for i := range f.columns {
		f.columns[i] = gtk.NewSizeGroup(gtk.SizeGroupHorizontal)
	}
	f.tags.SetChildSpacing(6)
	f.tags.SetLineSpacing(6)
	f.tags.SetVisible(false)

	title := gtk.NewLabel(i18n.Tr("Channels with"))
	title.AddCSSClass("heading")
	title.SetXAlign(0)
	title.SetHExpand(true)
	f.reset = gtk.NewButtonWithLabel(i18n.Tr("Reset"))
	f.reset.AddCSSClass("flat")
	f.reset.ConnectClicked(func() { f.set(filter{}) })
	head := gtk.NewBox(gtk.OrientationHorizontal, 6)
	head.Append(title)
	head.Append(f.reset)

	plus := adw.NewButtonContent()
	plus.SetIconName("list-add-symbolic")
	plus.SetLabel(i18n.Tr("Add Condition"))
	f.add = gtk.NewButton()
	f.add.SetChild(plus)
	f.add.AddCSSClass("flat")
	f.add.SetHAlign(gtk.AlignStart)
	f.add.ConnectClicked(func() {
		r := f.addRow(condition{moreThan, 0, people})
		f.apply()
		r.number.GrabFocus()
	})

	also := gtk.NewLabel(i18n.Tr("Also"))
	also.AddCSSClass("heading")
	also.SetXAlign(0)
	panel := gtk.NewBox(gtk.OrientationVertical, 8)
	panel.AddCSSClass("filter-panel")
	panel.Append(head)
	panel.Append(f.list)
	panel.Append(f.add)
	panel.Append(also)
	checks := gtk.NewBox(gtk.OrientationVertical, 2)
	for _, c := range filterChecks() {
		b := &filterCheck{gtk.NewCheckButtonWithLabel(c.name), c.on}
		b.ConnectToggled(f.apply)
		f.checks = append(f.checks, b)
		checks.Append(b)
	}
	panel.Append(checks)
	note := gtk.NewLabel(i18n.Tr("Only channels that meet all of this stay."))
	note.AddCSSClass("caption")
	note.AddCSSClass("dimmed")
	note.SetXAlign(0)
	note.SetWrap(true)
	note.SetMaxWidthChars(30)
	panel.Append(note)

	// The scroll bar stays visible, and the last check button below it.
	scroll := gtk.NewScrolledWindow()
	f.scroll = scroll
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetOverlayScrolling(false)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetPropagateNaturalWidth(true)
	scroll.SetVExpand(true)
	scroll.SetChild(panel)
	insideText := gtk.NewLabel(i18n.Tr("Show subchannels of the results"))
	insideText.SetXAlign(0)
	insideText.SetWrap(true)
	f.inside = gtk.NewCheckButton()
	f.inside.SetChild(insideText)
	f.inside.AddCSSClass("filter-inside")
	f.inside.ConnectToggled(f.apply)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(scroll)
	box.Append(gtk.NewSeparator(gtk.OrientationHorizontal))
	box.Append(f.inside)
	pop := gtk.NewPopover()
	pop.AddCSSClass("filter-popover")
	pop.SetChild(box)

	f.button = gtk.NewMenuButton()
	f.button.SetIconName("murmel-filter-symbolic")
	f.button.SetTooltipText(i18n.Tr("Filter Channels (Ctrl+Shift+F)"))
	f.button.SetPopover(pop)
	f.keepInWindow(pop)
	// While it is open, the window does not get its shortcuts.
	keys := gtk.NewShortcutController()
	keys.AddShortcut(gtk.NewShortcut(gtk.NewKeyvalTrigger(gdk.KEY_f, gdk.ControlMask), gtk.NewNamedAction("win.find-channel")))
	keys.AddShortcut(gtk.NewShortcut(gtk.NewKeyvalTrigger(gdk.KEY_f, gdk.ControlMask|gdk.ShiftMask), gtk.NewNamedAction("win.filter-channels")))
	pop.AddController(keys)
	f.reset.SetSensitive(false)
	return f
}

// keepInWindow keeps pop inside the window: at most as high as there is
// room for below the button, the rest scrolls, and moved sideways as far
// as needed.
func (f *filterField) keepInWindow(pop *gtk.Popover) {
	f.fit = func() {
		root := f.button.Root()
		if root == nil || !pop.Visible() {
			return
		}
		win := gtk.BaseWidget(root)
		at, ok := f.button.ComputePoint(win, graphene.NewPointAlloc().Init(float32(f.button.Width())/2, float32(f.button.Height())))
		if !ok {
			return
		}
		_, all, _, _ := pop.Measure(gtk.OrientationVertical, -1)
		_, scrolled, _, _ := f.scroll.Measure(gtk.OrientationVertical, -1)
		_, content, _, _ := gtk.BaseWidget(f.scroll.Child()).Measure(gtk.OrientationVertical, -1)
		height := max(1, win.Height()-int(at.Y())-(all-scrolled))
		// A scroll bar that is always there has its own room beside the
		// fields; one that comes when needed takes theirs.
		bar := gtk.PolicyNever
		if content > height {
			bar = gtk.PolicyAlways
		}
		if _, now := f.scroll.Policy(); now != bar {
			f.scroll.SetPolicy(gtk.PolicyNever, bar)
		}
		f.scroll.SetMaxContentHeight(height)
		_, width, _, _ := pop.Measure(gtk.OrientationHorizontal, -1)
		if shown, ok := gtk.BaseWidget(pop.FirstChild()).ComputeBounds(pop); ok {
			width -= 2 * int(shown.X()) // the shadow may be outside
		}
		left := int(at.X()) - width/2
		pop.SetOffset(max(min(left, win.Width()-width), 0)-left, 0)
		pop.Present() // an open one keeps its size otherwise
	}
	var surface *gdk.Surface
	var layout coreglib.SignalHandle
	pop.ConnectMap(func() {
		f.fit()
		if n := f.button.Native(); n != nil {
			surface = gdk.BaseSurface(n.Surface())
			layout = surface.ConnectLayout(func(int, int) { f.fit() })
		}
	})
	pop.ConnectUnmap(func() {
		if surface != nil {
			surface.HandlerDisconnect(layout)
			surface = nil
		}
	})
}

// filterChecks are the check buttons and what they set.
func filterChecks() []struct {
	name string
	on   func(*filter) *bool
} {
	return []struct {
		name string
		on   func(*filter) *bool
	}{
		// TRANSLATORS: Filter of the channel list: channels one may enter.
		{i18n.Tr("Can be entered"), func(f *filter) *bool { return &f.enter }},
		// TRANSLATORS: Filter of the channel list: channels one may speak in.
		{i18n.Tr("Speaking allowed"), func(f *filter) *bool { return &f.speak }},
		// TRANSLATORS: Filter of the channel list: channels whose password
		// one has not given.
		{i18n.Tr("Password needed"), func(f *filter) *bool { return &f.password }},
		// TRANSLATORS: Filter of the channel list: channels one listens in
		// on without being in them.
		{i18n.Tr("I am listening in"), func(f *filter) *bool { return &f.listening }},
	}
}

func named(w *gtk.Widget, name string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(name)})
}

// described tells screen readers what d chooses; its name is always the
// choice.
func described(d *gtk.DropDown, what string) {
	d.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(what)})
}

func (f *filterField) addRow(c condition) *conditionRow {
	r := &conditionRow{box: gtk.NewBox(gtk.OrientationVertical, 6), n: c.n}
	// TRANSLATORS: Joins two conditions of the channel list's filter.
	r.and = gtk.NewLabel(i18n.Tr("and"))
	r.and.AddCSSClass("caption")
	r.and.AddCSSClass("dimmed")
	r.and.SetXAlign(0)
	r.fields[0] = gtk.NewDropDownFromStrings([]string{i18n.Tr("more than"), i18n.Tr("fewer than"), i18n.Tr("exactly")})
	r.fields[0].SetSelected(uint(c.compare))
	described(r.fields[0], i18n.Tr("Comparison"))
	r.number = gtk.NewEntry()
	r.number.SetText(strconv.Itoa(c.n))
	r.number.SetMaxLength(3)
	r.number.SetWidthChars(3)
	r.number.SetMaxWidthChars(3)
	r.number.SetAlignment(1)
	r.number.SetInputPurpose(gtk.InputPurposeDigits)
	named(&r.number.Widget, i18n.Tr("Number"))
	// TRANSLATORS: After a comparison and a number, in the filter of the
	// channel list: "more than 5 people", "fewer than 3 free places".
	r.fields[1] = gtk.NewDropDownFromStrings([]string{i18n.Tr("people"), i18n.Tr("free places")})
	r.fields[1].SetSelected(uint(c.what))
	described(r.fields[1], i18n.Tr("What is counted"))
	remove := gtk.NewButtonFromIconName("window-close-symbolic")
	remove.AddCSSClass("flat")
	remove.AddCSSClass("circular")
	remove.SetTooltipText(i18n.Tr("Remove Condition"))
	remove.SetVAlign(gtk.AlignCenter)

	for i, w := range []gtk.Widgetter{r.fields[0], r.number, r.fields[1]} {
		f.columns[i].AddWidget(w)
	}
	// With large text the line wraps.
	line := adw.NewWrapBox()
	line.SetChildSpacing(4)
	line.SetLineSpacing(4)
	last := gtk.NewBox(gtk.OrientationHorizontal, 4)
	last.Append(r.fields[1])
	last.Append(remove)
	line.Append(r.fields[0])
	line.Append(r.number)
	line.Append(last)
	r.box.Append(r.and)
	r.box.Append(line)

	for _, d := range r.fields {
		coreglib.BaseObject(d).NotifyProperty("selected", f.apply)
	}
	remove.ConnectClicked(func() { f.removeRow(r) })
	r.number.ConnectChanged(func() { f.numberTyped(r) })
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if state&gtk.AcceleratorGetDefaultModMask() != 0 {
			return false
		}
		switch keyval {
		case gdk.KEY_Up, gdk.KEY_KP_Up:
			r.step(1)
		case gdk.KEY_Down, gdk.KEY_KP_Down:
			r.step(-1)
		default:
			return false
		}
		return true
	})
	r.number.AddController(keys)
	focus := gtk.NewEventControllerFocus()
	// A field left empty shows the number that still counts.
	focus.ConnectLeave(func() { r.show() })
	r.number.AddController(focus)

	f.rows = append(f.rows, r)
	f.list.Append(r.box)
	f.joinRows()
	return r
}

// step changes the number with the arrow keys.
func (r *conditionRow) step(by int) {
	r.number.SetText(strconv.Itoa(min(max(r.n+by, 0), maxFilterNumber)))
	r.number.SetPosition(-1)
}

func (r *conditionRow) show() {
	if s := strconv.Itoa(r.n); r.number.Text() != s {
		r.number.SetText(s)
	}
}

// numberTyped takes the digits of what was typed or pasted; an empty field
// changes nothing.
func (f *filterField) numberTyped(r *conditionRow) {
	text := r.number.Text()
	digits := strings.Map(func(c rune) rune {
		if c < '0' || c > '9' {
			return -1
		}
		return c
	}, text)
	if digits != text {
		r.number.SetText(digits)
		return
	}
	if n, err := strconv.Atoi(digits); err == nil {
		r.n = n
		f.apply()
	}
}

func (f *filterField) removeRow(r *conditionRow) {
	i := slices.Index(f.rows, r)
	if i < 0 {
		return
	}
	hadFocus := r.box.FocusChild() != nil
	for k, w := range []gtk.Widgetter{r.fields[0], r.number, r.fields[1]} {
		f.columns[k].RemoveWidget(w)
	}
	f.rows = slices.Delete(f.rows, i, i+1)
	f.list.Remove(r.box)
	f.joinRows()
	if hadFocus {
		f.add.GrabFocus()
	}
	f.apply()
}

// joinRows shows the "and" on every condition but the first, and makes room
// for all of them.
func (f *filterField) joinRows() {
	for i, r := range f.rows {
		r.and.SetVisible(i > 0)
	}
	f.list.SetVisible(len(f.rows) > 0)
	f.fit()
}

// filter is what the fields say.
func (f *filterField) filter() filter {
	out := filter{inside: f.inside.Active()}
	for _, r := range f.rows {
		out.conditions = append(out.conditions, condition{comparison(r.fields[0].Selected()), r.n, quantity(r.fields[1].Selected())})
	}
	for _, c := range f.checks {
		*c.on(&out) = c.Active()
	}
	return out
}

// set fills the fields with g.
func (f *filterField) set(g filter) {
	f.quiet = true
	for len(f.rows) > 0 {
		f.removeRow(f.rows[0])
	}
	for _, c := range g.conditions {
		f.addRow(c)
	}
	for _, c := range f.checks {
		c.SetActive(*c.on(&g))
	}
	f.inside.SetActive(g.inside)
	f.quiet = false
	f.apply()
}

// apply hands on what the fields say, and shows it below the search.
func (f *filterField) apply() {
	if f.quiet {
		return
	}
	now := f.filter()
	if now.equal(f.shown) {
		return
	}
	f.shown = now
	f.showTags(now)
	f.changed(now)
}

func (f *filterField) showTags(now filter) {
	hadFocus := f.tags.FocusChild() != nil
	for c := f.tags.FirstChild(); c != nil; c = f.tags.FirstChild() {
		f.tags.Remove(c)
	}
	for i, c := range now.conditions {
		f.addTag(c.short(), c.String(), func() {
			if i < len(f.rows) {
				f.removeRow(f.rows[i])
			}
		})
	}
	for i, c := range filterChecks() {
		if *c.on(&now) {
			f.addTag(c.name, c.name, func() { f.checks[i].SetActive(false) })
		}
	}
	f.tags.SetVisible(now.active())
	f.reset.SetSensitive(now.active() || now.inside)
	if now.active() {
		f.button.AddCSSClass("filter-on")
	} else {
		f.button.RemoveCSSClass("filter-on")
	}
	if hadFocus {
		if first := f.tags.FirstChild(); first != nil {
			gtk.BaseWidget(first).GrabFocus()
		} else {
			f.button.GrabFocus()
		}
	}
}

// addTag adds a tag that shows short, is read out as full and takes its
// part out of the filter.
func (f *filterField) addTag(short, full string, remove func()) {
	b := gtk.NewButton()
	b.AddCSSClass("filter-tag")
	box := gtk.NewBox(gtk.OrientationHorizontal, 4)
	box.Append(gtk.NewLabel(short))
	box.Append(gtk.NewImageFromIconName("window-close-symbolic"))
	b.SetChild(box)
	// TRANSLATORS: %s is a part of the channel list's filter, like "more
	// than 5 people".
	text := fmt.Sprintf(i18n.Tr("Remove filter: %s"), full)
	b.SetTooltipText(text)
	named(&b.Widget, text)
	b.ConnectClicked(remove)
	f.tags.Append(b)
}

// short is the condition as its tag shows it.
func (c condition) short() string {
	count := i18n.TrN("%d person", "%d people", c.n)
	if c.what == freePlaces {
		count = i18n.TrN("%d free place", "%d free places", c.n)
	}
	return [...]string{"> ", "< ", "= "}[c.compare] + fmt.Sprintf(count, c.n)
}

// String is the condition written out.
func (c condition) String() string {
	var s string
	switch {
	case c.what == people && c.compare == moreThan:
		s = i18n.TrN("more than %d person", "more than %d people", c.n)
	case c.what == people && c.compare == lessThan:
		s = i18n.TrN("fewer than %d person", "fewer than %d people", c.n)
	case c.what == people:
		s = i18n.TrN("exactly %d person", "exactly %d people", c.n)
	case c.compare == moreThan:
		s = i18n.TrN("more than %d free place", "more than %d free places", c.n)
	case c.compare == lessThan:
		s = i18n.TrN("fewer than %d free place", "fewer than %d free places", c.n)
	default:
		s = i18n.TrN("exactly %d free place", "exactly %d free places", c.n)
	}
	return fmt.Sprintf(s, c.n)
}
