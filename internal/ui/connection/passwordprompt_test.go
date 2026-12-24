package connection

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// buttonLabels lists the labelled buttons below w, in the order they stand.
func buttonLabels(w gtk.Widgetter) []string {
	var out []string
	if b, ok := w.(*gtk.Button); ok && b.Label() != "" {
		out = append(out, b.Label())
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, buttonLabels(c)...)
	}
	return out
}

// shownPrompt waits for the alert with this heading.
func shownPrompt(t *testing.T, s *session, heading string) *adw.AlertDialog {
	t.Helper()
	var alert *adw.AlertDialog
	waitUntil(t, "the prompt "+heading, func() (ok bool) {
		alert = shownAlert(s)
		onMain(func() { ok = alert != nil && alert.Heading() == heading && alert.Mapped() })
		return ok
	})
	return alert
}

// checkPrompt types into the alert's password field and empties it: the
// button accept can be pressed, and is what Enter presses, only with a
// password; without one Enter presses empty.
func checkPrompt(t *testing.T, alert *adw.AlertDialog, title string, buttons []string, accept, empty string) {
	t.Helper()
	onMain(func() {
		entry := findPasswordEntry(alert)
		if entry == nil {
			t.Error("no password field")
			return
		}
		if got := entry.Title(); got != title {
			t.Errorf("the field is called %q, want %q", got, title)
		}
		if !entry.ActivatesDefault() {
			t.Error("Enter in the field presses no button")
		}
		if got := buttonLabels(alert); !slices.Equal(got, buttons) {
			t.Errorf("buttons %q, want %q", got, buttons)
		}
		if got := alert.CloseResponse(); got != "cancel" {
			t.Errorf("Escape answers %q", got)
		}
		if got := alert.ResponseAppearance(accept); got != adw.ResponseSuggested {
			t.Errorf("%s looks like %v", accept, got)
		}
		for _, step := range []struct {
			text, enter string
			enabled     bool
		}{{"", empty, false}, {"x", accept, true}, {"", empty, false}} {
			entry.SetText(step.text)
			if got := alert.DefaultResponse(); got != step.enter {
				t.Errorf("with %q Enter answers %q, want %q", step.text, got, step.enter)
			}
			if got := alert.ResponseEnabled(accept); got != step.enabled {
				t.Errorf("with %q the button can be pressed: %v", step.text, got)
			}
		}
	})
}

func typePassword(alert *adw.AlertDialog, text string) {
	onMain(func() { findPasswordEntry(alert).SetText(text) })
}

// pressPrompt clicks the alert's button labelled label until the alert
// goes: it takes no response while it is still coming in, and a prompt has
// the focus in its field from the start, so that does not tell.
func pressPrompt(t *testing.T, s *session, alert *adw.AlertDialog, label string) {
	t.Helper()
	waitUntil(t, "the alert to answer to "+label, func() (gone bool) {
		onMain(func() {
			now := shownAlertNow(s)
			if gone = now == nil || !sameWidget(now, alert); gone {
				return
			}
			if b := buttonLabelled(alert, label); b != nil {
				b.Activate()
			}
		})
		return gone
	})
}

func (c *murmurConn) sentPassword() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.password
}

// The prompt for the password of the server connects again with what was
// typed; a refused one is asked for once more, saying so. The accepted one is
// kept if the user wants that: from the start for a saved connection; another
// one is saved with it, so there they have to choose it, once for both
// prompts.
func TestGTKServerPasswordPrompt(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct{ saved, switched bool }{{true, false}, {false, false}, {false, true}} {
		s := newSession(t)
		m := startMurmur(t)
		s.trust(t, m)
		sub, before := alsoInKeyring, 0
		if tt.saved {
			s.save(m)
			sub, before = inKeyring, 1
		}
		m.then(modeReject(MumbleProto.Reject_WrongServerPW), modeReject(MumbleProto.Reject_WrongServerPW))
		onMain(func() { s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Tester"}) })
		m.next(t)
		alert := shownPrompt(t, s, "Password Required")
		checkPrompt(t, alert, "Password", []string{"_Cancel", "C_onnect"}, "connect", "connect")
		waitPrompt(t, s, promptShown{"This server is protected by a password.", "Password", sub, true, tt.saved})
		if tt.switched {
			switchRemember(t, s)
		}
		typePassword(alert, "falsch")
		pressPrompt(t, s, alert, "C_onnect")
		refused := m.next(t)
		alert = shownPrompt(t, s, "Wrong Password")
		if got := refused.sentPassword(); got != "falsch" {
			t.Errorf("the server got %q first", got)
		}
		checkPrompt(t, alert, "Password", []string{"_Cancel", "C_onnect"}, "connect", "connect")
		waitPrompt(t, s, promptShown{"The server did not accept the password. Please try again.", "Password", sub, true, tt.saved || tt.switched})
		typePassword(alert, "geheim")
		pressPrompt(t, s, alert, "C_onnect")
		c := m.next(t)
		c.waitSynced(t)
		if got := c.sentPassword(); got != "geheim" {
			t.Errorf("the server got %q", got)
		}
		store := s.ctrl.passwords.(connPasswords).Passwords.(*memStore)
		key := accountOf(testerAt(m, ""))
		if tt.saved || tt.switched {
			waitUntil(t, "the password to be remembered", func() bool {
				pw, _ := store.stored(key)
				return pw == "geheim" && len(s.st.Servers()) == 1
			})
			continue
		}
		s.waitConnected(t)
		time.Sleep(100 * time.Millisecond) // a wrong save would be there
		if _, there := store.stored(key); there || len(s.st.Servers()) != before {
			t.Errorf("%+v: password stored %v, saved %+v", tt, there, s.st.Servers())
		}
	}
}

// The prompt for a name registered with another certificate offers to
// change the name first, and to log in once a password is typed.
func TestGTKRegisteredNamePrompt(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	s.trust(t, m)
	m.then(modeReject(MumbleProto.Reject_WrongUserPW))
	onMain(func() { s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Tester"}) })
	m.next(t)
	alert := shownPrompt(t, s, "Name Already Registered")
	buttons := []string{"_Cancel", "Change _Name or Certificate…", "_Log In with Password"}
	checkPrompt(t, alert, "Account password", buttons, "password", "change")
	typePassword(alert, "geheim")
	pressPrompt(t, s, alert, "_Log In with Password")
	c := m.next(t)
	c.waitSynced(t)
	if got := c.sentPassword(); got != "geheim" {
		t.Errorf("the server got %q", got)
	}
}

// The prompt for a channel's password, for joining and for listening in.
func TestGTKChannelPasswordPrompt(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	s.connect(t, m)
	s.waitConnected(t)
	waitUntil(t, "the locked channel", func() bool { return s.b.State().Channels[7].PasswordNeeded })
	for _, tt := range []struct {
		ask    func()
		button string
	}{
		{func() { s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)}) }, "_Join"},
		{func() { s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(7)}) }, "_Listen"},
	} {
		tt.ask()
		alert := shownPrompt(t, s, "Channel Password")
		checkPrompt(t, alert, "Password", []string{"_Cancel", tt.button}, "ok", "ok")
		pressPrompt(t, s, alert, "_Cancel")
	}
}
