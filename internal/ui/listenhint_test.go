package ui

import (
	"slices"
	"sync"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// The channels one listens in on, in the server's order, with their
// names; unknown channels and other users' listening are left out.
func TestListenedChannels(t *testing.T) {
	st := bus.State{
		SelfSession: 7,
		Channels:    map[uint32]bus.ChannelInfo{2: {ID: 2, Name: "Games"}, 3: {ID: 3, Name: "Quiet"}},
		Users: map[uint32]bus.UserInfo{
			7: {Session: 7, Listening: []uint32{3, 9, 2}},
			8: {Session: 8, Listening: []uint32{2}},
		},
	}
	want := []listenedChannel{{bus.ChannelRef{ChannelID: 3}, "Quiet"}, {bus.ChannelRef{ChannelID: 2}, "Games"}}
	if got := listenedChannels(st); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	st.SelfSession = 0
	if got := listenedChannels(st); got != nil {
		t.Errorf("without the own user: %v", got)
	}
}

// earShown is what the window shows of the ear: per place (status bar,
// narrow header) whether it is visible, its tooltip, whether it is named
// for screen readers, and its menu (labels and actions with targets).
type earShown struct {
	visible, narrowVisible bool
	tip, narrowTip         string
	named                  bool
	menu, narrowMenu       []string
}

func menuEntries(m gio.MenuModeller) []string {
	if m == nil {
		return nil
	}
	var out []string
	model := gio.BaseMenuModel(m)
	for i := 0; i < model.NItems(); i++ {
		sec := model.ItemLink(i, "section")
		if sec == nil {
			continue
		}
		if i > 0 {
			out = append(out, "--")
		}
		sm := gio.BaseMenuModel(sec)
		for j := 0; j < sm.NItems(); j++ {
			label := sm.ItemAttributeValue(j, "label", nil).String()
			action := sm.ItemAttributeValue(j, "action", nil).String()
			e := label + " → " + action
			if target := sm.ItemAttributeValue(j, "target", nil); target != nil {
				e += "(" + target.Print(true) + ")"
			}
			out = append(out, e)
		}
	}
	return out
}

func earOf(app *App) earShown {
	var e earShown
	onMain(func() {
		w := app.window
		b, nb := w.status.listen.button, w.narrowListen.button
		e.visible, e.narrowVisible = b.Visible(), nb.Visible()
		e.tip, e.narrowTip = b.TooltipText(), nb.TooltipText()
		e.named = gtk.TestAccessibleHasProperty(b, gtk.AccessiblePropertyLabel) &&
			gtk.TestAccessibleHasProperty(nb, gtk.AccessiblePropertyLabel)
		e.menu, e.narrowMenu = menuEntries(b.MenuModel()), menuEntries(nb.MenuModel())
	})
	return e
}

func earEqual(a, b earShown) bool {
	return a.visible == b.visible && a.narrowVisible == b.narrowVisible && a.tip == b.tip &&
		a.narrowTip == b.narrowTip && a.named == b.named && slices.Equal(a.menu, b.menu) && slices.Equal(a.narrowMenu, b.narrowMenu)
}

// The ear shows while one listens in on a channel, in the status bar and
// in the narrow header, named like its tooltip after the channels; its
// menu stops one channel each and, from two channels on, all of them
// below a line. Renaming a channel renames it there; others' listening
// and one's own channel change nothing; it goes with the connection.
func TestGTKListenHintFollowsOwnListening(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	recordToggles(t, b)
	channels := []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 2, Name: "Games"}, {ID: 3, Name: "Quiet"}}
	self := func(listening ...uint32) bus.UserInfo {
		return bus.UserInfo{Session: testSelf, Name: "Tester", Listening: listening}
	}
	update := func(u bus.UserInfo) bus.Event { return bus.UserUpdated{User: u, Changed: bus.UserChangeListening} }
	shown := func(tip string, menu ...string) earShown {
		return earShown{visible: true, narrowVisible: true, tip: tip, narrowTip: tip, named: true, menu: menu, narrowMenu: menu}
	}
	none := earShown{}
	games := shown("You are listening in on: Games", "Stop Listening: Games → listen.stop(uint32 2)")
	both := shown("You are listening in on: Games, Quiet",
		"Stop Listening: Games → listen.stop(uint32 2)", "Stop Listening: Quiet → listen.stop(uint32 3)",
		"--", "Stop Listening in All Channels → listen.stop-all")
	for _, st := range []struct {
		name string
		ev   bus.Event
		want earShown
	}{
		{"start", nil, none},
		{"connected, listening nowhere", bus.Connected{SelfSession: testSelf, Channels: channels, Users: []bus.UserInfo{self()}}, none},
		{"another user listens", update(bus.UserInfo{Session: 8, Name: "Other", Listening: []uint32{2}}), none},
		{"listens to Games", update(self(2)), games},
		{"and to Quiet", update(self(2, 3)), both},
		{"Quiet renamed", bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 3, Name: "Calm"}, Changed: bus.ChannelChangeName},
			shown("You are listening in on: Games, Calm",
				"Stop Listening: Games → listen.stop(uint32 2)", "Stop Listening: Calm → listen.stop(uint32 3)",
				"--", "Stop Listening in All Channels → listen.stop-all")},
		{"stops Calm", update(self(2)), games},
		{"stops everywhere", update(self()), none},
		{"connected listening", bus.Connected{SelfSession: testSelf, Channels: channels, Users: []bus.UserInfo{self(3)}},
			shown("You are listening in on: Quiet", "Stop Listening: Quiet → listen.stop(uint32 3)")},
		{"disconnected", bus.Disconnected{Reason: bus.DisconnectError}, none},
	} {
		if st.ev != nil {
			b.Emit(st.ev)
		}
		flushBus(t, b)
		if got := earOf(app); !earEqual(got, st.want) {
			t.Errorf("%s: shown %+v, want %+v", st.name, got, st.want)
		}
	}
}

// The menu's entries ask to stop listening in on their channel, or in all
// of them in one request.
func TestGTKListenHintMenuStops(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	var mu sync.Mutex
	var got [][]uint32
	t.Cleanup(bus.Subscribe(b, func(ev bus.ListeningStopRequested) {
		mu.Lock()
		ids := make([]uint32, len(ev.Channels))
		for i, ch := range ev.Channels {
			ids[i] = ch.ChannelID
		}
		got = append(got, ids)
		mu.Unlock()
	}))
	b.Emit(bus.Connected{SelfSession: testSelf,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 2, Name: "Games"}, {ID: 3, Name: "Quiet"}},
		Users:    []bus.UserInfo{{Session: testSelf, Name: "Tester", Listening: []uint32{2, 3}}}})
	flushBus(t, b)
	for _, ear := range []func() *gtk.MenuButton{
		func() *gtk.MenuButton { return app.window.status.listen.button },
		func() *gtk.MenuButton { return app.window.narrowListen.button },
	} {
		onMain(func() {
			ear().ActivateAction("listen.stop", glib.NewVariantUint32(3))
			ear().ActivateAction("listen.stop-all", nil)
		})
	}
	flushBus(t, b)
	want := [][]uint32{{3}, {2, 3}, {3}, {2, 3}}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		done := slices.EqualFunc(got, want, slices.Equal)
		g := slices.Clone(got)
		mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("requests %v, want %v", g, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The ear is a button one reaches with the keyboard and opens with Enter
// or Space, right of the meter and of the lock; the lock only shows and
// takes no focus. In the narrow header it follows the lock likewise.
func TestGTKListenHintIsAButtonTheLockIsNot(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	b.Emit(bus.Connected{SelfSession: testSelf,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 2, Name: "Games"}},
		Users:    []bus.UserInfo{{Session: testSelf, Name: "Tester", Muted: true, Listening: []uint32{2}}}})
	flushBus(t, b)
	onMain(func() { app.window.Present() })
	native := func(o coreglib.Objector) uintptr { return coreglib.BaseObject(o).Native() }
	var order, narrowOrder []uintptr
	var lockFocus, narrowLockFocus, earFocus, opened bool
	onMain(func() {
		w := app.window
		for c := gtk.BaseWidget(w.status.root).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			order = append(order, native(c))
		}
		for c := gtk.BaseWidget(w.narrowVoice).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			narrowOrder = append(narrowOrder, native(c))
		}
		lockFocus = w.status.hold.image.Focusable()
		narrowLockFocus = w.narrowHold.image.Focusable()
		inner := gtk.BaseWidget(w.status.listen.button).FirstChild()
		earFocus = inner != nil && gtk.BaseWidget(inner).Focusable()
		if inner != nil {
			gtk.BaseWidget(inner).Activate() // what Enter and Space do
		}
	})
	waitMain(t, "the ear's menu to open", func() bool {
		pop := app.window.status.listen.button.Popover()
		opened = pop != nil && pop.Visible()
		return opened
	})
	onMain(func() { app.window.status.listen.button.Popdown() })
	w := app.window
	n := len(order)
	if n < 3 || order[n-3] != native(w.status.meterBtn) || order[n-2] != native(w.status.hold.image) || order[n-1] != native(w.status.listen.button) {
		t.Error("status bar: the ear is not right of the meter and the lock")
	}
	// The device hint, shown in the mute button's place when there is no
	// microphone, stands right after it.
	m := len(narrowOrder)
	if m < 4 || narrowOrder[m-4] != native(w.narrowMute) || narrowOrder[m-3] != native(w.narrowHint.button) ||
		narrowOrder[m-2] != native(w.narrowHold.image) || narrowOrder[m-1] != native(w.narrowListen.button) {
		t.Error("narrow header: the ear does not follow the mute button (or its hint) and the lock")
	}
	if lockFocus || narrowLockFocus {
		t.Error("the lock takes the focus")
	}
	if !earFocus || !opened {
		t.Errorf("ear: focusable %v, opened by activation %v", earFocus, opened)
	}
}
