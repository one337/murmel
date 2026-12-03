package connection

import (
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// The tests in this file break the connection to a test server in this
// process and watch the automatic reconnect: which attempts follow, and
// what the user is told.

// connLog records the connection events of a session.
type connLog struct {
	mu     sync.Mutex
	starts []bool // ConnectionStarting.Reconnect, in order
	errors []bus.ConnectError
}

func (s *session) watch(t *testing.T) *connLog {
	t.Helper()
	l := &connLog{}
	stop1 := bus.Subscribe(s.b, func(ev bus.ConnectionStarting) {
		l.mu.Lock()
		l.starts = append(l.starts, ev.Reconnect)
		l.mu.Unlock()
	})
	stop2 := bus.Subscribe(s.b, func(ev bus.ConnectError) {
		l.mu.Lock()
		l.errors = append(l.errors, ev)
		l.mu.Unlock()
	})
	t.Cleanup(func() { stop1(); stop2() })
	return l
}

// failures returns the errors other than the reconnect notice.
func (l *connLog) failures() []bus.ConnectError {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []bus.ConnectError
	for _, e := range l.errors {
		if e.Text != i18n.Tr("Reconnecting…") {
			out = append(out, e)
		}
	}
	return out
}

func (l *connLog) freshStarts() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.starts {
		if !r {
			n++
		}
	}
	return n
}

// fast makes the session's reconnect wait milliseconds instead of seconds.
func (s *session) fast() {
	onMain(func() {
		s.ctrl.backoffInitial = 20 * time.Millisecond
		s.ctrl.backoffMax = 80 * time.Millisecond
	})
}

// noMoreConnections fails if the client connects again within d.
func (m *murmur) noMoreConnections(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case <-m.conns:
		t.Fatal("the client connected again")
	case <-time.After(d):
	}
}

func (c *murmurConn) waitSynced(t *testing.T) {
	t.Helper()
	waitUntil(t, "the connection to sync", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.synced
	})
}

func (s *session) waitConnected(t *testing.T) {
	t.Helper()
	waitUntil(t, "the window to show the connection", func() bool {
		return s.b.State().Connection == bus.StateConnected
	})
}

// While the server is not back, every failed attempt is followed by
// another one, without an error dialog, until the server answers.
func TestGTKReconnectKeepsTryingUntilTheServerIsBack(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	m.then(modeCloseAtAccept, modeCloseAfterAuth, modeReject(MumbleProto.Reject_ServerFull),
		modeReject(MumbleProto.Reject_UsernameInUse), modeCloseAfterAuth)
	c1.drop()
	for range 5 {
		m.next(t)
	}
	m.next(t).waitSynced(t)
	s.waitConnected(t)
	if f := log.failures(); len(f) != 0 {
		t.Errorf("the user was told of failed attempts: %+v", f)
	}
	if n := log.freshStarts(); n != 1 {
		t.Errorf("%d fresh connection starts, want only the first", n)
	}
}

// A rejection the user has to answer ends the reconnect.
func TestGTKReconnectEndsOnRejection(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	m.then(modeReject(MumbleProto.Reject_InvalidUsername))
	c1.drop()
	m.next(t)
	waitUntil(t, "the rejection to be reported", func() bool { return len(log.failures()) == 1 })
	if r := log.failures()[0].Reason; r != bus.RejectUserName {
		t.Errorf("reported reason %v, want %v", r, bus.RejectUserName)
	}
	m.noMoreConnections(t, 600*time.Millisecond)
}

// A name registered with a certificate that the server refuses because of
// the password gets one attempt without it, as part of the same reconnect.
func TestGTKReconnectWithoutTheRefusedPassword(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	log := s.watch(t)
	m := startMurmur(t)
	id, err := s.mgr.Generate("Tester", "")
	if err != nil {
		t.Fatal(err)
	}
	s.trust(t, m)
	onMain(func() {
		s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Tester", password: "server-pw", identity: id})
	})
	c1 := m.next(t)
	c1.waitSynced(t)
	m.then(modeReject(MumbleProto.Reject_WrongUserPW))
	c1.drop()
	c2 := m.next(t)
	c3 := m.next(t)
	c3.waitSynced(t)
	s.waitConnected(t)
	c2.mu.Lock()
	pw2 := c2.password
	c2.mu.Unlock()
	c3.mu.Lock()
	pw3 := c3.password
	c3.mu.Unlock()
	if pw2 != "server-pw" || pw3 != "" {
		t.Errorf("passwords sent: %q, then %q; want the password, then none", pw2, pw3)
	}
	if f := log.failures(); len(f) != 0 {
		t.Errorf("the user was told of failed attempts: %+v", f)
	}
	if n := log.freshStarts(); n != 1 {
		t.Errorf("%d fresh connection starts, want only the first", n)
	}
}

// A first connection that fails is reported and not tried again.
func TestGTKFirstConnectionIsNotRetried(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	log := s.watch(t)
	m := startMurmur(t)
	m.then(modeCloseAfterAuth)
	s.connect(t, m)
	waitUntil(t, "the failure to be reported", func() bool { return len(log.failures()) == 1 })
	m.noMoreConnections(t, 600*time.Millisecond)
}

// Without automatic reconnects a dropped connection stays dropped.
func TestGTKNoReconnectWhenTurnedOff(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	s.st.SetAutoReconnect(false)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	c1.drop()
	m.noMoreConnections(t, 600*time.Millisecond)
}

// A server that accepts the connection and then stays silent ends the
// attempt after the connect timeout: reported for a first connection,
// tried again during a reconnect.
func TestGTKSilentServerTimesOut(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	const timeout = 300 * time.Millisecond
	onMain(func() { s.ctrl.dialTimeout = timeout })
	log := s.watch(t)
	m := startMurmur(t)
	m.then(modeSilent)
	start := time.Now()
	s.connect(t, m)
	waitUntil(t, "the silent server to be reported", func() bool { return len(log.failures()) == 1 })
	if d := time.Since(start); d < timeout {
		t.Errorf("gave up after %v, before the timeout", d)
	}

	c := s.connect(t, m)
	c.waitSynced(t)
	m.then(modeSilent)
	c.drop()
	m.next(t)
	m.next(t).waitSynced(t)
	s.waitConnected(t)
	if f := log.failures(); len(f) != 1 {
		t.Errorf("failures reported: %+v, want only the first", f)
	}
}

// The attempt without the refused password is a connection of its own:
// when the user already opened as many as the server tolerates, it is not
// made and the user is asked instead.
func TestGTKAttemptWithoutPasswordNeedsRoom(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	log := s.watch(t)
	m := startMurmur(t)
	id, err := s.mgr.Generate("Tester", "")
	if err != nil {
		t.Fatal(err)
	}
	s.trust(t, m)
	m.then(modeReject(MumbleProto.Reject_WrongUserPW))
	onMain(func() {
		now := time.Now()
		for range autoConnLimit - 1 {
			s.ctrl.limit.add(m.addr(), now)
		}
		s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Tester", password: "server-pw", identity: id})
	})
	m.next(t)
	waitUntil(t, "the rejection to be reported", func() bool { return len(log.failures()) == 1 })
	m.noMoreConnections(t, 600*time.Millisecond)
}

// kick removes the user from the server as an operator does, then closes
// the connection like murmur.
func (c *murmurConn) kick(t *testing.T, ban bool, reason string) {
	t.Helper()
	const operator = murmurSession + 1
	for _, m := range []proto.Message{
		&MumbleProto.UserState{Session: proto.Uint32(operator), Name: proto.String("Operator"), ChannelId: proto.Uint32(0)},
		&MumbleProto.UserRemove{Session: proto.Uint32(murmurSession), Actor: proto.Uint32(operator),
			Reason: proto.String(reason), Ban: proto.Bool(ban)},
	} {
		if err := c.conn.WriteProto(m); err != nil {
			t.Fatal(err)
		}
	}
	c.drop()
}

// A user an operator kicked or banned stays disconnected, and the window
// learns who removed them and why before the disconnect.
func TestGTKNoReconnectAfterKick(t *testing.T) {
	for _, tc := range []struct {
		name string
		ban  bool
		want bus.DisconnectReason
	}{
		{"kicked", false, bus.DisconnectKicked},
		{"banned", true, bus.DisconnectBanned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			needGTK(t)
			s := newSession(t)
			s.fast()
			var mu sync.Mutex
			var reasons []bus.DisconnectReason
			var removed []bus.UserRemoved // those that came before a disconnect
			stop := bus.Subscribe(s.b, func(ev bus.Disconnected) {
				mu.Lock()
				reasons = append(reasons, ev.Reason)
				mu.Unlock()
			})
			t.Cleanup(stop)
			stopRemoved := bus.Subscribe(s.b, func(ev bus.UserRemoved) {
				mu.Lock()
				if len(reasons) == 0 {
					removed = append(removed, ev)
				}
				mu.Unlock()
			})
			t.Cleanup(stopRemoved)
			m := startMurmur(t)
			c1 := s.connect(t, m)
			c1.waitSynced(t)
			s.waitConnected(t)
			c1.kick(t, tc.ban, "test")
			waitUntil(t, "the window to see the disconnect", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(reasons) > 0
			})
			mu.Lock()
			got := reasons[0]
			rm := removed
			mu.Unlock()
			if got != tc.want {
				t.Errorf("disconnect reason %v, want %v", got, tc.want)
			}
			if len(rm) != 1 || rm[0].Session != murmurSession || rm[0].ActorName != "Operator" ||
				rm[0].Reason != "test" || rm[0].Banned != tc.ban {
				t.Errorf("removals before the disconnect: %+v", rm)
			}
			m.noMoreConnections(t, 600*time.Millisecond)
		})
	}
}
