package channeltree

import (
	"fmt"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// TestGTKTreeLinesFadeInsideALitRow: inside the visible area of a row that
// is hovered, selected or a drop target, every piece of line is drawn at a
// quarter of its strength; outside it (the gap between the rows, the other
// rows) at full strength; and at full strength again once the row is no
// longer lit.
func TestGTKTreeLinesFadeInsideALitRow(t *testing.T) {
	needGTK(t)
	appStyle(t, "")
	st := settings.NewMemory()
	st.SetTreeLines(true)
	tree, _, _ := linesTree(t, st)
	waitFor(t, "the lines laid out", func() bool {
		a := tree.userRows[3].lines.area
		return a != nil && a.Width() > 0
	})

	// strength is how far, at (x, y) or a pixel beside it, the line stands
	// out from the row's colour 5 px further in, both laid over white
	// (main loop only; the pixels carry their alpha unmultiplied).
	overWhite := func(c [4]byte) [3]int {
		var o [3]int
		for i := range o {
			o[i] = (int(c[i])*int(c[3]) + 255*(255-int(c[3]))) / 255
		}
		return o
	}
	strength := func(px rendertest.Pixels, x, y int) int {
		r, _ := px.AtWidget(x+5, y)
		ref := overWhite(r)
		best := 0
		for dx := -1; dx <= 1; dx++ {
			p, _ := px.AtWidget(x+dx, y)
			c := overWhite(p)
			d := 0
			for i := range c {
				d += abs(c[i] - ref[i])
			}
			best = max(best, d)
		}
		return best
	}
	// spots are places on the lines (main loop only): Root's line beside
	// Games, Lobby's line beside al, in the gap next to al, and beside me.
	type spots struct{ games, al, gap, me int }
	look := func() (spots, bool) {
		var s spots
		root, ok1 := tree.channelRows[0].chevron.ComputeBounds(tree.list)
		lobby, ok2 := tree.channelRows[1].chevron.ComputeBounds(tree.list)
		games, ok3 := tree.channelRows[2].root.ComputeBounds(tree.list)
		al, ok4 := tree.userRows[3].root.ComputeBounds(tree.list)
		me, ok5 := tree.userRows[1].root.ComputeBounds(tree.list)
		px, ok6 := rendertest.Draw(tree.list)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || al.Height() == 0 {
			return s, false
		}
		rx := int(root.X() + root.Width()/2)
		lx := int(lobby.X() + lobby.Width()/2)
		quarter := func(top, h float32) int { return int(top + h/4) }
		gap := int(al.Y()) - 1 // the gap above al
		if me.Y() > al.Y() {
			gap = int(al.Y()+al.Height()) + 1 // the gap below al
		}
		s.games = strength(px, rx, quarter(games.Y(), games.Height()))
		s.al = strength(px, lx, quarter(al.Y(), al.Height()))
		s.gap = strength(px, lx, gap)
		s.me = strength(px, lx, quarter(me.Y(), me.Height()))
		return s, true
	}
	// settled waits until the list draws the same twice in a row
	// (libadwaita fades the row's colour in and out).
	settled := func(what string) spots {
		t.Helper()
		var s, prev spots
		var ok bool
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			onMain(func() { s, ok = look() })
			if ok && s == prev {
				return s
			}
			prev = s
		}
		t.Fatalf("%s: the list not drawn steadily", what)
		return s
	}
	full := settled("nothing lit")
	if full.games == 0 || full.al == 0 || full.gap == 0 || full.me == 0 {
		t.Fatalf("a line is missing: %+v", full)
	}
	// faint: about a quarter of the full strength (rounding of a faint
	// colour on the row's tint allowed for), yet still there.
	faint := func(what string, got, want int) {
		t.Helper()
		if got == 0 || float64(got) < 0.15*float64(want) || float64(got) > 0.4*float64(want) {
			t.Errorf("%s: the line stands out by %d, want about a quarter of %d", what, got, want)
		}
	}
	same := func(what string, got, want int) {
		t.Helper()
		if abs(got-want) > max(2, want/10) {
			t.Errorf("%s: the line stands out by %d, want its full %d", what, got, want)
		}
	}
	state := func(flags gtk.StateFlags) {
		onMain(func() {
			w := gtk.BaseWidget(tree.userRows[3].root)
			w.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagSelected)
			w.SetStateFlags(flags, false)
		})
	}

	for _, tt := range []struct {
		name  string
		flags gtk.StateFlags
	}{
		{"al hovered", gtk.StateFlagPrelight},
		{"al selected", gtk.StateFlagSelected},
		{"al hovered and selected", gtk.StateFlagPrelight | gtk.StateFlagSelected},
	} {
		state(tt.flags)
		s := settled(tt.name)
		faint(tt.name+", beside al", s.al, full.al)
		same(tt.name+", in the gap next to al", s.gap, full.gap)
		same(tt.name+", beside me", s.me, full.me)
		same(tt.name+", beside Games", s.games, full.games)
	}
	state(0)
	s := settled("al no longer lit")
	same("al no longer lit, beside al", s.al, full.al)

	// libadwaita colours a hovered row only where it can be activated, and
	// one whose menu is open.
	onMain(func() { tree.userRows[3].root.SetActivatable(false) })
	state(gtk.StateFlagPrelight)
	s = settled("al hovered, not activatable")
	same("al hovered, not activatable, beside al", s.al, full.al)
	state(0)
	onMain(func() { tree.userRows[3].root.SetActivatable(true) })
	onMain(func() { tree.userRows[3].root.AddCSSClass("has-open-popup") })
	s = settled("al with its menu open")
	faint("al with its menu open, beside al", s.al, full.al)
	onMain(func() { tree.userRows[3].root.RemoveCSSClass("has-open-popup") })
	s = settled("al's menu closed")
	same("al's menu closed, beside al", s.al, full.al)

	for _, class := range []string{"drop-target", "drop-target-maybe"} {
		onMain(func() { tree.channelRows[2].root.AddCSSClass(class) })
		s := settled(class)
		faint(fmt.Sprintf("Games a %s, beside Games", class), s.games, full.games)
		same(fmt.Sprintf("Games a %s, beside al", class), s.al, full.al)
		onMain(func() { tree.channelRows[2].root.RemoveCSSClass(class) })
		s = settled(class + " gone")
		same(fmt.Sprintf("Games no longer a %s, beside Games", class), s.games, full.games)
	}
}

// TestGTKTreeLinesFadeWhereTheRowAboveReaches: where rows touch, the piece
// of line the row above draws below itself lies inside the lit row below
// and is faint like the row's own.
func TestGTKTreeLinesFadeWhereTheRowAboveReaches(t *testing.T) {
	needGTK(t)
	appStyle(t, ".navigation-sidebar > row { margin-bottom: 0; }")
	st := settings.NewMemory()
	st.SetTreeLines(true)
	tree, _, _ := linesTree(t, st)
	// top is the line's colour on me's first pixel row (al lies above
	// me), under Lobby's chevron, and the row's colour beside it (main
	// loop only).
	top := func() (line, row [4]byte, ok bool) {
		lobby, ok1 := tree.channelRows[1].chevron.ComputeBounds(tree.list)
		al, ok2 := tree.userRows[3].root.ComputeBounds(tree.list)
		me, ok3 := tree.userRows[1].root.ComputeBounds(tree.list)
		px, ok4 := rendertest.Draw(tree.list)
		if !ok1 || !ok2 || !ok3 || !ok4 || al.Height() == 0 {
			return line, row, false
		}
		if al.Y()+al.Height() != me.Y() {
			t.Errorf("al (%v+%v) does not end where me (%v) begins", al.Y(), al.Height(), me.Y())
			return line, row, false
		}
		x, y := int(lobby.X()+lobby.Width()/2), int(me.Y())
		row, _ = px.AtWidget(x+5, y)
		for dx := -1; dx <= 1; dx++ {
			if c, _ := px.AtWidget(x+dx, y); c != row {
				line = c
			}
		}
		return line, row, true
	}
	var full [4]byte
	waitFor(t, "the line on me's first pixel row", func() bool {
		l, r, ok := top()
		full = l
		return ok && l != r
	})
	onMain(func() { gtk.BaseWidget(tree.userRows[1].root).SetStateFlags(gtk.StateFlagPrelight, false) })
	waitFor(t, "the line on me's first pixel row faint like the rest of me's", func() bool {
		l, r, ok := top()
		// Faint: the line's alpha above the row's is a quarter of the
		// full line's.
		return ok && l != r && int(l[3])-int(r[3]) < int(full[3])/2
	})
}
