package connection

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/ui/secrets"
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

// followed records the LinkFollowed events of s.
func followed(t *testing.T, s *session) func() []uint32 {
	t.Helper()
	var mu sync.Mutex
	var got []uint32
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.LinkFollowed) { mu.Lock(); got = append(got, ev.ChannelID); mu.Unlock() }))
	return func() []uint32 { mu.Lock(); defer mu.Unlock(); return slices.Clone(got) }
}

// Once the user is in the link's channel, with or without a password asked
// for, that is told once. A reconnect tells nothing, nor does being moved
// there after the question was closed.
func TestGTKLinkIsToldOnceEntered(t *testing.T) {
	needGTK(t)
	move := &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ChannelId: proto.Uint32(7)}
	for _, tt := range []struct {
		name    string
		kept    bool
		answer  string
		entered bool
	}{{"kept password", true, "", true}, {"password given", false, "geheim", true}, {"question closed", false, "", false}} {
		t.Run(tt.name, func(t *testing.T) {
			var kept []secrets.ChannelPassword
			if tt.kept {
				kept = append(kept, chpw("geheim", "Locked"))
			}
			s, m, _, _ := lockedServer(t, kept...)
			s.fast()
			s.save(m)
			told := followed(t, s)
			c := followLink(t, s, m)
			if !tt.kept {
				waitPrompt(t, s, promptShown{askLocked, "Password", inKeyring, true, true})
				if got := told(); len(got) != 0 {
					t.Errorf("told %v before the password", got)
				}
			}
			switch {
			case tt.answer != "":
				answerPrompt(t, s, tt.answer)
			case !tt.kept:
				onMain(func() { shownAlertNow(s).ForceClose() })
				waitUntil(t, "the question to close", func() bool { return shownAlert(s) == nil })
				c.send(t, move)
			}
			waitUntil(t, "the user to be in the channel", func() bool { return s.inChannel(7) })
			var want []uint32
			if tt.entered {
				want = []uint32{7}
				waitUntil(t, "the link to be told", func() bool { return len(told()) > 0 })
			}
			c.drop()
			m.next(t).waitSynced(t)
			s.waitConnected(t)
			waitUntil(t, "the user to be back", func() bool { return !tt.entered || s.inChannel(7) })
			settle(t)
			if got := told(); !slices.Equal(got, want) {
				t.Errorf("told %v, want %v", got, want)
			}
		})
	}
}

// While the server has not answered the link, being moved to another channel
// or a reconnect ends it: being moved to the link's channel after that is
// not told as following it.
func TestGTKUnansweredLinkIsNotToldLater(t *testing.T) {
	needGTK(t)
	for _, reconnect := range []bool{false, true} {
		s, m := newSession(t), startMurmur(t)
		s.fast()
		mode := connMode{noAnswer: 7, locked: 7, below: 8}
		m.then(mode, mode)
		told := followed(t, s)
		c := followLink(t, s, m)
		if reconnect {
			c.drop()
			c = m.next(t)
			c.waitSynced(t)
			s.waitConnected(t)
			waitUntil(t, "the new connection", func() bool { return s.inChannel(0) })
		} else {
			c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ChannelId: proto.Uint32(8)})
			waitUntil(t, "the user to be moved", func() bool { return s.inChannel(8) })
		}
		c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ChannelId: proto.Uint32(7)})
		waitUntil(t, "the user to be moved", func() bool { return s.inChannel(7) })
		settle(t)
		if got := told(); len(got) != 0 {
			t.Errorf("reconnect %v: told %v", reconnect, got)
		}
	}
}

// A link to the channel the server puts the user in is told as well: the
// server does not answer a move to where one is.
func TestGTKLinkToTheChannelOneIsIn(t *testing.T) {
	needGTK(t)
	s, m := newSession(t), startMurmur(t)
	m.then(connMode{noAnswer: 7, startIn: 7, locked: 7})
	told := followed(t, s)
	followLink(t, s, m)
	waitUntil(t, "the link to be told", func() bool { return slices.Equal(told(), []uint32{7}) })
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
		waitUntil(t, "the second connection to be told", func() bool { return strings.HasPrefix(told(), want+" connected") })
		time.Sleep(50 * time.Millisecond) // a second message would come
		if got := told(); got != want+" connected" {
			t.Errorf("%q: told %q, want %q", path, got, want+" connected")
		}
	}
}
