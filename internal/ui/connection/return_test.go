package connection

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
)

// belowLocked is a server with the channels Locked (7), whose password is
// "geheim", and Below (8) in it.
var belowLocked = connMode{locked: 7, lockToken: "geheim", below: 8}

// notReturned collects what the user is told about the way back.
func notReturned(t *testing.T, s *session) func() []string {
	var mu sync.Mutex
	var got []string
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.NotReturned) {
		mu.Lock()
		got = append(got, fmt.Sprintf("%q gone %v", ev.Path, ev.Gone))
		mu.Unlock()
	}))
	return func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(got) }
}

// join moves the user as a click in the channel tree does.
func (s *session) join(t *testing.T, id uint32) {
	t.Helper()
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(id)})
	waitUntil(t, "the move", func() bool { return s.inChannel(id) })
}

// back waits for the reconnect after c dropped.
func (s *session) back(t *testing.T, m *murmur) *murmurConn {
	t.Helper()
	c := m.next(t)
	c.waitSynced(t)
	s.waitConnected(t)
	return c
}

// An automatic reconnect leads to the channel the user was in last, also
// after a link; the user is moved at most once.
func TestGTKReconnectGoesWhereTheUserWas(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name  string
		moves []uint32 // each before the connection drops once
	}{
		{"another channel", []uint32{8}},
		{"the link's", []uint32{7}},
		{"the root channel", []uint32{0}},
		{"moving on between two drops", []uint32{0, 8, 7}},
	} {
		for _, link := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, link %v", tt.name, link), func(t *testing.T) {
				s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
				told := notReturned(t, s)
				m.then(belowLocked, belowLocked)
				s.fast()
				var c *murmurConn
				if link {
					c = followLink(t, s, m)
					waitUntil(t, "the user to be in the link's channel", func() bool { return s.inChannel(7) })
				} else {
					c = s.connect(t, m)
					c.waitSynced(t)
					s.waitConnected(t)
				}
				for _, to := range tt.moves {
					s.join(t, to)
					c.drop()
					c = s.back(t, m)
					waitUntil(t, "the user to be back", func() bool { return s.inChannel(to) })
					time.Sleep(50 * time.Millisecond) // a move elsewhere would come
					if !s.inChannel(to) {
						t.Errorf("not in channel %d any more", to)
					}
				}
				if got := told(); len(got) != 0 {
					t.Errorf("told %q", got)
				}
			})
		}
	}
}

// If the last channel is gone or closed to the user, they stay where the
// server put them: nothing is asked, they are told once, and the next
// reconnect does not try again.
func TestGTKReconnectWithoutTheLastChannel(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name string
		then connMode
		want string
	}{
		{"another password", connMode{locked: 7, lockToken: "neu"}, `["Locked"] gone false`},
		{"removed", connMode{}, `["Locked"] gone true`},
		{"full", connMode{locked: 7, lockToken: "geheim", full: 7}, ""}, // the chat has the server's answer
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
			told := notReturned(t, s)
			m.mu.Lock()
			m.script = nil
			m.mu.Unlock()
			m.then(belowLocked, tt.then, belowLocked)
			s.fast()
			c := s.connect(t, m)
			c.waitSynced(t)
			s.waitConnected(t)
			s.join(t, 7)
			c.drop()
			c = s.back(t, m)
			waitUntil(t, "the user to be told", func() bool { return len(told()) > 0 || tt.want == "" })
			time.Sleep(200 * time.Millisecond) // a question would be there
			if shownAlert(s) != nil {
				t.Error("asked for the password")
			}
			c.drop()
			s.back(t, m)
			time.Sleep(100 * time.Millisecond) // a move would come
			if got := told(); strings.Join(got, "; ") != tt.want || !s.inChannel(0) {
				t.Errorf("told %q, want %q; in the root channel: %v", got, tt.want, s.inChannel(0))
			}
		})
	}
}

// The connection drops again before the server has moved the user back:
// the next reconnect still leads there.
func TestGTKReconnectDroppedOnTheWayBack(t *testing.T) {
	needGTK(t)
	s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
	stuck := belowLocked
	stuck.noAnswer = 8
	m.mu.Lock()
	m.script = nil
	m.mu.Unlock()
	m.then(belowLocked, stuck, belowLocked)
	s.fast()
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	s.join(t, 8)
	c.drop()
	c = s.back(t, m)
	time.Sleep(50 * time.Millisecond)
	c.drop()
	s.back(t, m)
	waitUntil(t, "the user to be back", func() bool { return s.inChannel(8) })
}

// Connecting by hand leaves the place to the server.
func TestGTKConnectingByHandGoesNowhere(t *testing.T) {
	needGTK(t)
	s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
	m.then(belowLocked, belowLocked, belowLocked)
	s.fast()
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	s.join(t, 7)
	c.drop()
	s.back(t, m)
	waitUntil(t, "the user to be back", func() bool { return s.inChannel(7) })
	c = s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	time.Sleep(100 * time.Millisecond) // a move would come
	if !s.inChannel(0) {
		t.Error("moved after connecting by hand")
	}
}
