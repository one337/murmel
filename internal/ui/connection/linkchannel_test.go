package connection

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
)

// followLink connects as a mumble:// link to the channel Locked does.
func followLink(t *testing.T, s *session, m *murmur) *murmurConn {
	t.Helper()
	s.trust(t, m)
	onMain(func() {
		s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Tester", channelPath: []string{"Locked"}})
	})
	c := m.next(t)
	c.waitSynced(t)
	s.waitConnected(t)
	return c
}

// A link into a channel with a password asks for it, as joining the channel
// does; the right one lets the user in. A wrong one is asked for once more,
// and after the second one the chat is told.
func TestGTKLinkIntoAChannelWithPassword(t *testing.T) {
	needGTK(t)
	for _, answers := range [][]string{{"geheim"}, {"falsch", "geheim"}, {"falsch", "auch falsch"}} {
		s, m, _, _ := lockedServer(t)
		s.save(m)
		wrong := wrongPasswords(t, s)
		followLink(t, s, m)
		field := "Password"
		for _, pw := range answers {
			waitPrompt(t, s, promptShown{askLocked, field, inKeyring, true, true})
			answerPrompt(t, s, pw)
			field = "Not accepted"
		}
		in := answers[len(answers)-1] == "geheim"
		waitUntil(t, "the end", func() bool { return s.inChannel(7) || len(wrong()) > 0 })
		if got := wrong(); s.inChannel(7) != in || in && len(got) != 0 || !in && (len(got) != 1 || got[0].ChannelID != 7) {
			t.Errorf("%q: in the channel %v, told of wrong passwords %+v", answers, s.inChannel(7), got)
		}
	}
}

// With the channel's password kept, a link leads into the channel without a
// question.
func TestGTKLinkIntoAChannelWithKeptPassword(t *testing.T) {
	needGTK(t)
	s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
	followLink(t, s, m)
	waitUntil(t, "the user to be in the channel", func() bool { return s.inChannel(7) })
	if shownAlert(s) != nil {
		t.Error("asked for the password")
	}
}

// Who closed the question is not asked again when the connection drops and
// comes back by itself.
func TestGTKReconnectAfterALinkAsksNothing(t *testing.T) {
	needGTK(t)
	s, m, _, _ := lockedServer(t)
	s.fast()
	s.save(m)
	c := followLink(t, s, m)
	waitPrompt(t, s, promptShown{askLocked, "Password", inKeyring, true, true})
	onMain(func() { shownAlertNow(s).ForceClose() })
	waitUntil(t, "the question to close", func() bool { return shownAlert(s) == nil })
	c.drop()
	again := m.next(t)
	again.waitSynced(t)
	s.waitConnected(t)
	time.Sleep(200 * time.Millisecond) // the question would be there
	if shownAlert(s) != nil || again.refusedJoins() > 0 {
		t.Error("tried to enter the link's channel again after a reconnect")
	}
}

// After a link an automatic reconnect leads to the channel the user was in
// last, not back to the link's.
func TestGTKReconnectAfterALinkGoesWhereTheUserWas(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name  string
		moves []uint32 // each before the connection drops once
	}{
		{"another channel", []uint32{8}},
		{"still the link's", []uint32{7}},
		{"the root channel", []uint32{0}},
		{"moving on between two drops", []uint32{0, 8, 7}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
			mode := connMode{locked: 7, lockToken: "geheim", below: 8}
			m.then(mode, mode)
			s.fast()
			c := followLink(t, s, m)
			waitUntil(t, "the user to be in the link's channel", func() bool { return s.inChannel(7) })
			for _, to := range tt.moves {
				s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(to)})
				waitUntil(t, "the move", func() bool { return s.inChannel(to) })
				c.drop()
				c = m.next(t)
				c.waitSynced(t)
				s.waitConnected(t)
				waitUntil(t, "the user to be back", func() bool { return s.inChannel(to) })
				time.Sleep(50 * time.Millisecond) // a move elsewhere would come
				if !s.inChannel(to) {
					t.Errorf("not in channel %d any more", to)
				}
			}
		})
	}
}

// Without a link a reconnect moves the user nowhere: the server decides.
func TestGTKReconnectWithoutALinkMovesNowhere(t *testing.T) {
	needGTK(t)
	s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
	s.fast()
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(8)})
	waitUntil(t, "the move", func() bool { return s.inChannel(8) })
	c.drop()
	c = m.next(t)
	c.waitSynced(t)
	s.waitConnected(t)
	time.Sleep(100 * time.Millisecond)
	if !s.inChannel(0) {
		t.Error("moved after a reconnect")
	}
}

// A link into a channel the server does not have is told once, after the
// server's welcome; the user stays where the server put them.
func TestGTKLinkIntoAMissingChannel(t *testing.T) {
	needGTK(t)
	for _, path := range [][]string{{"Lounge"}, {"Locked", "Lounge"}, {"Locked"}} {
		s, m, _, _ := lockedServer(t, chpw("geheim", "Locked"))
		s.fast()
		s.trust(t, m)
		var mu sync.Mutex
		var got []string
		for _, stop := range []func(){
			bus.Subscribe(s.b, func(bus.Connected) { mu.Lock(); got = append(got, "connected"); mu.Unlock() }),
			bus.Subscribe(s.b, func(ev bus.LinkChannelMissing) {
				mu.Lock()
				got = append(got, strings.Join(ev.Path, "/"))
				mu.Unlock()
			}),
		} {
			t.Cleanup(stop)
		}
		told := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(got, " ") }
		onMain(func() { s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Tester", channelPath: path}) })
		c := m.next(t)
		c.waitSynced(t)
		s.waitConnected(t)
		want := "connected " + strings.Join(path, "/")
		if len(path) == 1 && path[0] == "Locked" {
			want = "connected"
			waitUntil(t, "the user to be in the channel", func() bool { return s.inChannel(7) })
		}
		waitUntil(t, "the end", func() bool { return told() == want })
		// The channel the user was in can be gone after a reconnect: no
		// link led there.
		m.mu.Lock()
		m.script = nil
		m.mu.Unlock()
		c.drop()
		m.next(t).waitSynced(t)
		s.waitConnected(t)
		time.Sleep(50 * time.Millisecond) // a second message would come
		if got := told(); got != want+" connected" {
			t.Errorf("%q: told %q, want %q", path, got, want+" connected")
		}
	}
}
