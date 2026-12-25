package ui

import (
	"context"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/channeltree"
	"github.com/one337/murmel/internal/ui/clicktest"
)

// searchStandIn stands for the channel list's search.
type searchStandIn struct {
	on      bool
	in      bool // the field has the focus
	focused int
	closed  int
	opened  int
	told    func(bool)
}

func (s *searchStandIn) ShowSearch(on bool)            { s.on = on; s.told(on) }
func (s *searchStandIn) FocusSearch()                  { s.focused++; s.ShowSearch(true) }
func (s *searchStandIn) SearchFocused() bool           { return s.in }
func (s *searchStandIn) CloseSearch()                  { s.closed++; s.in = false; s.ShowSearch(false) }
func (s *searchStandIn) ToggleFilter()                 { s.opened++; s.ShowSearch(true) }
func (s *searchStandIn) OnSearchShown(f func(on bool)) { s.told = f }

// Ctrl+F finds the search field, and hides it when the focus is there; the
// menu entry shows and hides it; both only while connected and without a dialog.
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
		if got := menuEntries(newPrimaryMenuButton().MenuModel()); !slices.Contains(got, "Search and Filter Channels → win.channel-search") {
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
	onMain(func() { s.in = true })
	do("win.find-channel")
	check("Ctrl+F in the field", false, 2)
	do("win.find-channel")
	onMain(func() { s.in = true; p.app.window.split.SetShowContent(true) })
	do("win.find-channel")
	check("Ctrl+F from the other page", true, 4)
	do("win.channel-search")
	check("the menu entry", false, 4)
	do("win.channel-search")
	check("the menu entry again", true, 5)
	do("win.filter-channels")
	onMain(func() {
		if s.opened != 1 {
			t.Errorf("the filter opened %d times", s.opened)
		}
		if got := p.app.AccelsForAction("win.filter-channels"); !slices.Equal(got, []string{"<Shift><Control>f"}) {
			t.Errorf("keys of the filter %v", got)
		}
	})
	onMain(func() { openDialog(p.app) })
	do("win.find-channel")
	check("behind a dialog", true, 5)
	b.Emit(bus.Disconnected{})
	waitMain(t, "the end of the connection", func() bool { return !p.app.window.searchShown.Enabled() && !p.app.window.find.Enabled() })
}

// The keys themselves, in the window with the channel list: Ctrl+F goes to
// the field from anywhere and marks its text, and from the field it ends the
// search. Escape in the list ends it, too.
func TestGTKSearchKeysInTheWindow(t *testing.T) {
	needGTK(t)
	p, b := newPaneWindow(t)
	w := p.app.window
	var tree *channeltree.Tree
	onMain(func() {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		tree = channeltree.NewTree(ctx, b, w)
		w.Sidebar().Set(tree.Root())
		w.Sidebar().SetFocus(tree.FocusEntry)
		w.UseChannelSearch(tree)
	})
	b.Emit(bus.Connected{
		SelfSession: 1,
		Channels:    []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 1, Name: "Lounge"}},
		Users:       []bus.UserInfo{{Session: 1, Name: "Me"}},
	})
	waitMain(t, "the connection", func() bool { return w.connected && w.IsActive() && w.find.Enabled() })
	press := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	shown := func() bool { return w.searchShown.State().Boolean() }
	field := func() *gtk.Text {
		f, _ := w.Focus().(*gtk.Text)
		return f
	}

	onMain(func() { p.chat.GrabFocus() })
	press(clicktest.PressCtrl(clicktest.KeyF))
	waitMain(t, "the focus in the field", func() bool { return shown() && tree.SearchFocused() })
	press(clicktest.Press(clicktest.KeyR))
	waitMain(t, "the text", func() bool { return field() != nil && field().Text() == "r" })

	onMain(func() { p.chat.GrabFocus() })
	waitMain(t, "the focus to leave the field", func() bool { return !tree.SearchFocused() })
	press(clicktest.PressCtrl(clicktest.KeyF))
	waitMain(t, "the marked text", func() bool {
		if field() == nil {
			return false
		}
		from, to, marked := field().SelectionBounds()
		return shown() && marked && from == 0 && to == 1
	})

	press(clicktest.PressCtrl(clicktest.KeyF))
	waitMain(t, "the end of the search", func() bool { return !shown() && !tree.SearchFocused() })

	press(clicktest.PressCtrl(clicktest.KeyF))
	waitMain(t, "the search again", func() bool { return shown() && tree.SearchFocused() })
	onMain(func() { tree.FocusEntry() })
	waitMain(t, "the focus in the list", func() bool { return !tree.SearchFocused() })
	press(clicktest.Press(clicktest.KeyEscape))
	waitMain(t, "the end of the search from the list", func() bool { return !shown() })

	// Ctrl+Shift+F opens the filter and closes it again; the row stays.
	var popover *gtk.Popover
	press(clicktest.PressCtrlShift(clicktest.KeyF))
	waitMain(t, "the filter", func() bool {
		if !shown() || w.Focus() == nil {
			return false
		}
		popover, _ = gtk.BaseWidget(w.Focus()).Ancestor(gtk.GTypePopover).(*gtk.Popover)
		return popover != nil && popover.Mapped()
	})
	press(clicktest.PressCtrlShift(clicktest.KeyF))
	waitMain(t, "the filter to close", func() bool { return !popover.Mapped() && shown() })

	// Ctrl+F in the filter goes to the search field.
	press(clicktest.PressCtrlShift(clicktest.KeyF))
	waitMain(t, "the filter again", popover.Mapped)
	press(clicktest.PressCtrl(clicktest.KeyF))
	waitMain(t, "the focus back in the field", func() bool { return !popover.Mapped() && tree.SearchFocused() })
}
