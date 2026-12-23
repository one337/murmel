package connection

import (
	"testing"
	"time"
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
	waitUntil(t, "the channel to be refused again", func() bool { return again.refusedJoins() > 0 })
	time.Sleep(200 * time.Millisecond) // the question would be there
	if shownAlert(s) != nil {
		t.Error("asked for the password after a reconnect")
	}
}
