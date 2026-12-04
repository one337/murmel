package ui

import (
	"sync"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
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
// them; undeafening leaves the microphone muted.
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
		{"undeafen", func() { app.window.status.selfDeafen.SetActive(false) }, []string{"undeafen"}, true, false},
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
