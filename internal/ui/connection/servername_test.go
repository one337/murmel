package connection

import (
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

func TestServerLabel(t *testing.T) {
	list := []settings.ServerEntry{
		{Host: "voice.example", Port: 64738, Username: "ann", Label: "Ann's"},
		{Host: "voice.example", Port: 64738, Username: "bob"},
		{Host: "voice.example", Port: 64750, Username: "ann", Label: "Other Port"},
		{Host: "::1", Port: 64738, Username: "ann", Label: "Home"},
	}
	for _, tt := range []struct{ addr, user, want string }{
		{"voice.example:64738", "ann", "Ann's"},
		{"Voice.Example:64738", "ann", "Ann's"},
		{"voice.example:64750", "ann", "Other Port"},
		{"[::1]:64738", "ann", "Home"},
		{"voice.example:64738", "bob", ""},     // no label
		{"voice.example:64738", "cleo", ""},    // another account
		{"elsewhere.example:64738", "ann", ""}, // another server
		{"voice.example", "ann", ""},
	} {
		if got := serverLabel(list, tt.addr, tt.user); got != tt.want {
			t.Errorf("label of %s@%s = %q, want %q", tt.user, tt.addr, got, tt.want)
		}
	}
}

// labels collects the labels the session's connection reports.
type labels struct {
	mu   sync.Mutex
	list []string
}

func (s *session) watchLabels(t *testing.T) *labels {
	t.Helper()
	l := &labels{}
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.ConnectionInfo) {
		l.mu.Lock()
		l.list = append(l.list, ev.Label)
		l.mu.Unlock()
	}))
	return l
}

// wait waits until the latest report has want, well before the next
// regular report is due.
func (l *labels) wait(t *testing.T, what, want string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(connectionInfoInterval / 2); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		l.mu.Lock()
		got = append([]string(nil), l.list...)
		l.mu.Unlock()
		if len(got) > 0 && got[len(got)-1] == want {
			return
		}
	}
	t.Fatalf("%s: labels reported %q, want %q last", what, got, want)
}

// testerAt is the saved connection the session makes to m.
func testerAt(m *murmur, label string) settings.ServerEntry {
	host, portStr, _ := net.SplitHostPort(m.addr())
	port, _ := strconv.Atoi(portStr)
	return settings.ServerEntry{Name: savedName("Tester", host, port), Host: host, Port: port, Username: "Tester", Label: label}
}

// The running connection reports its saved connection's label: from the
// start, at once after a change, and none once the entry is forgotten or
// belongs to another account. A reconnect names the server the same way.
func TestGTKConnectionReportsItsLabel(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.slow()
	log := s.watch(t)
	m := startMurmur(t)
	e := testerAt(m, "Demo")
	s.st.SetServers([]settings.ServerEntry{e})
	l := s.watchLabels(t)
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	l.wait(t, "connected", "Demo")

	set := func(list ...settings.ServerEntry) { onMain(func() { s.ctrl.setServers(list) }) }
	e.Label = "Renamed"
	set(e)
	l.wait(t, "renamed", "Renamed")
	other := e
	other.Username = "somebody"
	set(other)
	l.wait(t, "another account's entry", "")
	set(other, e)
	l.wait(t, "saved again", "Renamed")
	set()
	l.wait(t, "forgotten", "")
	set(e)
	l.wait(t, "back", "Renamed")

	c.drop()
	eventually(t, "the wait for the reconnect", func() bool { return len(log.waited()) == 1 })
	onMain(func() {
		s.ctrl.mu.Lock()
		defer s.ctrl.mu.Unlock()
		if s.ctrl.info != nil || s.ctrl.connLabel != "" {
			t.Error("the ended connection's details are kept")
		}
	})
	if w := log.waited()[0]; w.Label != "Renamed" || w.Server != m.addr() {
		t.Errorf("reconnecting to %q at %q, want Renamed at %q", w.Label, w.Server, m.addr())
	}
}

// A connection that is not saved reports no label.
func TestGTKUnsavedConnectionHasNoLabel(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.slow()
	log := s.watch(t)
	m := startMurmur(t)
	l := s.watchLabels(t)
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	l.wait(t, "connected", "")
	c.drop()
	eventually(t, "the wait for the reconnect", func() bool { return len(log.waited()) == 1 })
	if w := log.waited()[0]; w.Label != "" || w.Server != m.addr() {
		t.Errorf("reconnecting to %q at %q, want only the address %q", w.Label, w.Server, m.addr())
	}
}

// The Server Manager's banner calls the connected server by its label, or
// by its address without one, and follows a change while it is open.
func TestGTKManagerBannerNamesTheServer(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	e := testerAt(m, "Demo")
	s.st.SetServers([]settings.ServerEntry{e})
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	var banner *adw.Banner
	onMain(func() {
		dialog, _, _ := s.ctrl.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(s.ctrl.win)
		banner = findBanner(dialog)
	})
	if banner == nil {
		t.Fatal("no banner in the dialog")
	}
	shown := func(text string) (ok bool) {
		onMain(func() { ok = banner.Revealed() && banner.Title() == text })
		return ok
	}
	const rest = ". Connecting to another server ends this connection."
	eventually(t, "the label in the banner", func() bool { return shown("Connected to Demo" + rest) })
	e.Label = "Renamed"
	onMain(func() { s.ctrl.setServers([]settings.ServerEntry{e}) })
	eventually(t, "the new label in the banner", func() bool { return shown("Connected to Renamed" + rest) })
	e.Label = ""
	onMain(func() { s.ctrl.setServers([]settings.ServerEntry{e}) })
	eventually(t, "the address in the banner", func() bool { return shown("Connected to " + m.addr() + rest) })
}

func findBanner(w gtk.Widgetter) *adw.Banner {
	if b, ok := w.(*adw.Banner); ok {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := findBanner(c); b != nil {
			return b
		}
	}
	return nil
}
