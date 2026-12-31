package channeltree

import (
	"fmt"
	"unicode"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
)

// searchRow is the row above the list to search it with. Hidden, it has
// no effect.
type searchRow struct {
	row    *gtk.Box
	entry  *gtk.SearchEntry
	filter *filterField
	// none stands in for the list when nothing is found; reset on it ends
	// the filter if there are results without.
	none  *adw.StatusPage
	reset *gtk.Button
	// first is the row found first, which Enter in the entry chooses.
	first    rowID
	hasFirst bool
	marked   *gtk.ListBoxRow // as the first
	unmarked *gtk.ListBoxRow // the chat target, meanwhile
	waiting  bool            // to search until the rows are built
	focused  bool            // the entry has the focus
	// shown is called when the row is shown or hidden.
	shown func(bool)
}

func (t *Tree) newSearchRow() *searchRow {
	s := &searchRow{row: gtk.NewBox(gtk.OrientationVertical, 6), entry: gtk.NewSearchEntry(), none: adw.NewStatusPage()}
	s.row.AddCSSClass("channel-search")
	s.row.SetVisible(false)
	s.entry.SetHExpand(true)
	// TRANSLATORS: Placeholder of the search field above the channel list.
	s.entry.SetPlaceholderText(i18n.Tr("Channels and people"))
	s.entry.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Search channels and people"))})
	s.entry.ConnectSearchChanged(func() {
		// Until all rows are built, only Enter and Down do not wait.
		if s.waiting = t.parked.building && s.entry.Text() != ""; !s.waiting {
			t.searchFor(s.entry.Text())
		}
	})
	s.entry.ConnectActivate(func() {
		// Enter may come before the search for the last letters.
		t.searchFor(s.entry.Text())
		if row := t.firstFound(); row != nil {
			t.onActivate(row)
		}
	})
	s.entry.ConnectStopSearch(func() {
		if s.entry.Text() != "" {
			s.entry.SetText("")
			t.searchFor("")
			return
		}
		t.CloseSearch()
	})
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if keyval != gdk.KEY_Down && keyval != gdk.KEY_KP_Down || state&gtk.AcceleratorGetDefaultModMask() != 0 {
			return false
		}
		t.searchFor(s.entry.Text())
		return t.focusFound()
	})
	s.entry.AddController(keys)
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(func() { s.focused = true; t.markFirst() })
	focus.ConnectLeave(func() { s.focused = false; t.markFirst() })
	s.entry.AddController(focus)
	s.filter = newFilterField(t.filterBy)
	line := gtk.NewBox(gtk.OrientationHorizontal, 6)
	line.Append(s.entry)
	line.Append(s.filter.button)
	s.row.Append(line)
	s.row.Append(s.filter.tags)

	s.none.SetVisible(false)
	s.none.SetVExpand(true)
	s.none.SetIconName("system-search-symbolic")
	s.none.SetTitle(i18n.Tr("No Results"))
	s.none.AddCSSClass("compact")
	s.reset = gtk.NewButtonWithLabel(i18n.Tr("Reset Filter"))
	s.reset.AddCSSClass("pill")
	s.reset.SetHAlign(gtk.AlignCenter)
	s.reset.ConnectClicked(func() {
		s.entry.GrabFocus()
		s.filter.set(filter{})
	})
	s.none.SetChild(s.reset)
	return s
}

// OnSearchShown calls f whenever the search row is shown or hidden.
func (t *Tree) OnSearchShown(f func(bool)) { t.search.shown = f }

// ShowSearch shows or hides the search row. Hiding it ends the search and
// the filter; the filter comes back with the row.
func (t *Tree) ShowSearch(on bool) {
	if t.search.row.Visible() == on {
		return
	}
	t.search.row.SetVisible(on)
	t.search.filter.button.Popdown()
	if !on {
		t.search.entry.SetText("")
		t.searchFor("")
		t.model.setFilter(filter{})
	} else {
		t.model.setFilter(t.search.filter.filter())
		t.askForFilter()
	}
	// The rows that are not visible come or go.
	t.rebuildPending = true
	t.flushRebuild()
	if t.search.shown != nil {
		t.search.shown(on)
	}
}

// CloseSearch hides the search row and moves the focus to the list. A row
// that has it already keeps it: the channels above it are open then, and
// it is in view.
func (t *Tree) CloseSearch() {
	id, inList := t.focusedID()
	if inList {
		t.model.openAbove(id)
	}
	t.ShowSearch(false)
	if inList && t.anchor != nil {
		t.anchor.ensureFocus = true
	}
	t.FocusEntry()
}

// SearchFocused reports whether the search field has the focus.
func (t *Tree) SearchFocused() bool { return t.search.focused }

// focusedID is the row with the focus.
func (t *Tree) focusedID() (rowID, bool) {
	root := t.list.Root()
	if root == nil {
		return rowID{}, false
	}
	row := focusedRow(root.Focus(), t.list)
	if row == nil {
		return rowID{}, false
	}
	return t.rowIDOf(row)
}

// FocusSearch shows the search row and moves the focus to it; typing
// replaces the text of an earlier search.
func (t *Tree) FocusSearch() {
	t.cancelMove(false)
	t.ShowSearch(true)
	t.search.filter.button.Popdown()
	t.search.entry.GrabFocus()
	t.search.entry.SelectRegion(0, -1)
}

// ToggleFilter shows the search row and opens the filter, or closes it.
func (t *Tree) ToggleFilter() {
	if t.search.filter.button.Popover().Visible() {
		t.search.filter.button.Popdown()
		return
	}
	t.cancelMove(false)
	t.ShowSearch(true)
	t.search.filter.button.Popup()
}

// filterBy shows only the channels that pass f.
func (t *Tree) filterBy(f filter) {
	if !t.model.setFilter(f) {
		return
	}
	t.rebuildPending = true
	t.flushRebuild()
	t.askForFilter()
	if t.model.narrowed() {
		t.announceFound()
	}
}

// typeToSearch starts a search with a letter typed in the list.
func (t *Tree) typeToSearch(keys *gtk.EventControllerKey, keyval uint, mods gdk.ModifierType) bool {
	if !startsSearch(keyval, mods) || !t.model.hasRoot {
		return false
	}
	t.ShowSearch(true)
	text, ok := t.search.entry.Delegate().Cast().(*gtk.Text)
	if !ok {
		return false
	}
	text.GrabFocusWithoutSelecting()
	text.SetPosition(-1)
	return keys.Forward(text)
}

// startsSearch reports whether a key writes something, a dead key too.
func startsSearch(keyval uint, mods gdk.ModifierType) bool {
	r := rune(gdk.KeyvalToUnicode(keyval)) //nolint:gosec // a letter
	dead := keyval >= gdk.KEY_dead_grave && keyval <= gdk.KEY_dead_greek
	return mods&^gdk.ShiftMask == 0 && (dead || unicode.IsPrint(r) && r != ' ')
}

// searchFor shows what text finds.
func (t *Tree) searchFor(text string) {
	t.search.waiting = false
	if !t.model.setSearch(text) {
		return
	}
	t.rebuildPending = true
	t.flushRebuild()
	if t.model.searching() {
		t.announceFound()
	}
}

// showFound brings what depends on the search up to date: the row found
// first and the page shown when nothing is.
func (t *Tree) showFound() {
	s := t.search
	s.hasFirst = false
	if t.model.searching() {
		for _, e := range t.model.walk() {
			if t.model.isHit(e) {
				s.first, s.hasFirst = e.rowID(), true
				break
			}
		}
	}
	none := t.model.searching() && t.model.found().hits() == 0
	if none {
		without := 0
		if t.model.filter.active() {
			without = t.model.foundWithout()
		}
		if without > 0 {
			s.none.SetDescription(fmt.Sprintf(i18n.TrN("Without the filter there is %d result.", "Without the filter there are %d results.", without), without))
		} else {
			// TRANSLATORS: %s is what was searched for in the channel list.
			s.none.SetDescription(fmt.Sprintf(i18n.Tr("No channel and no person matches “%s”."), glib.MarkupEscapeText(s.entry.Text())))
		}
		s.reset.SetVisible(without > 0)
		if t.focusInTree() != nil {
			s.entry.GrabFocus()
		}
	}
	s.none.SetVisible(none)
	t.root.SetVisible(!none)
	t.markFirst()
}

// markFirst marks the row Enter in the search field chooses, while the
// field has the focus; meanwhile the chat target looks like any row.
func (t *Tree) markFirst() {
	s := t.search
	on := s.hasFirst && s.focused
	mark := func(on bool, was **gtk.ListBoxRow, now *gtk.ListBoxRow, class string) {
		if *was != nil {
			(*was).RemoveCSSClass(class)
			*was = nil
		}
		if on && now != nil {
			now.AddCSSClass(class)
			*was = now
		}
	}
	// Classes on the two rows: one on the list would have GTK style all of
	// its rows anew.
	mark(on, &s.marked, t.firstFound(), "found-first")
	var target *gtk.ListBoxRow
	if t.hasTarget {
		target = t.rowFor(t.target)
	}
	mark(on, &s.unmarked, target, "target-hidden")
}

// firstFound is the row found first (nil if none).
func (t *Tree) firstFound() *gtk.ListBoxRow {
	if !t.search.hasFirst {
		return nil
	}
	return t.rowFor(t.search.first)
}

// focusFound moves the focus from the search field to the list: to the
// row after the one found first, which is marked already.
func (t *Tree) focusFound() bool {
	if !t.model.searching() {
		return t.FocusEntry()
	}
	past := false
	for _, e := range t.model.walk() {
		if past && t.model.isHit(e) {
			if row := t.rowFor(e.rowID()); row != nil {
				return row.GrabFocus()
			}
		}
		past = past || t.search.hasFirst && e.rowID() == t.search.first
	}
	if row := t.firstFound(); row != nil {
		return row.GrabFocus()
	}
	return true
}

// announceFound tells screen readers how much was found, and the first.
func (t *Tree) announceFound() {
	s := t.search
	n := t.model.found().hits()
	msg := i18n.Tr("No Results")
	if !t.model.searching() {
		// TRANSLATORS: Read out by screen readers: how many channels pass
		// the filter.
		msg = fmt.Sprintf(i18n.TrN("%d channel", "%d channels", n), n)
	} else if s.hasFirst {
		name := t.model.users[s.first.id].Name
		if !s.first.user {
			name = t.model.channels[s.first.id].info.Name
		}
		// TRANSLATORS: Read out by screen readers: how many channels and
		// people were found, and the name of the first.
		msg = fmt.Sprintf(i18n.TrN("%d result: %s", "%d results, first: %s", n), n, name)
	}
	announce(s.entry, msg)
}

// foundPart is what is bold in a name: during a search only the part found,
// from and to 0 for none, otherwise all of it while the person speaks.
type foundPart struct {
	from, to  int
	speaking  bool
	searching bool
}

// show makes the part of label's text that text is found in bold.
func (p *foundPart) show(label *gtk.Label, text string) {
	now := foundPart{speaking: p.speaking, searching: text != ""}
	if text != "" {
		if from, to := match(label.Text(), text); from >= 0 {
			now.from, now.to = from, to
		}
	}
	p.become(label, now)
}

// speak makes all of label's text bold, except during a search.
func (p *foundPart) speak(label *gtk.Label, on bool) {
	now := *p
	now.speaking = on
	p.become(label, now)
}

func (p *foundPart) become(label *gtk.Label, now foundPart) {
	if now == *p {
		return
	}
	*p = now
	l := pango.NewAttrList()
	switch {
	case now.searching:
		l.Insert(pango.NewAttrWeight(pango.WeightNormal))
	case now.speaking:
		l.Insert(pango.NewAttrWeight(pango.WeightBold))
	}
	if now.to > 0 {
		bold := pango.NewAttrWeight(pango.WeightHeavy)
		bold.SetStartIndex(uint(now.from))
		bold.SetEndIndex(uint(now.to))
		l.Change(bold)
	}
	label.SetAttributes(l)
}

// refreshFound shows on the rows what was found of them, and dims the
// channels shown only for what is inside.
func (t *Tree) refreshFound() {
	for id, r := range t.channelRows {
		r.found.show(r.name, t.model.search.text)
		if on := t.model.dimmed(id); on != r.name.HasCSSClass("dimmed") {
			if on {
				r.name.AddCSSClass("dimmed")
			} else {
				r.name.RemoveCSSClass("dimmed")
			}
		}
	}
	for _, r := range t.userRows {
		r.found.show(r.name, t.model.search.text)
	}
	// One's own name is not bold then: its colour tells it apart.
	own := func(row *gtk.ListBoxRow) {
		if t.model.searching() {
			row.AddCSSClass("in-search")
		} else {
			row.RemoveCSSClass("in-search")
		}
	}
	if r, ok := t.userRows[t.model.self]; ok {
		own(r.root)
	}
	for k, r := range t.listenerRows {
		if k.session == t.model.self {
			own(r.root)
		}
	}
}
