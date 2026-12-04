package ui

import (
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// toggleLog records the mute and deafen choices the window sends.
type toggleLog struct {
	mu     sync.Mutex
	events []string
}

func recordToggles(t *testing.T, b *bus.Bus) *toggleLog {
	t.Helper()
	l := &toggleLog{}
	add := func(s string) {
		l.mu.Lock()
		l.events = append(l.events, s)
		l.mu.Unlock()
	}
	t.Cleanup(bus.Subscribe(b, func(ev bus.SelfMuteToggle) {
		add(map[bool]string{true: "mute", false: "unmute"}[ev.Muted])
	}))
	t.Cleanup(bus.Subscribe(b, func(ev bus.SelfDeafenToggle) {
		add(map[bool]string{true: "deafen", false: "undeafen"}[ev.Deafened])
	}))
	return l
}

// take returns the choices recorded so far (after the bus delivered
// everything emitted before) and starts a new record.
func (l *toggleLog) take(t *testing.T, b *bus.Bus) []string {
	t.Helper()
	flushBus(t, b)
	l.mu.Lock()
	defer l.mu.Unlock()
	ev := l.events
	l.events = nil
	return ev
}

// flushBus waits until the bus delivered everything emitted so far.
func flushBus(t *testing.T, b *bus.Bus) {
	t.Helper()
	done := make(chan struct{})
	unsub := bus.Subscribe(b, func(bus.ChatTargetChanged) { close(done) })
	defer unsub()
	b.Emit(bus.ChatTargetChanged{})
	waitMain(t, "the bus to deliver", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

func sameEvents(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func buttons(app *App) (muted, deafened bool) {
	var m, d bool
	onMain(func() { m, d = app.window.status.SelfMuted(), app.window.status.SelfDeafened() })
	return m, d
}

const testSelf = 7

// selfUpdate is the server's report about the own user's audio state.
func selfUpdate(muted, deafened bool) bus.UserUpdated {
	return bus.UserUpdated{
		User:    bus.UserInfo{Session: testSelf, Name: "Tester", SelfMuted: muted, SelfDeafened: deafened},
		Changed: bus.UserChangeAudio,
	}
}

// The mute and deafen buttons keep the user's choice across a lost
// connection, the reconnect, leaving and connecting again, and sending
// nothing to the connection on their own.
func TestGTKSelfStateSurvivesConnectionChanges(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name         string
		press        func(app *App)
		muted, deafd bool
	}{
		{"muted", func(app *App) { app.window.status.selfMute.SetActive(true) }, true, false},
		{"deafened", func(app *App) { app.window.status.selfDeafen.SetActive(true) }, true, true},
		{"open", func(*App) {}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, b := testApp(t)
			log := recordToggles(t, b)
			b.Emit(bus.Connected{SelfSession: testSelf})
			onMain(func() { tc.press(app) })
			log.take(t, b)
			for _, ev := range []bus.Event{
				bus.Disconnected{Reason: bus.DisconnectError},
				bus.Reconnecting{Server: "localhost:64738", Next: time.Now().Add(time.Second)},
				bus.ConnectionStarting{Reconnect: true},
				bus.Connected{SelfSession: testSelf},
				bus.Disconnected{Reason: bus.DisconnectUser},
				bus.ConnectionStarting{},
				bus.Connected{SelfSession: testSelf},
			} {
				b.Emit(ev)
				if got := log.take(t, b); len(got) != 0 {
					t.Fatalf("after %T the window sent %v", ev, got)
				}
				if m, d := buttons(app); m != tc.muted || d != tc.deafd {
					t.Fatalf("after %T: muted %v deafened %v, want %v %v", ev, m, d, tc.muted, tc.deafd)
				}
			}
		})
	}
}

// What the server reports about the own user never comes back as the
// user's choice: not the first report of a new connection (still open,
// before the server applied the choice), not a confirmation that differs
// on the way (deafened, then muted), not a stale report.
func TestGTKServerReportIsNotTakenAsChoice(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name         string
		press        func(app *App)
		muted, deafd bool
		reports      []bus.UserUpdated
	}{
		{"muted, first report open", func(app *App) { app.window.status.selfMute.SetActive(true) }, true, false,
			[]bus.UserUpdated{selfUpdate(false, false), selfUpdate(true, false)}},
		{"deafened, muted before deafened", func(app *App) { app.window.status.selfDeafen.SetActive(true) }, true, true,
			[]bus.UserUpdated{selfUpdate(false, false), selfUpdate(true, false), selfUpdate(true, true)}},
		{"open, stale report muted", func(*App) {}, false, false,
			[]bus.UserUpdated{selfUpdate(true, true), selfUpdate(false, false)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, b := testApp(t)
			log := recordToggles(t, b)
			b.Emit(bus.Connected{SelfSession: testSelf})
			onMain(func() { tc.press(app) })
			log.take(t, b)
			for _, r := range tc.reports {
				b.Emit(r)
				if got := log.take(t, b); len(got) != 0 {
					t.Fatalf("after the report muted %v deafened %v the window sent %v",
						r.User.SelfMuted, r.User.SelfDeafened, got)
				}
				if m, d := buttons(app); m != tc.muted || d != tc.deafd {
					t.Fatalf("after the report muted %v deafened %v: buttons muted %v deafened %v, want %v %v",
						r.User.SelfMuted, r.User.SelfDeafened, m, d, tc.muted, tc.deafd)
				}
			}
		})
	}
}

// Deafening also mutes and unmuting also undeafens, as the server applies
// them; undeafening unmutes only when deafening was what muted.
func TestGTKDeafenAndMuteGoTogether(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	log := recordToggles(t, b)
	steps := []struct {
		name         string
		do           func()
		want         []string
		muted, deafd bool
	}{
		{"deafen", func() { app.window.status.selfDeafen.SetActive(true) }, []string{"mute", "deafen"}, true, true},
		{"unmute", func() { app.window.status.selfMute.SetActive(false) }, []string{"undeafen", "unmute"}, false, false},
		{"deafen again", func() { app.window.status.selfDeafen.SetActive(true) }, []string{"mute", "deafen"}, true, true},
		{"undeafen", func() { app.window.status.selfDeafen.SetActive(false) }, []string{"undeafen", "unmute"}, false, false},
		{"mute", func() { app.window.status.selfMute.SetActive(true) }, []string{"mute"}, true, false},
		{"deafen while muted", func() { app.window.status.selfDeafen.SetActive(true) }, []string{"deafen"}, true, true},
		{"undeafen stays muted", func() { app.window.status.selfDeafen.SetActive(false) }, []string{"undeafen"}, true, false},
		{"unmute", func() { app.window.status.selfMute.SetActive(false) }, []string{"unmute"}, false, false},
		{"deafen from open", func() { app.window.status.selfDeafen.SetActive(true) }, []string{"mute", "deafen"}, true, true},
		{"unmute via the narrow button", func() { app.window.narrowMute.SetActive(false) }, []string{"undeafen", "unmute"}, false, false},
		{"mute after that", func() { app.window.status.selfMute.SetActive(true) }, []string{"mute"}, true, false},
		{"deafen while muted again", func() { app.window.status.selfDeafen.SetActive(true) }, []string{"deafen"}, true, true},
		{"undeafen stays muted again", func() { app.window.status.selfDeafen.SetActive(false) }, []string{"undeafen"}, true, false},
	}
	for _, st := range steps {
		onMain(st.do)
		if got := log.take(t, b); !sameEvents(got, st.want) {
			t.Fatalf("%s: sent %v, want %v", st.name, got, st.want)
		}
		if m, d := buttons(app); m != st.muted || d != st.deafd {
			t.Fatalf("%s: muted %v deafened %v, want %v %v", st.name, m, d, st.muted, st.deafd)
		}
	}
}

// muteButtons reports the state and icon of the sidebar's mute button and
// of the one in the narrow layout's header.
func muteButtons(app *App) (status, narrow bool, statusIcon, narrowIcon string) {
	onMain(func() {
		s, n := app.window.status.selfMute, app.window.narrowMute
		status, narrow, statusIcon, narrowIcon = s.Active(), n.Active(), s.IconName(), n.IconName()
	})
	return
}

// Both mute buttons show a crossed-out microphone while muted, whichever
// way the state changed, and are toggle buttons with a pressed state for
// screen readers.
func TestGTKMuteButtonsShowState(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	recordToggles(t, b)
	var roles [2]gtk.AccessibleRole
	onMain(func() {
		roles = [2]gtk.AccessibleRole{app.window.status.selfMute.AccessibleRole(), app.window.narrowMute.AccessibleRole()}
	})
	for i, name := range []string{"sidebar", "narrow"} {
		if roles[i] != gtk.AccessibleRoleToggleButton {
			t.Errorf("%s mute button: role %v, want a toggle button", name, roles[i])
		}
	}
	for _, st := range []struct {
		name  string
		do    func()
		muted bool
	}{
		{"start", func() {}, false},
		{"sidebar mute", func() { app.window.status.selfMute.SetActive(true) }, true},
		{"sidebar unmute", func() { app.window.status.selfMute.SetActive(false) }, false},
		{"narrow mute", func() { app.window.narrowMute.SetActive(true) }, true},
		{"narrow unmute", func() { app.window.narrowMute.SetActive(false) }, false},
		// The global shortcut flips the sidebar button.
		{"shortcut mute", func() { app.window.status.selfMute.SetActive(!app.window.status.SelfMuted()) }, true},
		{"shortcut unmute", func() { app.window.status.selfMute.SetActive(!app.window.status.SelfMuted()) }, false},
		{"deafen", func() { app.window.status.selfDeafen.SetActive(true) }, true},
		{"unmute while deafened", func() { app.window.narrowMute.SetActive(false) }, false},
	} {
		onMain(st.do)
		s, n, si, ni := muteButtons(app)
		want := muteIcon(st.muted)
		if s != st.muted || n != st.muted || si != want || ni != want {
			t.Errorf("%s: sidebar %v %q, narrow %v %q; want %v %q", st.name, s, si, n, ni, st.muted, want)
		}
	}
	// GTK sets the pressed state once a button was toggled (unset reads
	// as not pressed); its value is not readable here (AT-SPI probe).
	var pressed [2]bool
	onMain(func() {
		for i, btn := range []*gtk.ToggleButton{app.window.status.selfMute, app.window.narrowMute} {
			pressed[i] = gtk.TestAccessibleHasState(btn, gtk.AccessibleStatePressed)
		}
	})
	if !pressed[0] || !pressed[1] {
		t.Errorf("pressed state after toggling: sidebar %v, narrow %v; want both", pressed[0], pressed[1])
	}
}

// The deafen button shows the speaker pair of GNOME's quick settings,
// whichever way the state changed: a speaker while hearing, a muted
// speaker while deafened. GTK ships both icons itself, so they resolve
// with every icon theme.
func TestGTKDeafenButtonShowsState(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	recordToggles(t, b)
	const hearing, deafened = "audio-volume-high-symbolic", "audio-volume-muted-symbolic"
	var missing []string
	onMain(func() {
		theme := gtk.IconThemeGetForDisplay(app.window.status.selfDeafen.Display())
		for _, name := range []string{hearing, deafened} {
			if !theme.HasIcon(name) {
				missing = append(missing, name)
			}
		}
	})
	if len(missing) != 0 {
		t.Fatalf("the icon theme lacks %v", missing)
	}
	for _, st := range []struct {
		name string
		do   func()
		want string
	}{
		{"start", func() {}, hearing},
		{"deafen", func() { app.window.status.selfDeafen.SetActive(true) }, deafened},
		{"mute while deafened", func() { app.window.narrowMute.SetActive(true) }, deafened},
		{"undeafen", func() { app.window.status.selfDeafen.SetActive(false) }, hearing},
		// The global shortcut flips the button.
		{"shortcut deafen", func() { app.window.status.selfDeafen.SetActive(!app.window.status.SelfDeafened()) }, deafened},
		{"shortcut undeafen", func() { app.window.status.selfDeafen.SetActive(!app.window.status.SelfDeafened()) }, hearing},
	} {
		onMain(st.do)
		var got string
		onMain(func() { got = app.window.status.selfDeafen.IconName() })
		if got != st.want {
			t.Errorf("%s: deafen icon %q, want %q", st.name, got, st.want)
		}
	}
}

// Whether undeafening unmutes holds across lost connections, reconnects
// and other servers, and does not follow what the server reports about
// the own user, a server mute included.
func TestGTKUndeafenUnmutesAcrossConnections(t *testing.T) {
	needGTK(t)
	serverMuted := selfUpdate(true, true)
	serverMuted.User.Muted = true
	for _, tc := range []struct {
		name      string
		press     func(app *App)
		want      []string
		stayMuted bool
	}{
		{"deafened from open", func(app *App) { app.window.status.selfDeafen.SetActive(true) },
			[]string{"undeafen", "unmute"}, false},
		{"deafened while muted", func(app *App) {
			app.window.status.selfMute.SetActive(true)
			app.window.status.selfDeafen.SetActive(true)
		}, []string{"undeafen"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, b := testApp(t)
			log := recordToggles(t, b)
			b.Emit(bus.Connected{SelfSession: testSelf})
			onMain(func() { tc.press(app) })
			log.take(t, b)
			for _, ev := range []bus.Event{
				selfUpdate(false, false),
				bus.Disconnected{Reason: bus.DisconnectError},
				bus.Reconnecting{Server: "localhost:64738", Next: time.Now().Add(time.Second)},
				bus.ConnectionStarting{Reconnect: true},
				bus.Connected{SelfSession: testSelf},
				selfUpdate(true, false),
				bus.Disconnected{Reason: bus.DisconnectUser},
				bus.ConnectionStarting{},
				bus.Connected{SelfSession: testSelf},
				serverMuted,
			} {
				b.Emit(ev)
			}
			if got := log.take(t, b); len(got) != 0 {
				t.Fatalf("connection changes and reports sent %v", got)
			}
			onMain(func() { app.window.status.selfDeafen.SetActive(false) })
			if got := log.take(t, b); !sameEvents(got, tc.want) {
				t.Fatalf("undeafen sent %v, want %v", got, tc.want)
			}
			if m, d := buttons(app); m != tc.stayMuted || d {
				t.Fatalf("after undeafen: muted %v deafened %v, want %v false", m, d, tc.stayMuted)
			}
		})
	}
}

// The mute and deafen choice of the last run is back at start: buttons and
// icons as they were, and nothing sent (the connection reads it itself).
func TestGTKSelfStateAtStart(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		stored       string
		muted, deafd bool
		undeafen     []string // what undeafening sends afterwards
		afterMuted   bool
	}{
		{"unmuted", false, false, nil, false},
		{"muted", true, false, nil, true},
		{"deafened", true, true, []string{"undeafen", "unmute"}, false},
		{"muted-deafened", true, true, []string{"undeafen"}, true},
		{"garbage", true, false, nil, true},
	} {
		t.Run(tc.stored, func(t *testing.T) {
			st := settings.NewMemory()
			st.SetSelfMuteState(tc.stored)
			b := bus.New(nil)
			log := recordToggles(t, b)
			app, _ := testAppOn(t, st, b)
			if got := log.take(t, b); len(got) != 0 {
				t.Fatalf("the window sent %v at start", got)
			}
			if m, d := buttons(app); m != tc.muted || d != tc.deafd {
				t.Fatalf("buttons muted %v deafened %v, want %v %v", m, d, tc.muted, tc.deafd)
			}
			s, n, si, ni := muteButtons(app)
			if want := muteIcon(tc.muted); s != tc.muted || n != tc.muted || si != want || ni != want {
				t.Fatalf("mute buttons: sidebar %v %q, narrow %v %q; want %v %q", s, si, n, ni, tc.muted, want)
			}
			var deafIcon string
			onMain(func() { deafIcon = app.window.status.selfDeafen.IconName() })
			if want := deafenIcon(tc.deafd); deafIcon != want {
				t.Fatalf("deafen icon %q, want %q", deafIcon, want)
			}
			if !tc.deafd {
				return
			}
			onMain(func() { app.window.status.selfDeafen.SetActive(false) })
			if got := log.take(t, b); !sameEvents(got, tc.undeafen) {
				t.Fatalf("undeafen sent %v, want %v", got, tc.undeafen)
			}
			if m, _ := buttons(app); m != tc.afterMuted {
				t.Fatalf("after undeafen muted %v, want %v", m, tc.afterMuted)
			}
		})
	}
}

// Every change is stored right away, and a new start brings it back.
func TestGTKSelfStateIsStored(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	app, _ := testAppWith(t, st)
	for _, step := range []struct {
		name string
		do   func()
		want string
	}{
		{"mute", func() { app.window.status.selfMute.SetActive(true) }, "muted"},
		{"deafen while muted", func() { app.window.status.selfDeafen.SetActive(true) }, "muted-deafened"},
		{"undeafen", func() { app.window.status.selfDeafen.SetActive(false) }, "muted"},
		{"unmute", func() { app.window.narrowMute.SetActive(false) }, "unmuted"},
		{"deafen", func() { app.window.status.selfDeafen.SetActive(true) }, "deafened"},
		{"unmute while deafened", func() { app.window.status.selfMute.SetActive(false) }, "unmuted"},
		{"deafen again", func() { app.window.status.selfDeafen.SetActive(true) }, "deafened"},
	} {
		var got string
		onMain(func() {
			step.do()
			got = st.SelfMuteState()
		})
		if got != step.want {
			t.Fatalf("%s: stored %q, want %q", step.name, got, step.want)
		}
	}
	// Start again with the same settings: deafened, and undeafening
	// unmutes because deafening was what muted.
	again, b := testAppWith(t, st)
	log := recordToggles(t, b)
	if m, d := buttons(again); !m || !d {
		t.Fatalf("after the restart muted %v deafened %v, want both", m, d)
	}
	onMain(func() { again.window.status.selfDeafen.SetActive(false) })
	if got := log.take(t, b); !sameEvents(got, []string{"undeafen", "unmute"}) {
		t.Fatalf("undeafen after the restart sent %v, want [undeafen unmute]", got)
	}
	if got := st.SelfMuteState(); got != "unmuted" {
		t.Fatalf("stored %q after undeafening, want unmuted", got)
	}
}
