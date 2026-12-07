package connection

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/ui"
)

// shownAlert is the alert dialog the window shows (nil: none).
func shownAlert(s *session) *adw.AlertDialog {
	var a *adw.AlertDialog
	onMain(func() {
		if d := s.ctrl.win.(*ui.Window).VisibleDialog(); d != nil {
			a, _ = coreglib.BaseObject(d).Cast().(*adw.AlertDialog)
		}
	})
	return a
}

// findPasswordEntry is the password field of the alert's extra child.
func findPasswordEntry(alert *adw.AlertDialog) *adw.PasswordEntryRow {
	var entry *adw.PasswordEntryRow
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if e, ok := coreglib.BaseObject(w).Cast().(*adw.PasswordEntryRow); ok {
			entry = e
			return
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil && entry == nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	if extra := alert.ExtraChild(); extra != nil {
		walk(extra)
	}
	return entry
}

// Listening in on a channel that needs a password the user has not given:
// the server refuses, the window asks for the password with a "Listen"
// button, and the client gives the server the password as an access
// token and listens in.
func TestGTKListeningAsksForTheChannelPassword(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	c := s.connect(t, m)
	waitUntil(t, "the window to learn that the channel needs a password", func() bool {
		ch, ok := s.b.State().Channels[7]
		return ok && ch.PasswordNeeded
	})

	s.b.Emit(bus.ListeningStartRequested{ChannelID: 7})
	var alert *adw.AlertDialog
	waitUntil(t, "the password prompt", func() bool { alert = shownAlert(s); return alert != nil })
	onMain(func() {
		if body := alert.Body(); body != "Listening in on the channel Locked needs its password." {
			t.Errorf("body %q", body)
		}
		if label := alert.ResponseLabel("ok"); label != "Listen" {
			t.Errorf("button %q", label)
		}
		entry := findPasswordEntry(alert)
		if entry == nil {
			t.Fatal("no password field")
		}
		entry.SetText("geheim")
		if !alert.ResponseEnabled("ok") {
			t.Error("the button stays greyed with a password typed")
		}
		alert.Emit("response", "ok")
	})
	waitUntil(t, "the password to reach the server", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return slices.Contains(c.tokens, "geheim")
	})
	waitUntil(t, "the client to listen in", func() bool {
		u, ok := s.b.State().Users[murmurSession]
		return ok && slices.Contains(u.Listening, 7)
	})
	if ch := s.b.State().Channels[7]; ch.PasswordNeeded {
		t.Error("the channel still needs the password")
	}
}

// A refusal to listen in where no password is missing (the password was
// given, so the server lets the user in) only shows in the chat: no
// password prompt.
func TestGTKListeningRefusedWithoutPasswordAsksNothing(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	c := s.connect(t, m)
	waitUntil(t, "the locked channel", func() bool { ch, ok := s.b.State().Channels[7]; return ok && ch.PasswordNeeded })
	s.b.Emit(bus.AccessTokenAdded{Token: "geheim"})
	waitUntil(t, "the server to let the user in", func() bool { return !s.b.State().Channels[7].PasswordNeeded })
	refused := make(chan struct{}, 1)
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.PermissionDenied) {
		select {
		case refused <- struct{}{}:
		default:
		}
	}))
	s.b.Emit(bus.ListeningStartRequested{ChannelID: 7})
	waitUntil(t, "the request", func() bool { return slices.Contains(c.startedListening(), 7) })
	c.send(t, &MumbleProto.PermissionDenied{
		Type: MumbleProto.PermissionDenied_Permission.Enum(), Permission: proto.Uint32(uint32(gumble.PermissionListen)),
		ChannelId: proto.Uint32(7), Session: proto.Uint32(murmurSession),
	})
	<-refused
	onMain(func() {})
	onMain(func() {})
	if a := shownAlert(s); a != nil {
		t.Errorf("a prompt opened: %q", a.Body())
	}
}

// answerPrompt types pw into the shown password prompt and confirms it.
func answerPrompt(t *testing.T, s *session, pw string) {
	t.Helper()
	a := shownAlert(s)
	if a == nil {
		t.Fatal("no prompt")
	}
	onMain(func() {
		entry := findPasswordEntry(a)
		if entry == nil {
			t.Fatal("no password field")
		}
		entry.SetText(pw)
		// As the button does: the response, then the dialog closes (an
		// emitted response alone leaves it open).
		a.Emit("response", "ok")
		a.ForceClose()
	})
}

// tokenLists is every list of access tokens the client gave the server.
func (c *murmurConn) tokenLists() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.tokenLog)
}

// A wrong password at the listen prompt leaves the connection's tokens and
// the prompt asks once more, saying the password was wrong; a second wrong
// one leaves too, and nothing asks again.
func TestGTKListeningWrongPasswordAsksOnceMore(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	c := s.connect(t, m)
	waitUntil(t, "the locked channel", func() bool { ch, ok := s.b.State().Channels[7]; return ok && ch.PasswordNeeded })
	s.b.Emit(bus.ListeningStartRequested{ChannelID: 7})
	waitUntil(t, "the password prompt", func() bool { return shownAlert(s) != nil })
	answerPrompt(t, s, "falsch")

	// The prompt once more: its password field says the password was wrong.
	waitUntil(t, "the prompt saying the password was wrong", func() bool {
		a := shownAlert(s)
		title := ""
		if a != nil {
			onMain(func() {
				if e := findPasswordEntry(a); e != nil {
					title = e.Title()
				}
			})
		}
		return title == "Wrong password"
	})
	answerPrompt(t, s, "auch falsch")
	want := [][]string{{"falsch"}, nil, {"auch falsch"}, nil}
	waitUntil(t, "both wrong passwords to leave the tokens", func() bool {
		got := c.tokenLists()
		return len(got) == len(want) && slices.EqualFunc(got, want, slices.Equal)
	})
	// The second prompt closes and no third one follows (it would stay open).
	waitUntil(t, "no prompt to be shown", func() bool { return shownAlert(s) == nil })
	if u := s.b.State().Users[murmurSession]; slices.Contains(u.Listening, 7) {
		t.Error("listening in without the password")
	}
}
