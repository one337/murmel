package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// fakeClock is simulated time for the start page: its timers run only
// when the test advances the time. Main loop only.
type fakeClock struct {
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() {
	tm := &fakeTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, tm)
	return func() { tm.stopped = true }
}

// pending returns how many timers are still to run.
func (c *fakeClock) pending() int {
	n := 0
	for _, tm := range c.timers {
		if !tm.stopped {
			n++
		}
	}
	return n
}

// advance moves the time on by d and runs the timers due on the way, in
// order, each at its time.
func (c *fakeClock) advance(d time.Duration) {
	end := c.now.Add(d)
	for {
		i := -1
		for j, tm := range c.timers {
			if !tm.stopped && !tm.at.After(end) && (i < 0 || tm.at.Before(c.timers[i].at)) {
				i = j
			}
		}
		if i < 0 {
			break
		}
		tm := c.timers[i]
		c.timers = append(c.timers[:i], c.timers[i+1:]...)
		c.now = tm.at
		tm.f()
	}
	c.now = end
}

var countdownT0 = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

// withFakeClock gives app's start page simulated time.
func withFakeClock(app *App) *fakeClock {
	c := &fakeClock{now: countdownT0}
	onMain(func() { app.window.empty.clock = c })
	return c
}

func secondsLeft(n int) string {
	return fmt.Sprintf(i18n.TrN("Trying again in %d second.", "Trying again in %d seconds.", n), n)
}

// emitWait announces a reconnect wait and waits until the page shows it.
func emitWait(t *testing.T, app *App, b *bus.Bus, next time.Time, want string) {
	t.Helper()
	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: next})
	waitMain(t, want, func() bool { return app.window.empty.page.Description() == want })
}

// The wait counts down every second, keeps the focus on Try Now, and turns
// into the attempt at zero; then no timer is left.
func TestGTKStartPageCountsDown(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	clk := withFakeClock(app)
	onMain(func() { app.window.Present() })
	s := app.window.empty
	emitWait(t, app, b, countdownT0.Add(12*time.Second), secondsLeft(12))
	onMain(func() { s.main.GrabFocus() })
	waitMain(t, "Try Now to take the focus", func() bool {
		f := app.window.Focus()
		return f != nil && sameWidget(f, s.main)
	})

	var got []string
	onMain(func() {
		clk.advance(999 * time.Millisecond)
		got = append(got, s.page.Description())
		clk.advance(time.Millisecond)
		got = append(got, s.page.Description())
		for range 10 {
			clk.advance(time.Second)
			got = append(got, s.page.Description())
		}
		if f := app.window.Focus(); f == nil || !sameWidget(f, s.main) {
			t.Error("the focus left Try Now during the countdown")
		}
		clk.advance(time.Second)
		got = append(got, s.page.Description())
		if n := clk.pending(); n != 0 {
			t.Errorf("%d timers left after the countdown", n)
		}
	})
	want := []string{secondsLeft(12), secondsLeft(11)}
	for n := 10; n >= 1; n-- {
		want = append(want, secondsLeft(n))
	}
	want = append(want, "Reconnecting to voice.example:64738…")
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("countdown\n got %q\nwant %q", got, want)
	}
}

// A wait the connection limit moved later counts down from its real
// length, and a new wait (Try Now, network back) replaces the countdown.
func TestGTKStartPageCountdownFollowsTheWait(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	clk := withFakeClock(app)
	s := app.window.empty
	emitWait(t, app, b, countdownT0.Add(95*time.Second), secondsLeft(95))
	var desc string
	onMain(func() {
		clk.advance(60 * time.Second)
		desc = s.page.Description()
	})
	if desc != secondsLeft(35) {
		t.Errorf("after 60 s: %q, want %q", desc, secondsLeft(35))
	}
	emitWait(t, app, b, clk.now.Add(7*time.Second), secondsLeft(7))
	var pending int
	onMain(func() {
		clk.advance(time.Second)
		desc = s.page.Description()
		pending = clk.pending()
	})
	if desc != secondsLeft(6) || pending != 1 {
		t.Errorf("after the new wait: %q with %d timers, want %q with 1", desc, pending, secondsLeft(6))
	}
}

// The countdown stops when the wait ends any other way: the attempt starts,
// the reconnect ends, the connection is back, the user was removed, or the
// window is gone.
func TestGTKStartPageCountdownStops(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name string
		end  func(t *testing.T, app *App, b *bus.Bus)
	}{
		{"attempt", func(_ *testing.T, _ *App, b *bus.Bus) { b.Emit(bus.ConnectionStarting{Reconnect: true}) }},
		{"ended", func(_ *testing.T, _ *App, b *bus.Bus) { b.Emit(bus.ReconnectEnded{}) }},
		{"connected", func(_ *testing.T, _ *App, b *bus.Bus) { b.Emit(bus.Connected{SelfSession: 5}) }},
		{"kicked", func(_ *testing.T, _ *App, b *bus.Bus) { b.Emit(bus.Disconnected{Reason: bus.DisconnectKicked}) }},
		{"server data", func(_ *testing.T, _ *App, b *bus.Bus) { b.Emit(bus.Disconnected{Reason: bus.DisconnectServerData}) }},
		{"window destroyed", func(t *testing.T, app *App, _ *bus.Bus) { removeWindow(t, app, (*Window).Destroy) }},
		{"window closed", func(t *testing.T, app *App, _ *bus.Bus) { removeWindow(t, app, (*Window).Close) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, b := testApp(t)
			clk := withFakeClock(app)
			emitWait(t, app, b, countdownT0.Add(30*time.Second), secondsLeft(30))
			tc.end(t, app, b)
			waitMain(t, "the countdown to stop", func() bool { return clk.pending() == 0 })
		})
	}
}

// With the real clock the page counts down too, and a countdown that
// ended does not come back.
func TestGTKStartPageCountsDownInRealTime(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: time.Now().Add(2500 * time.Millisecond)})
	s := app.window.empty
	start := time.Now()
	for _, want := range []string{secondsLeft(2), secondsLeft(1), "Reconnecting to voice.example:64738…"} {
		waitMain(t, want, func() bool { return s.page.Description() == want })
	}
	if d := time.Since(start); d < 2*time.Second {
		t.Errorf("counted down in %v", d)
	}

	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: time.Now().Add(2500 * time.Millisecond)})
	waitMain(t, "the next wait", func() bool { return s.page.Description() == secondsLeft(3) })
	b.Emit(bus.ReconnectEnded{})
	notConnected := i18n.Tr("Join a Mumble server to start talking.")
	waitMain(t, "the end", func() bool { return s.page.Description() == notConnected })
	time.Sleep(1200 * time.Millisecond)
	var desc string
	onMain(func() { desc = s.page.Description() })
	if desc != notConnected {
		t.Errorf("after the end the page shows %q", desc)
	}
}
