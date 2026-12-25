package ui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// searchStandIn stands for the channel list's search.
type searchStandIn struct {
	on      bool
	focused int
	told    func(bool)
}

func (s *searchStandIn) ShowSearch(on bool)            { s.on = on; s.told(on) }
func (s *searchStandIn) FocusSearch()                  { s.focused++; s.ShowSearch(true) }
func (s *searchStandIn) OnSearchShown(f func(on bool)) { s.told = f }

// Ctrl+F finds the search field and never hides it, the menu entry shows
// and hides it; both only while connected and without a dialog.
func TestGTKSearchingTheChannelListFromTheWindow(t *testing.T) {
	needGTK(t)
	p, b := newPaneWindow(t)
	s := &searchStandIn{}
	do := func(action string) {
		onMain(func() { gtk.BaseWidget(p.app.window).ActivateAction(action, nil) })
	}
	check := func(what string, on bool, focused int) {
		t.Helper()
		onMain(func() {
			if s.on != on || s.focused != focused || p.app.window.searchShown.State().Boolean() != on {
				t.Errorf("%s: shown %v, checked %v, focused %d times; want %v, %d", what, s.on, p.app.window.searchShown.State().Boolean(), s.focused, on, focused)
			}
		})
	}
	onMain(func() {
		p.app.window.UseChannelSearch(s)
		if got := p.app.AccelsForAction("win.find-channel"); !slices.Equal(got, []string{"<Control>f"}) {
			t.Errorf("keys %v", got)
		}
		if got := menuEntries(newPrimaryMenuButton().MenuModel()); !slices.Contains(got, "Search Channels → win.channel-search") {
			t.Errorf("menu %v", got)
		}
	})
	do("win.find-channel")
	do("win.channel-search")
	check("not connected", false, 0)
	connect(t, p, b)
	onMain(func() {
		p.app.window.setCollapsed(true)
		p.app.window.split.SetShowContent(true)
	})
	do("win.find-channel")
	do("win.find-channel")
	check("Ctrl+F twice", true, 2)
	onMain(func() {
		if p.app.window.split.ShowContent() {
			t.Error("a narrow window does not show the list")
		}
	})
	do("win.channel-search")
	check("the menu entry", false, 2)
	do("win.channel-search")
	check("the menu entry again", true, 3)
	onMain(func() { openDialog(p.app) })
	do("win.find-channel")
	check("behind a dialog", true, 3)
	b.Emit(bus.Disconnected{})
	waitMain(t, "the end of the connection", func() bool { return !p.app.window.searchShown.Enabled() && !p.app.window.find.Enabled() })
}
