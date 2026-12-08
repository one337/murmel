package connection

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
)

// takeoverHold stops the dial right after Dial returned, before the
// controller takes the connection over: the dial goroutine logs
// "connected" in between, and this log handler holds it there until
// released.
type takeoverHold struct {
	next    slog.Handler
	mu      sync.Mutex
	reached chan struct{} // closed when the dial reaches the line
	release chan struct{} // closing it lets the dial go on
	seen    bool
}

func (h *takeoverHold) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }
func (h *takeoverHold) WithAttrs(a []slog.Attr) slog.Handler           { return h }
func (h *takeoverHold) WithGroup(string) slog.Handler                  { return h }
func (h *takeoverHold) Handle(ctx context.Context, r slog.Record) error {
	err := h.next.Handle(ctx, r)
	if r.Message != "connected" {
		return err
	}
	h.mu.Lock()
	first := !h.seen
	h.seen = true
	h.mu.Unlock()
	if first {
		close(h.reached)
		<-h.release
	}
	return err
}

// holdTakeover installs the handler for the test.
func holdTakeover(t *testing.T) *takeoverHold {
	t.Helper()
	before := slog.Default()
	// Not before's handler: slog's default one writes through the log
	// package, which SetDefault sends back here.
	h := &takeoverHold{next: slog.NewTextHandler(os.Stderr, nil), reached: make(chan struct{}), release: make(chan struct{})}
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() {
		select {
		case <-h.release:
		default:
			close(h.release)
		}
		slog.SetDefault(before)
	})
	return h
}

// waitHeld waits until the dial is held before the takeover. If the
// controller takes the connection over without passing the log line, the
// order cannot be forced: the test fails at once and says so.
func (h *takeoverHold) waitHeld(t *testing.T, s *session) {
	t.Helper()
	for {
		select {
		case <-h.reached:
			return
		default:
		}
		s.ctrl.mu.Lock()
		taken := s.ctrl.client != nil
		s.ctrl.mu.Unlock()
		if taken {
			t.Fatal(`the controller took the connection over without logging "connected" first: ` +
				`this test can no longer hold the dial between Dial and the takeover`)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// dropBeforeTakeover connects, holds the dial after Dial returned, lets
// end make the server end the connection, waits until the main loop has
// seen the drop, and then lets the takeover go on.
func dropBeforeTakeover(t *testing.T, s *session, m *murmur, end func(*murmurConn)) {
	t.Helper()
	h := holdTakeover(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	h.waitHeld(t, s)
	end(c1)
	waitUntil(t, "the window to learn of the drop", func() bool {
		return s.b.State().Connection != bus.StateConnected
	})
	onMain(func() {}) // the drop's handling on the main loop has run
	close(h.release)
}

// A server that ends the connection right after the sync, before the
// controller took it over: Murmel notices and connects again.
func TestGTKDropBeforeTakeoverReconnects(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	m := startMurmur(t)
	dropBeforeTakeover(t, s, m, (*murmurConn).drop)
	c2 := m.next(t)
	c2.waitSynced(t)
	s.waitConnected(t)
}

// A server that kicks the user right after the sync, before the
// controller took the connection over: no reconnect, the start page says
// so, and no connection is held.
func TestGTKKickBeforeTakeoverEndsTheConnection(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	m := startMurmur(t)
	dropBeforeTakeover(t, s, m, func(c *murmurConn) { c.kick(t, false, "go away") })
	m.noMoreConnections(t, 600*time.Millisecond)
	s.ctrl.mu.Lock()
	held := s.ctrl.client != nil
	s.ctrl.mu.Unlock()
	if held {
		t.Error("the controller holds the ended connection")
	}
	found := false
	onMain(func() { found = hasLabel(s.app.Window(), "Kicked From the Server") })
	if !found {
		t.Error("the start page does not say that the server kicked the user")
	}
}

// An end of a connection that was never taken over does not carry over to
// the next one: connecting anew meanwhile gives a connection that stays.
func TestGTKEarlyEndDoesNotEndTheNextConnection(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.slow()
	m := startMurmur(t)
	h := holdTakeover(t)
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	h.waitHeld(t, s)
	c1.drop()
	waitUntil(t, "the window to learn of the drop", func() bool {
		return s.b.State().Connection != bus.StateConnected
	})
	onMain(func() {}) // the drop's handling on the main loop has run
	c2 := s.connect(t, m)
	c2.waitSynced(t)
	s.waitConnected(t)
	close(h.release)
	m.noMoreConnections(t, 600*time.Millisecond)
	if s.b.State().Connection != bus.StateConnected {
		t.Error("the window no longer shows the connection")
	}
	s.ctrl.mu.Lock()
	held := s.ctrl.client != nil
	s.ctrl.mu.Unlock()
	if !held {
		t.Error("the controller let go of the new connection")
	}
}
