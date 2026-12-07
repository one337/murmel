package connection

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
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
	waits  []bus.Reconnecting
	order  []string // "wait", "start", "ended", "error"
}

func (s *session) watch(t *testing.T) *connLog {
	t.Helper()
	l := &connLog{}
	stops := []func(){
		bus.Subscribe(s.b, func(ev bus.ConnectionStarting) {
			l.mu.Lock()
			l.starts = append(l.starts, ev.Reconnect)
			l.order = append(l.order, "start")
			l.mu.Unlock()
		}),
		bus.Subscribe(s.b, func(ev bus.ConnectError) {
			l.mu.Lock()
			l.errors = append(l.errors, ev)
			l.order = append(l.order, "error")
			l.mu.Unlock()
		}),
		bus.Subscribe(s.b, func(ev bus.Reconnecting) {
			l.mu.Lock()
			l.waits = append(l.waits, ev)
			l.order = append(l.order, "wait")
			l.mu.Unlock()
		}),
		bus.Subscribe(s.b, func(bus.ReconnectEnded) {
			l.mu.Lock()
			l.order = append(l.order, "ended")
			l.mu.Unlock()
		}),
	}
	t.Cleanup(func() {
		for _, stop := range stops {
			stop()
		}
	})
	return l
}

// waited returns the reconnect waits announced so far.
func (l *connLog) waited() []bus.Reconnecting {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]bus.Reconnecting(nil), l.waits...)
}

// count returns how often the event kind (see connLog.order) came.
func (l *connLog) count(kind string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, k := range l.order {
		if k == kind {
			n++
		}
	}
	return n
}

// last returns the kind of the latest event.
func (l *connLog) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.order) == 0 {
		return ""
	}
	return l.order[len(l.order)-1]
}

// failures returns the errors reported to the user.
func (l *connLog) failures() []bus.ConnectError {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]bus.ConnectError(nil), l.errors...)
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
		s.ctrl.reconnectDelays = []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond}
	})
}

// slow makes the session's reconnect wait ten minutes, longer than any
// test runs.
func (s *session) slow() {
	onMain(func() {
		s.ctrl.reconnectDelays = []time.Duration{10 * time.Minute}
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

// waitConnected waits until the window shows the connection and the
// controller has taken it over: the window learns of it from the server's
// sync already, while the dial is still returning.
func (s *session) waitConnected(t *testing.T) {
	t.Helper()
	waitUntil(t, "the window to show the connection", func() bool {
		if s.b.State().Connection != bus.StateConnected {
			return false
		}
		s.ctrl.mu.Lock()
		defer s.ctrl.mu.Unlock()
		return s.ctrl.client != nil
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
	s.waitConnected(t)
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
	// One wait after the drop and one after each failed attempt.
	waits := log.waited()
	if len(waits) != 6 {
		t.Errorf("%d waits announced, want 6", len(waits))
	}
	for _, w := range waits {
		if w.Server != m.addr() {
			t.Errorf("wait announced for %q, want %q", w.Server, m.addr())
		}
	}
	if n := log.count("ended"); n != 0 {
		t.Errorf("the reconnect was reported ended %d times", n)
	}
}

// After a successful reconnect the next drop starts the schedule over:
// its first attempt does not wait for the second step.
func TestGTKReconnectStartsOverAfterConnecting(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	onMain(func() { s.ctrl.reconnectDelays = []time.Duration{20 * time.Millisecond, 10 * time.Minute} })
	log := s.watch(t)
	m := startMurmur(t)
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	for i := range 3 {
		c.drop()
		c = m.next(t)
		c.waitSynced(t)
		s.waitConnected(t)
		waits := log.waited()
		if len(waits) != i+1 {
			t.Fatalf("drop %d: %d waits announced, want %d", i+1, len(waits), i+1)
		}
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
	s.waitConnected(t)
	m.then(modeReject(MumbleProto.Reject_InvalidUsername))
	c1.drop()
	m.next(t)
	waitUntil(t, "the rejection to be reported", func() bool { return len(log.failures()) == 1 })
	if r := log.failures()[0].Reason; r != bus.RejectUserName {
		t.Errorf("reported reason %v, want %v", r, bus.RejectUserName)
	}
	m.noMoreConnections(t, 600*time.Millisecond)
	log.mu.Lock()
	order := strings.Join(log.order, " ")
	log.mu.Unlock()
	if !strings.HasSuffix(order, "ended error") {
		t.Errorf("events %q, want the reconnect to end before the error", order)
	}
}

// A server that takes no new connections for now is tried again, as one
// that is full; nothing is reported as an error.
func TestGTKReconnectGoesOnWithoutNewConnections(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	m.then(modeReject(MumbleProto.Reject_NoNewConnections))
	c1.drop()
	m.next(t)
	m.next(t).waitSynced(t)
	if f := log.failures(); len(f) != 0 {
		t.Errorf("reported %+v, want no error", f)
	}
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
	s.waitConnected(t)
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
	s.waitConnected(t)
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
	s.waitConnected(t)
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

// When data from the server could not be handled, Murmel does not connect
// again by itself: the same data would most likely end it again.
func TestGTKNoReconnectAfterServerDataError(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	var mu sync.Mutex
	var reasons []bus.DisconnectReason
	stop := bus.Subscribe(s.b, func(ev bus.Disconnected) {
		mu.Lock()
		defer mu.Unlock()
		reasons = append(reasons, ev.Reason)
	})
	t.Cleanup(stop)
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	// What the gumble bridge emits when the client closed the connection
	// because of the server's data.
	onMain(func() {
		s.ctrl.mu.Lock()
		cb := s.ctrl.connBus
		s.ctrl.mu.Unlock()
		cb.Emit(bus.Disconnected{Reason: bus.DisconnectServerData})
	})
	waitUntil(t, "the window to see the disconnect", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(reasons) > 0
	})
	mu.Lock()
	got := reasons[0]
	mu.Unlock()
	if got != bus.DisconnectServerData {
		t.Errorf("disconnect reason %v, want %v", got, bus.DisconnectServerData)
	}
	m.noMoreConnections(t, 600*time.Millisecond)
	if w := log.waited(); len(w) != 0 {
		t.Errorf("reconnect waits announced: %+v", w)
	}
}

// Try Now starts the waiting attempt at once and counts toward the
// server's connection limit.
func TestGTKTryNowConnectsAtOnce(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.slow()
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	m.then(modeCloseAfterAuth)
	c1.drop()
	waitUntil(t, "the wait", func() bool { return len(log.waited()) == 1 })
	pressed := time.Now()
	onMain(func() { s.b.Emit(bus.ReconnectNowRequested{}) })
	m.next(t)
	if d := time.Since(pressed); d > 5*time.Second {
		t.Errorf("Try Now connected after %v", d)
	}
	waitUntil(t, "the next wait", func() bool { return len(log.waited()) == 2 })
	var counted int
	onMain(func() { counted = len(s.ctrl.limit.recent(m.addr(), time.Now())) })
	if counted != 2 {
		t.Errorf("%d connections counted, want 2", counted)
	}
	if f := log.failures(); len(f) != 0 {
		t.Errorf("the user was told of failed attempts: %+v", f)
	}
}

// At the server's connection limit Try Now still connects at once, and
// it counts: the automatic attempt after it waits until the limit has
// room, and the wait announced (and shown) is that time.
func TestGTKTryNowAtTheLimit(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	var filled time.Time
	onMain(func() {
		filled = time.Now()
		for range autoConnLimit - 1 { // with the first connection: the limit
			s.ctrl.limit.add(m.addr(), filled)
		}
	})
	m.then(modeCloseAfterAuth)
	c1.drop()
	waitUntil(t, "the wait", func() bool { return len(log.waited()) == 1 })
	if d := time.Until(log.waited()[0].Next); d < time.Minute {
		t.Fatalf("the wait at the limit is %v", d)
	}
	pressed := time.Now()
	onMain(func() { s.b.Emit(bus.ReconnectNowRequested{}) })
	m.next(t)
	if d := time.Since(pressed); d > 5*time.Second {
		t.Errorf("Try Now connected after %v", d)
	}
	waitUntil(t, "the next wait", func() bool { return len(log.waited()) == 2 })
	// Nine connections stay in the window until the filled ones leave it.
	free := filled.Add(autoConnWindow + autoConnMargin)
	if next := log.waited()[1].Next; next.Before(free) || next.After(free.Add(time.Second)) {
		t.Errorf("the automatic attempt after Try Now starts %v after the limit has room", next.Sub(free))
	}
	var counted int
	onMain(func() { counted = len(s.ctrl.limit.recent(m.addr(), time.Now())) })
	if counted != autoConnLimit+1 {
		t.Errorf("%d connections counted, want %d", counted, autoConnLimit+1)
	}
	if f := log.failures(); len(f) != 0 {
		t.Errorf("the user was told of failed attempts: %+v", f)
	}
}

// Try Now does nothing when no reconnect waits.
func TestGTKTryNowWithoutReconnect(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	onMain(func() { s.b.Emit(bus.ReconnectNowRequested{}) })
	m.noMoreConnections(t, 600*time.Millisecond)
	if st := s.b.State().Connection; st != bus.StateConnected {
		t.Errorf("connection state %v after Try Now", st)
	}
}

// Disconnect (Cancel on the start page) and turning automatic reconnects
// off end a reconnect, while it waits and while an attempt is under way.
func TestGTKReconnectCanBeStopped(t *testing.T) {
	for _, how := range []struct {
		name string
		stop func(s *session)
	}{
		{"disconnect", func(s *session) { onMain(func() { s.b.Emit(bus.DisconnectRequested{}) }) }},
		{"turned off", func(s *session) { onMain(func() { s.st.SetAutoReconnect(false) }) }},
	} {
		t.Run(how.name+" while waiting", func(t *testing.T) {
			needGTK(t)
			s := newSession(t)
			s.slow()
			log := s.watch(t)
			m := startMurmur(t)
			c1 := s.connect(t, m)
			c1.waitSynced(t)
			s.waitConnected(t)
			c1.drop()
			waitUntil(t, "the wait", func() bool { return len(log.waited()) == 1 })
			how.stop(s)
			waitUntil(t, "the reconnect to end", func() bool { return log.last() == "ended" })
			onMain(func() { s.b.Emit(bus.ReconnectNowRequested{}) })
			m.noMoreConnections(t, 600*time.Millisecond)
			if f := log.failures(); len(f) != 0 {
				t.Errorf("the user was told of failures: %+v", f)
			}
		})
		t.Run(how.name+" while dialing", func(t *testing.T) {
			needGTK(t)
			s := newSession(t)
			s.fast()
			log := s.watch(t)
			m := startMurmur(t)
			c1 := s.connect(t, m)
			c1.waitSynced(t)
			s.waitConnected(t)
			m.then(modeLate)
			c1.drop()
			m.next(t) // the attempt, which the server answers late
			how.stop(s)
			waitUntil(t, "the reconnect to end", func() bool { return log.count("ended") == 1 })
			m.noMoreConnections(t, 800*time.Millisecond) // the late answer came meanwhile
			if f := log.failures(); len(f) != 0 {
				t.Errorf("the user was told of failures: %+v", f)
			}
			if st := s.b.State().Connection; st == bus.StateConnected {
				t.Error("connected after the reconnect was stopped")
			}
		})
	}
}

// fakeNetwork stands in for the system's network monitor. Main loop only.
type fakeNetwork struct {
	handlers map[coreglib.SignalHandle]func(bool)
	last     coreglib.SignalHandle
}

func (n *fakeNetwork) ConnectNetworkChanged(f func(networkAvailable bool)) coreglib.SignalHandle {
	if n.handlers == nil {
		n.handlers = make(map[coreglib.SignalHandle]func(bool))
	}
	n.last++
	n.handlers[n.last] = f
	return n.last
}

func (n *fakeNetwork) HandlerDisconnect(h coreglib.SignalHandle) { delete(n.handlers, h) }

// change reports a network change on the main loop, as GIO does.
func (n *fakeNetwork) change(available bool) {
	onMain(func() {
		for _, f := range n.handlers {
			f(available)
		}
	})
}

// When the network comes back, a reconnect that waits starts its attempt
// at once instead of after its wait; changes without a network, and any
// change while connected, start nothing.
func TestGTKNetworkBackTriesAtOnce(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.slow()
	var net fakeNetwork
	onMain(func() { s.ctrl.WatchNetwork(&net) })
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	net.change(true)
	m.noMoreConnections(t, 300*time.Millisecond)

	c1.drop()
	waitUntil(t, "the wait", func() bool { return len(log.waited()) == 1 })
	net.change(false)
	m.noMoreConnections(t, 300*time.Millisecond)
	back := time.Now()
	net.change(true)
	m.next(t).waitSynced(t)
	if d := time.Since(back); d > 5*time.Second {
		t.Errorf("connected %v after the network came back", d)
	}
	s.waitConnected(t)
	if n := log.freshStarts(); n != 1 {
		t.Errorf("%d fresh connections, want 1 (the attempt belongs to the reconnect)", n)
	}
	if f := log.failures(); len(f) != 0 {
		t.Errorf("the user was told of failed attempts: %+v", f)
	}
}

// The network coming back does not start an attempt the server's
// connection limit forbids: the attempt moves to when the limit allows.
func TestGTKNetworkBackKeepsTheLimit(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.slow()
	var net fakeNetwork
	onMain(func() { s.ctrl.WatchNetwork(&net) })
	log := s.watch(t)
	m := startMurmur(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	var full time.Time
	onMain(func() {
		now := time.Now()
		for range autoConnLimit - 1 { // with the first connection: the limit
			s.ctrl.limit.add(m.addr(), now)
		}
		full = s.ctrl.limit.notBefore(m.addr(), now)
	})
	c1.drop()
	waitUntil(t, "the wait", func() bool { return len(log.waited()) == 1 })
	net.change(true)
	waitUntil(t, "the earlier wait", func() bool { return len(log.waited()) == 2 })
	next := log.waited()[1].Next
	if next.Before(full) || next.After(full.Add(5*time.Second)) {
		t.Errorf("the attempt waits until %v, the limit allows it at %v", next, full)
	}
	m.noMoreConnections(t, 300*time.Millisecond)
}

// The controller lets go of the network monitor when its context ends.
func TestGTKNetworkWatchEndsWithTheContext(t *testing.T) {
	needGTK(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &Controller{appCtx: ctx}
	var net fakeNetwork
	onMain(func() { c.WatchNetwork(&net) })
	var watched int
	onMain(func() { watched = len(net.handlers) })
	if watched != 1 {
		t.Fatalf("%d handlers on the monitor, want 1", watched)
	}
	cancel()
	waitUntil(t, "the handler to go", func() bool {
		var n int
		onMain(func() { n = len(net.handlers) })
		return n == 0
	})
}
