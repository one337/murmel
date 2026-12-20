package connection

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// noticeRecorder records the search notices the controller sends and
// withdraws, in order; only touched on the main thread. With unsent set,
// none goes out, as with the window active or without a session bus.
type noticeRecorder struct {
	events []string
	unsent bool
}

// recordNotices points the controller's search notices at a recorder.
func recordNotices(s *session) *noticeRecorder {
	r := &noticeRecorder{}
	onMain(func() {
		s.ctrl.UseSearchNotices(func(n ui.SearchNotice) bool {
			if r.unsent {
				r.events = append(r.events, "unsent "+n.Title)
				return false
			}
			r.events = append(r.events, fmt.Sprintf("send %s | %s | switch %v", n.Title, n.Body, n.Switch))
			return true
		}, func() { r.events = append(r.events, "withdraw") })
	})
	return r
}

func (r *noticeRecorder) copyEvents() []string {
	var out []string
	onMain(func() { out = slices.Clone(r.events) })
	return out
}

// waitEvents waits until the recorder holds exactly want.
func (r *noticeRecorder) waitEvents(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := r.copyEvents()
		if slices.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("notices %q, want %q", got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// keepsEvents fails when the recorder changes from want within d.
func (r *noticeRecorder) keepsEvents(t *testing.T, d time.Duration, want ...string) {
	t.Helper()
	time.Sleep(d)
	if got := r.copyEvents(); !slices.Equal(got, want) {
		t.Fatalf("notices %q, want %q", got, want)
	}
}

const (
	offerNorth = "send Switch to “North Group”? | Disconnects “Game Night”. | switch true"
	offerSouth = "send Switch to “South Group”? | Disconnects “Game Night”. | switch true"
)

// switchSetup connects to a first server saved as "Game Night" and saves
// a second one as "North Group" (trusted); search notices are recorded.
func switchSetup(t *testing.T) (s *session, m2 *murmur, c1 *murmurConn, e2 settings.ServerEntry, r *noticeRecorder) {
	t.Helper()
	m1 := startMurmur(t)
	m2 = startMurmur(t)
	s = newSession(t)
	e1 := savedFor(t, m1, "Game Night", "Tester")
	e2 = savedFor(t, m2, "North Group", "Second")
	s.st.SetServers([]settings.ServerEntry{e1, e2})
	s.trust(t, m2)
	r = recordNotices(s)
	c1 = s.connect(t, m1)
	c1.waitSynced(t)
	s.waitConnected(t)
	return s, m2, c1, e2, r
}

// offerShown chooses e2 behind and checks that only the notice asks.
func offerShown(t *testing.T, s *session, m2 *murmur, e2 settings.ServerEntry, r *noticeRecorder) {
	t.Helper()
	onMain(func() {
		if s.ctrl.ConnectFromSearch(e2, false) {
			t.Error("the window is to come forward for a switch behind")
		}
	})
	r.waitEvents(t, offerNorth)
	if a := shownAlert(s); a != nil {
		t.Errorf("asked %q in the window, want the notice alone", a.Heading())
	}
	m2.noMoreConnections(t, 200*time.Millisecond)
}

// Behind another window, choosing another server asks by notification
// and keeps the connection.
func TestGTKSearchBehindOffersTheSwitch(t *testing.T) {
	needGTK(t)
	s, m2, c1, e2, r := switchSetup(t)
	offerShown(t, s, m2, e2, r)
	if _, _, _, closed := c1.state(); closed {
		t.Error("the offer closed the connection")
	}
}

// A click on the offer asks in the window, naming both servers.
func TestGTKSearchOfferClickAsksInTheWindow(t *testing.T) {
	needGTK(t)
	s, m2, _, e2, r := switchSetup(t)
	offerShown(t, s, m2, e2, r)
	onMain(func() { s.ctrl.ShowSwitch() })
	r.waitEvents(t, offerNorth, "withdraw")
	waitUntil(t, "the question", func() bool { return shownAlert(s) != nil })
	onMain(func() {
		a := shownAlertNow(s)
		if a.Heading() != "Switch Server?" || !strings.Contains(a.Body(), "“North Group”") || !strings.Contains(a.Body(), "“Game Night”") {
			t.Errorf("question %q / %q, want it to name both servers", a.Heading(), a.Body())
		}
		a.Emit("response", "switch")
		a.Close()
	})
	m2.next(t).waitSynced(t)
}

// The offer's button switches without a question in the window and tells
// when the new connection is there.
func TestGTKSearchOfferButtonSwitchesAndTellsTheConnection(t *testing.T) {
	needGTK(t)
	s, m2, c1, e2, r := switchSetup(t)
	offerShown(t, s, m2, e2, r)
	onMain(func() {
		if !s.ctrl.SwitchNow() {
			t.Error("the switch was refused")
		}
	})
	c2 := m2.next(t)
	c2.waitSynced(t)
	waitUntil(t, "the old connection closed", func() bool { _, _, _, closed := c1.state(); return closed })
	r.waitEvents(t, offerNorth, "withdraw", "send Connected to “North Group” |  | switch false")
	if a := shownAlert(s); a != nil {
		t.Errorf("asked %q in the window, want no question", a.Heading())
	}
}

// The offer ends with the connection it would end: withdrawn, and its
// click and button no longer switch.
func TestGTKSearchOfferEndsWithTheConnection(t *testing.T) {
	needGTK(t)
	s, m2, _, e2, r := switchSetup(t)
	offerShown(t, s, m2, e2, r)
	s.b.Emit(bus.DisconnectRequested{})
	r.waitEvents(t, offerNorth, "withdraw")
	var switched bool
	onMain(func() {
		s.ctrl.ShowSwitch()
		switched = s.ctrl.SwitchNow()
	})
	if switched {
		t.Error("the stale offer switched")
	}
	m2.noMoreConnections(t, 300*time.Millisecond)
	if a := shownAlert(s); a != nil {
		t.Errorf("asked %q, want no question", a.Heading())
	}
}

// The same holds when the server ends the connection.
func TestGTKSearchOfferEndsWhenTheServerLeaves(t *testing.T) {
	needGTK(t)
	s, m2, c1, e2, r := switchSetup(t)
	s.st.SetAutoReconnect(false)
	offerShown(t, s, m2, e2, r)
	c1.drop()
	r.waitEvents(t, offerNorth, "withdraw")
	var switched bool
	onMain(func() { switched = s.ctrl.SwitchNow() })
	if switched {
		t.Error("the stale offer switched")
	}
	m2.noMoreConnections(t, 300*time.Millisecond)
}

// The offer ends when the chosen connection is removed from the saved
// ones.
func TestGTKSearchOfferEndsWithTheSavedConnection(t *testing.T) {
	needGTK(t)
	s, m2, c1, e2, r := switchSetup(t)
	offerShown(t, s, m2, e2, r)
	onMain(func() { s.ctrl.setServers(s.st.Servers()[:1]) })
	r.waitEvents(t, offerNorth, "withdraw")
	var switched bool
	onMain(func() { switched = s.ctrl.SwitchNow() })
	if switched {
		t.Error("the offer of a removed connection switched")
	}
	m2.noMoreConnections(t, 300*time.Millisecond)
	if _, _, _, closed := c1.state(); closed {
		t.Error("the connection was closed")
	}
}

// A newer choice replaces the offer; its button switches to the newer
// one. A question in the window about an earlier choice is closed.
func TestGTKSearchNewerChoiceReplacesTheOffer(t *testing.T) {
	needGTK(t)
	s, m2, _, e2, r := switchSetup(t)
	m3 := startMurmur(t)
	e3 := savedFor(t, m3, "South Group", "Third")
	s.st.SetServers(append(s.st.Servers(), e3))
	s.trust(t, m3)
	onMain(func() { s.ctrl.ConnectFromSearch(e2, true) })
	waitUntil(t, "the question in the window", func() bool { return shownAlert(s) != nil })
	onMain(func() { s.ctrl.ConnectFromSearch(e3, false) })
	r.waitEvents(t, offerSouth)
	waitUntil(t, "the question closed", func() bool { return shownAlert(s) == nil })
	onMain(func() { s.ctrl.SwitchNow() })
	m3.next(t).waitSynced(t)
	m2.noMoreConnections(t, 300*time.Millisecond)
}

// When the offer cannot go out, the question is asked in the window.
func TestGTKSearchUnsentOfferAsksInTheWindow(t *testing.T) {
	needGTK(t)
	s, m2, _, e2, r := switchSetup(t)
	onMain(func() {
		r.unsent = true
		s.ctrl.ConnectFromSearch(e2, false)
	})
	waitUntil(t, "the question in the window", func() bool { return shownAlert(s) != nil })
	if got := r.copyEvents(); !slices.Equal(got, []string{"unsent Switch to “North Group”?"}) {
		t.Errorf("notices %q, want the one attempt", got)
	}
	var switched bool
	onMain(func() { switched = s.ctrl.SwitchNow() })
	if switched {
		t.Error("an offer that never went out switched")
	}
	m2.noMoreConnections(t, 300*time.Millisecond)
}

// In front, choosing another server asks in the window and sends nothing.
func TestGTKSearchInFrontSendsNoNotice(t *testing.T) {
	needGTK(t)
	s, _, _, e2, r := switchSetup(t)
	onMain(func() { s.ctrl.ConnectFromSearch(e2, true) })
	waitUntil(t, "the question in the window", func() bool { return shownAlert(s) != nil })
	r.keepsEvents(t, 100*time.Millisecond)
}

// Behind another window, the result of the server Murmel is connected to
// tells so by notification, like any other result there, and leaves the
// connection alone; the notice goes once the connection ends. In front, or
// when it cannot be sent, the window comes forward instead.
func TestGTKSearchBehindTellsTheShownConnection(t *testing.T) {
	needGTK(t)
	s, m2, c1, _, r := switchSetup(t)
	e1 := s.st.Servers()[0]
	choose := func(front, want bool) {
		t.Helper()
		onMain(func() {
			if show := s.ctrl.ConnectFromSearch(e1, front); show != want {
				t.Errorf("in front %v: the window is to come forward %v, want %v", front, show, want)
			}
		})
	}
	const told = "send Already connected to “Game Night” |  | switch false"
	choose(false, false)
	r.waitEvents(t, told)
	choose(true, true)
	r.waitEvents(t, told, "withdraw")
	onMain(func() { r.unsent = true })
	choose(false, true)
	onMain(func() { r.unsent = false })
	choose(false, false)
	want := []string{told, "withdraw", "unsent Already connected to “Game Night”", told}
	r.waitEvents(t, want...)
	// A click has nothing to ask: it only takes the notice back.
	onMain(func() { s.ctrl.ShowSwitch() })
	want = append(want, "withdraw")
	r.waitEvents(t, want...)
	choose(false, false)
	want = append(want, told)
	if _, _, _, closed := c1.state(); closed || shownAlert(s) != nil {
		t.Errorf("connection closed %v, asked %v; want it left alone", closed, shownAlert(s) != nil)
	}
	m2.noMoreConnections(t, 100*time.Millisecond)
	s.b.Emit(bus.DisconnectRequested{})
	r.waitEvents(t, append(want, "withdraw")...)
}

// disconnectedSetup saves m as "Game Night" without connecting; search
// notices are recorded.
func disconnectedSetup(t *testing.T, m *murmur) (*session, settings.ServerEntry, *noticeRecorder) {
	t.Helper()
	s := newSession(t)
	e := savedFor(t, m, "Game Night", "Searcher")
	s.st.SetServers([]settings.ServerEntry{e})
	return s, e, recordNotices(s)
}

// Behind another window, a result connects at once and tells when the
// connection is there; the notice goes once the connection ends. In front
// nothing is told.
func TestGTKSearchBehindTellsTheConnection(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	s.trust(t, m)
	onMain(func() {
		if s.ctrl.ConnectFromSearch(e, false) {
			t.Error("the window is to come forward")
		}
	})
	m.next(t).waitSynced(t)
	r.waitEvents(t, "send Connected to “Game Night” |  | switch false")
	s.b.Emit(bus.DisconnectRequested{})
	r.waitEvents(t, "send Connected to “Game Night” |  | switch false", "withdraw")

	onMain(func() { s.ctrl.ConnectFromSearch(e, true) })
	m.next(t).waitSynced(t)
	r.keepsEvents(t, 200*time.Millisecond, "send Connected to “Game Night” |  | switch false", "withdraw")
}

// A connection that ends by itself takes its notice along.
func TestGTKSearchConnectedNoticeEndsWithTheConnection(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	s.trust(t, m)
	s.st.SetAutoReconnect(false)
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	c := m.next(t)
	c.waitSynced(t)
	r.waitEvents(t, "send Connected to “Game Night” |  | switch false")
	c.drop()
	r.waitEvents(t, "send Connected to “Game Night” |  | switch false", "withdraw")
}

// A new certificate is asked for in the window and told by notification;
// once trusted, the connection is told.
func TestGTKSearchBehindTellsTheCertificateQuestion(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	asks := "send Connecting to “Game Night” | Murmel needs an answer to connect. | switch false"
	r.waitEvents(t, asks)
	waitUntil(t, "the certificate question", func() bool { return shownAlert(s) != nil })
	onMain(func() {
		a := shownAlertNow(s)
		if a.Heading() != "New Server Certificate" {
			t.Errorf("asked %q, want the certificate", a.Heading())
		}
		a.Emit("response", "trust")
		a.Close()
	})
	m.next(t).waitSynced(t)
	r.waitEvents(t, asks, "send Connected to “Game Night” |  | switch false")
}

// A password the server wants is told the same way.
func TestGTKSearchBehindTellsThePasswordQuestion(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	s.trust(t, m)
	m.then(modeReject(MumbleProto.Reject_WrongServerPW))
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	r.waitEvents(t, "send Connecting to “Game Night” | Murmel needs an answer to connect. | switch false")
	waitUntil(t, "the password question", func() bool {
		a := shownAlert(s)
		return a != nil && a.Heading() == "Password Required"
	})
}

// A name registered by someone else is told the same way.
func TestGTKSearchBehindTellsTheRegisteredNameQuestion(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	s.trust(t, m)
	m.then(modeReject(MumbleProto.Reject_WrongUserPW))
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	r.waitEvents(t, "send Connecting to “Game Night” | Murmel needs an answer to connect. | switch false")
	waitUntil(t, "the name question", func() bool {
		a := shownAlert(s)
		return a != nil && a.Heading() == "Name Already Registered"
	})
}

// Disconnecting while the connection waits for an answer takes the
// notice back.
func TestGTKSearchDisconnectWithdrawsTheQuestion(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	asks := "send Connecting to “Game Night” | Murmel needs an answer to connect. | switch false"
	r.waitEvents(t, asks)
	s.b.Emit(bus.DisconnectRequested{})
	r.waitEvents(t, asks, "withdraw")
}

// A failed connection is told with the error dialog's text.
func TestGTKSearchBehindTellsTheFailure(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	s.trust(t, m)
	m.then(modeReject(MumbleProto.Reject_ServerFull))
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	r.waitEvents(t, "send Could not connect to “Game Night” | The server has reached its maximum number of users. | switch false")
	waitUntil(t, "the error in the window", func() bool {
		a := shownAlert(s)
		return a != nil && a.Heading() == "Server Full"
	})
}

// A server that cannot be reached is told with the reason.
func TestGTKSearchBehindTellsAnUnreachableServer(t *testing.T) {
	needGTK(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	port, _ := strconv.Atoi(portStr)
	s := newSession(t)
	e := settings.ServerEntry{Name: savedName("Searcher", host, port), Host: host, Port: port, Username: "Searcher", Label: "Game Night"}
	s.st.SetServers([]settings.ServerEntry{e})
	r := recordNotices(s)
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	waitUntil(t, "the failure told", func() bool { return len(r.copyEvents()) == 1 })
	if got := r.copyEvents()[0]; !strings.HasPrefix(got, "send Could not connect to “Game Night” | The server could not be reached:\n") {
		t.Errorf("notice %q, want the failure with its reason", got)
	}
}

// Another connection started meanwhile, to another server or to the
// same one as another user, ends the search's: its notice is withdrawn,
// and neither that connection nor a later one to the search's account,
// started otherwise, is told.
func TestGTKSearchTellsOnlyItsOwnConnection(t *testing.T) {
	needGTK(t)
	m, m2 := startMurmur(t), startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	asks := "send Connecting to “Game Night” | Murmel needs an answer to connect. | switch false"
	r.waitEvents(t, asks)
	c2 := s.connect(t, m2)
	c2.waitSynced(t)
	s.waitConnected(t)
	r.keepsEvents(t, 200*time.Millisecond, asks, "withdraw")

	s.b.Emit(bus.DisconnectRequested{})
	// The request reaches the controller through the bus; until then it is
	// still connected and a search would offer to switch.
	waitUntil(t, "the disconnect", func() bool {
		s.ctrl.mu.Lock()
		defer s.ctrl.mu.Unlock()
		return s.ctrl.client == nil && s.ctrl.lastDial == nil
	})
	s.trust(t, m)
	m.then(modeReject(MumbleProto.Reject_WrongServerPW))
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	r.waitEvents(t, asks, "withdraw", asks)
	m.next(t) // the search's first connection, ended at the certificate
	m.next(t) // and its second, refused for the password
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	r.keepsEvents(t, 200*time.Millisecond, asks, "withdraw", asks, "withdraw")

	onMain(func() { s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Searcher"}) })
	m.next(t).waitSynced(t)
	s.waitConnected(t)
	r.keepsEvents(t, 200*time.Millisecond, asks, "withdraw", asks, "withdraw")
}

// A certificate that cannot be loaded opens the saved connection for
// editing in the window; that is told as a question too.
func TestGTKSearchBehindTellsTheCertificateThatDidNotLoad(t *testing.T) {
	needGTK(t)
	m := startMurmur(t)
	s, e, r := disconnectedSetup(t, m)
	e.IdentityID = "missing"
	s.st.SetServers([]settings.ServerEntry{e})
	onMain(func() { s.ctrl.ConnectFromSearch(e, false) })
	r.waitEvents(t, "send Connecting to “Game Night” | Murmel needs an answer to connect. | switch false")
	m.noMoreConnections(t, 200*time.Millisecond)
}
