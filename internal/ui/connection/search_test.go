package connection

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// savedFor is a saved connection to the test server m for username.
func savedFor(t *testing.T, m *murmur, label, username string) settings.ServerEntry {
	t.Helper()
	host, portStr, err := net.SplitHostPort(m.addr())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	return settings.ServerEntry{Name: savedName(username, host, port), Host: host, Port: port, Username: username, Label: label}
}

// A search result connects at once while Murmel shows no connection,
// with the saved password.
func TestGTKSearchResultConnectsWhenDisconnected(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s := newSession(t)
	e := savedFor(t, m, "Game Night", "Searcher")
	s.st.SetServers([]settings.ServerEntry{e})
	s.trust(t, m)
	if err := s.ctrl.passwords.Save(accountOf(e), "search-secret"); err != nil {
		t.Fatal(err)
	}
	onMain(func() { s.ctrl.ConnectFromSearch(e, true) })
	c := m.next(t)
	c.waitSynced(t)
	c.mu.Lock()
	user, pw := c.username, c.password
	c.mu.Unlock()
	if user != "Searcher" || pw != "search-secret" {
		t.Errorf("connected as %q with %q, want the saved account and password", user, pw)
	}
	if a := shownAlert(s); a != nil {
		t.Errorf("asked %q, want no question", a.Heading())
	}
}

// The result of the shown connection keeps it: no question, no new
// connection. The search describes it by its saved label.
func TestGTKSearchResultOfTheShownConnectionKeepsIt(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s := newSession(t)
	e := savedFor(t, m, "Game Night", "Tester")
	s.st.SetServers([]settings.ServerEntry{e})
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)

	var name string
	var shown bool
	onMain(func() {
		sh, ok := s.ctrl.SearchShown()
		name, shown = sh.Name, ok
		s.ctrl.ConnectFromSearch(e, true)
	})
	if !shown || name != "Game Night" {
		t.Errorf("search sees the connection as %q (shown %v), want its label", name, shown)
	}
	m.noMoreConnections(t, 300*time.Millisecond)
	if a := shownAlert(s); a != nil {
		t.Errorf("asked %q, want no question", a.Heading())
	}
	if _, _, _, closed := c.state(); closed {
		t.Error("the connection was closed")
	}
}

// Without a saved label the search names the shown connection by its
// address.
func TestGTKSearchNamesAnUnsavedConnectionByItsAddress(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s := newSession(t)
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	host, port := savedFor(t, m, "", "Tester").Host, savedFor(t, m, "", "Tester").Port
	var name string
	onMain(func() { sh, _ := s.ctrl.SearchShown(); name = sh.Name })
	if want := net.JoinHostPort(host, strconv.Itoa(port)); name != want {
		t.Errorf("search names the connection %q, want %q", name, want)
	}
}

// Choosing another server while connected asks first, naming both;
// cancelling keeps the connection.
func TestGTKSearchResultAsksBeforeSwitchingAndCancelKeeps(t *testing.T) {
	needGTK(t)
	m1, m2 := startMurmur(t), startMurmur(t)
	s := newSession(t)
	e1 := savedFor(t, m1, "Game Night", "Tester")
	e2 := savedFor(t, m2, "North Group", "Second")
	s.st.SetServers([]settings.ServerEntry{e1, e2})
	s.trust(t, m2)
	c1 := s.connect(t, m1)
	c1.waitSynced(t)
	s.waitConnected(t)

	onMain(func() { s.ctrl.ConnectFromSearch(e2, true) })
	waitUntil(t, "the question", func() bool { return shownAlert(s) != nil })
	onMain(func() {
		a := shownAlertNow(s)
		if a.Heading() != "Switch Server?" || !strings.Contains(a.Body(), "“North Group”") || !strings.Contains(a.Body(), "“Game Night”") {
			t.Errorf("question %q / %q, want it to name both servers", a.Heading(), a.Body())
		}
		if a.DefaultResponse() != "cancel" || a.CloseResponse() != "cancel" || a.ResponseLabel("switch") != "_Switch" {
			t.Errorf("default %q, close %q, switch %q: want Cancel as default and close, a Switch button",
				a.DefaultResponse(), a.CloseResponse(), a.ResponseLabel("switch"))
		}
		a.Close() // Escape
	})
	waitUntil(t, "the question closed", func() bool { return shownAlert(s) == nil })
	m2.noMoreConnections(t, 300*time.Millisecond)
	if _, _, _, closed := c1.state(); closed {
		t.Error("cancelling closed the connection")
	}
}

// Agreeing leaves the server and connects to the chosen one.
func TestGTKSearchResultSwitchesAfterAgreeing(t *testing.T) {
	needGTK(t)
	m1, m2 := startMurmur(t), startMurmur(t)
	s := newSession(t)
	e2 := savedFor(t, m2, "North Group", "Second")
	s.st.SetServers([]settings.ServerEntry{e2})
	s.trust(t, m2)
	c1 := s.connect(t, m1)
	c1.waitSynced(t)
	s.waitConnected(t)

	onMain(func() { s.ctrl.ConnectFromSearch(e2, true) })
	waitUntil(t, "the question", func() bool { return shownAlert(s) != nil })
	onMain(func() {
		a := shownAlertNow(s)
		a.Emit("response", "switch")
		a.Close()
	})
	c2 := m2.next(t)
	c2.waitSynced(t)
	c2.mu.Lock()
	user := c2.username
	c2.mu.Unlock()
	if user != "Second" {
		t.Errorf("connected as %q, want the chosen account", user)
	}
	waitUntil(t, "the old connection closed", func() bool { _, _, _, closed := c1.state(); return closed })
}

// A second choice while the question is open replaces it: one question,
// for the newer server.
func TestGTKSearchSecondChoiceReplacesTheQuestion(t *testing.T) {
	needGTK(t)
	m1, m2, m3 := startMurmur(t), startMurmur(t), startMurmur(t)
	s := newSession(t)
	e2 := savedFor(t, m2, "North Group", "Second")
	e3 := savedFor(t, m3, "South Group", "Third")
	s.st.SetServers([]settings.ServerEntry{e2, e3})
	s.trust(t, m3)
	c1 := s.connect(t, m1)
	c1.waitSynced(t)
	s.waitConnected(t)

	onMain(func() { s.ctrl.ConnectFromSearch(e2, true) })
	waitUntil(t, "the first question", func() bool { return shownAlert(s) != nil })
	onMain(func() { s.ctrl.ConnectFromSearch(e3, true) })
	waitUntil(t, "the second question alone", func() bool {
		var n uint
		var body string
		onMain(func() {
			n = s.ctrl.win.(*ui.Window).Dialogs().NItems()
			if a := shownAlertNow(s); a != nil {
				body = a.Body()
			}
		})
		return n == 1 && strings.Contains(body, "“South Group”")
	})
	onMain(func() {
		a := shownAlertNow(s)
		a.Emit("response", "switch")
		a.Close()
	})
	c3 := m3.next(t)
	c3.waitSynced(t)
	m2.noMoreConnections(t, 300*time.Millisecond)
}
