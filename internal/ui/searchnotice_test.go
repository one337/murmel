package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/one337/murmel/internal/settings"
)

// searchLog records the search notices sent and withdrawn and the calls
// of the search handlers, in order; only touched on the main thread.
// unready stands for a missing session bus, show and switchNow are what
// Connect and SwitchNow report.
type searchLog struct {
	events    []string
	unready   bool
	show      bool
	switchNow bool
}

// searchApp is a test app with an active window whose search notices and
// search handlers go to the returned log.
func searchApp(t *testing.T) (*App, *searchLog) {
	t.Helper()
	app, _ := testApp(t)
	log := &searchLog{}
	onMain(func() {
		app.searchNotice = searchNotice{
			ready: func() bool { return !log.unready },
			send: func(id string, n SearchNotice) {
				log.events = append(log.events, fmt.Sprintf("send %s: %s | %s | switch %v", id, n.Title, n.Body, n.Switch))
			},
			withdraw: func(id string) { log.events = append(log.events, "withdraw "+id) },
		}
		app.OnSearch(SearchHandlers{
			Connect: func(e settings.ServerEntry, front bool) bool {
				log.events = append(log.events, fmt.Sprintf("connect %s front %v", e.Label, front))
				return log.show
			},
			ShowSwitch: func() { log.events = append(log.events, "show-switch") },
			SwitchNow: func() bool {
				log.events = append(log.events, "switch-now")
				return log.switchNow
			},
		})
	})
	waitMain(t, "the window to become active", func() bool { return app.window.IsActive() })
	return app, log
}

var (
	searchA = settings.ServerEntry{Label: "Game Night", Host: "a.example.test", Port: 64738, Username: "anna"}
	searchB = settings.ServerEntry{Label: "North Group", Host: "b.example.test", Port: 64738, Username: "anna"}
)

// events is a copy of the log's events, read on the main thread.
func (l *searchLog) copyEvents() []string {
	var out []string
	onMain(func() { out = slices.Clone(l.events) })
	return out
}

// With the window in front, a chosen result connects at once and the
// window is not brought forward on top.
func TestGTKSearchResultInFrontConnectsAtOnce(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	onMain(func() {
		app.activateSearchResult(searchA, true)
		if !slices.Equal(log.events, []string{"connect Game Night front true"}) {
			t.Errorf("events %q, want the connection in front at once", log.events)
		}
	})
}

// With the window behind another one, the result waits whether the window
// becomes active and then connects as behind; the window stays where it
// is.
func TestGTKSearchResultBehindWaitsAndStaysBehind(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	activateOther(t, app)
	start := time.Now()
	onMain(func() {
		app.activateSearchResult(searchA, true)
		if len(log.events) != 0 {
			t.Errorf("events %q right away, want the wait for the window first", log.events)
		}
	})
	waitMain(t, "the connection behind", func() bool { return len(log.events) == 1 })
	if d := time.Since(start); d < searchFrontWait*time.Millisecond*8/10 {
		t.Errorf("decided after %v, want the wait of %d ms", d, searchFrontWait)
	}
	if got := log.copyEvents(); !slices.Equal(got, []string{"connect Game Night front false"}) {
		t.Errorf("events %q, want the connection behind", got)
	}
	staysInactive(t, app, "a result behind")
}

// A window that becomes active during the wait (the overview closed over
// it) counts as in front at once, and only once.
func TestGTKSearchResultCountsTheWindowActiveAfterTheOverview(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	activateOther(t, app)
	onMain(func() { app.activateSearchResult(searchA, true) })
	start := time.Now()
	onMain(func() { app.window.Present() })
	waitMain(t, "the connection", func() bool { return len(log.events) == 1 })
	if d := time.Since(start); d > searchFrontWait*time.Millisecond/2 {
		t.Errorf("decided after %v, want it as soon as the window is active", d)
	}
	time.Sleep(searchFrontWait * time.Millisecond * 3 / 2)
	if got := log.copyEvents(); !slices.Equal(got, []string{"connect Game Night front true"}) {
		t.Errorf("events %q, want one connection in front", got)
	}
}

// A newer result while the first still waits replaces it.
func TestGTKSearchResultNewerChoiceReplacesTheWait(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	activateOther(t, app)
	onMain(func() { app.activateSearchResult(searchA, true) })
	time.Sleep(searchFrontWait * time.Millisecond / 2)
	onMain(func() { app.activateSearchResult(searchB, true) })
	waitMain(t, "the connection", func() bool { return len(log.events) == 1 })
	time.Sleep(searchFrontWait * time.Millisecond * 3 / 2)
	if got := log.copyEvents(); !slices.Equal(got, []string{"connect North Group front false"}) {
		t.Errorf("events %q, want only the newer choice", got)
	}
}

// Without a session bus for notifications, a result behind brings the
// window forward and connects as in front.
func TestGTKSearchResultBehindWithoutNotificationsShowsTheWindow(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	onMain(func() { log.unready = true })
	activateOther(t, app)
	onMain(func() { app.activateSearchResult(searchA, true) })
	waitMain(t, "the window in front", func() bool { return app.window.IsActive() })
	if got := log.copyEvents(); !slices.Equal(got, []string{"connect Game Night front true"}) {
		t.Errorf("events %q, want the connection in front", got)
	}
}

// A result whose connection the window shows brings the window forward.
func TestGTKSearchResultShownBringsTheWindowForward(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	onMain(func() { log.show = true })
	activateOther(t, app)
	onMain(func() { app.activateSearchResult(searchA, true) })
	waitMain(t, "the window in front", func() bool { return app.window.IsActive() })
	if got := log.copyEvents(); !slices.Equal(got, []string{"connect Game Night front false"}) {
		t.Errorf("events %q, want the connection asked behind", got)
	}
}

// A result no longer saved only shows the window.
func TestGTKSearchResultNoLongerSavedOnlyShowsTheWindow(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	activateOther(t, app)
	onMain(func() { app.activateSearchResult(searchA, false) })
	waitMain(t, "the window in front", func() bool { return app.window.IsActive() })
	time.Sleep(searchFrontWait * time.Millisecond * 3 / 2)
	if got := log.copyEvents(); len(got) != 0 {
		t.Errorf("events %q, want none", got)
	}
}

// A notice goes out only while the window is inactive. Once the window is
// active, a notice is withdrawn, but not the offer to switch: it still
// asks.
func TestGTKSearchNoticeOnlyWhileTheWindowIsInactive(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	onMain(func() {
		if app.SendSearchNotice(SearchNotice{Title: "Connected"}) {
			t.Error("a notice went out while the window is active")
		}
	})
	other := activateOther(t, app)
	onMain(func() {
		if !app.SendSearchNotice(SearchNotice{Title: "Connected", Body: "text"}) {
			t.Error("no notice while the window is inactive")
		}
	})
	onMain(func() { app.window.Present() })
	waitMain(t, "the window in front", func() bool { return app.window.IsActive() })
	want := []string{"send search: Connected | text | switch false", "withdraw search"}
	if got := log.copyEvents(); !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}

	onMain(func() { other.Present() })
	waitMain(t, "the other window in front", func() bool { return other.IsActive() && !app.window.IsActive() })
	onMain(func() {
		if !app.SendSearchNotice(SearchNotice{Title: "Switch?", Switch: true}) {
			t.Error("no offer while the window is inactive")
		}
		app.window.Present()
	})
	waitMain(t, "the window in front", func() bool { return app.window.IsActive() })
	time.Sleep(100 * time.Millisecond)
	want = append(want, "send search: Switch? |  | switch true")
	if got := log.copyEvents(); !slices.Equal(got, want) {
		t.Errorf("events %q, want %q: the offer stays while the window is active", got, want)
	}
	onMain(func() { app.WithdrawSearchNotice() })
	want = append(want, "withdraw search")
	if got := log.copyEvents(); !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
}

// Without a session bus no notice goes out.
func TestGTKSearchNoticeNeedsTheSessionBus(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	onMain(func() { log.unready = true })
	activateOther(t, app)
	onMain(func() {
		if app.SendSearchNotice(SearchNotice{Title: "Connected"}) {
			t.Error("a notice went out without a session bus")
		}
		app.WithdrawSearchNotice()
		if len(log.events) != 0 {
			t.Errorf("events %q, want none", log.events)
		}
	})
}

// A click on the offer brings the window forward with the question.
func TestGTKSearchOfferClickShowsTheQuestion(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	activateOther(t, app)
	onMain(func() { app.ActivateAction(showSwitchAction, nil) })
	waitMain(t, "the window in front", func() bool { return app.window.IsActive() })
	if got := log.copyEvents(); !slices.Equal(got, []string{"show-switch"}) {
		t.Errorf("events %q, want the question", got)
	}
}

// The offer's button switches with the window where it is; an offer that
// no longer holds only brings the window forward.
func TestGTKSearchOfferButtonSwitchesBehind(t *testing.T) {
	needGTK(t)
	app, log := searchApp(t)
	onMain(func() { log.switchNow = true })
	activateOther(t, app)
	onMain(func() { app.ActivateAction(switchNowAction, nil) })
	staysInactive(t, app, "the switch button")
	onMain(func() {
		log.switchNow = false
		app.ActivateAction(switchNowAction, nil)
	})
	waitMain(t, "the window in front", func() bool { return app.window.IsActive() })
	if got := log.copyEvents(); !slices.Equal(got, []string{"switch-now", "switch-now"}) {
		t.Errorf("events %q, want two switches asked for", got)
	}
}
