package connection

import (
	"slices"
	"sync"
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

// shownAlertNow is shownAlert on the main loop already.
func shownAlertNow(s *session) *adw.AlertDialog {
	d := s.ctrl.win.(*ui.Window).VisibleDialog()
	if d == nil {
		return nil
	}
	a, _ := coreglib.BaseObject(d).Cast().(*adw.AlertDialog)
	return a
}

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
	s.waitConnected(t)
	waitUntil(t, "the window to learn that the channel needs a password", func() bool {
		ch, ok := s.b.State().Channels[7]
		return ok && ch.PasswordNeeded
	})

	s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(7)})
	var alert *adw.AlertDialog
	waitUntil(t, "the password prompt", func() bool { alert = shownAlert(s); return alert != nil })
	onMain(func() {
		if body := alert.Body(); body != "You may not listen in on the channel Locked. If it has a password, enter it here." {
			t.Errorf("body %q", body)
		}
		if label := alert.ResponseLabel("ok"); label != "_Listen" {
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
	s.waitConnected(t)
	waitUntil(t, "the locked channel", func() bool { ch, ok := s.b.State().Channels[7]; return ok && ch.PasswordNeeded })
	onMain(func() {
		s.ctrl.request(s.channel(7), func(client *gumble.Client) { client.Send(gumble.AccessTokens{"geheim"}) })
	})
	waitUntil(t, "the server to let the user in", func() bool { return !s.b.State().Channels[7].PasswordNeeded })
	refused := make(chan struct{}, 1)
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.PermissionDenied) {
		select {
		case refused <- struct{}{}:
		default:
		}
	}))
	s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(7)})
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

// wrongPasswords records the ChannelPasswordWrong events of s.
func wrongPasswords(t *testing.T, s *session) func() []bus.ChannelPasswordWrong {
	var mu sync.Mutex
	var got []bus.ChannelPasswordWrong
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.ChannelPasswordWrong) { mu.Lock(); got = append(got, ev); mu.Unlock() }))
	return func() []bus.ChannelPasswordWrong { mu.Lock(); defer mu.Unlock(); return slices.Clone(got) }
}

// A wrong password at the listen prompt leaves the connection's tokens and
// the prompt asks once more, saying the password was wrong; a second wrong
// one leaves too, nothing asks again, and the chat is told.
func TestGTKListeningWrongPasswordAsksOnceMore(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	c := s.connect(t, m)
	s.waitConnected(t)
	wrong := wrongPasswords(t, s)
	waitUntil(t, "the locked channel", func() bool { ch, ok := s.b.State().Channels[7]; return ok && ch.PasswordNeeded })
	s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(7)})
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
		return title == "Not accepted"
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
	waitUntil(t, "the chat to be told", func() bool {
		return slices.Equal(wrong(), []bus.ChannelPasswordWrong{{ChannelID: 7, Listen: true}})
	})
}

// promptTitled waits for a password prompt whose field has this title.
func promptTitled(t *testing.T, s *session, title string) {
	t.Helper()
	waitUntil(t, "a prompt titled "+title, func() bool {
		a := shownAlert(s)
		got := ""
		if a != nil {
			onMain(func() {
				if e := findPasswordEntry(a); e != nil {
					got = e.Title()
				}
			})
		}
		return got == title
	})
}

// Listening in on a channel below one whose password is missing asks for
// the password too, and the right one lets the user listen in there.
func TestGTKListeningBelowAsksForTheChannelPassword(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim", below: 8})
	s.connect(t, m)
	s.waitConnected(t)
	waitUntil(t, "the channel below", func() bool { return s.b.State().PasswordMissing(8) })
	s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(8)})
	promptTitled(t, s, "Password")
	onMain(func() {
		if got, want := shownAlertNow(s).Body(), "You may not listen in on the channel Below. If it has a password, enter it here."; got != want {
			t.Errorf("body %q, want %q", got, want)
		}
	})
	answerPrompt(t, s, "falsch")
	promptTitled(t, s, "Not accepted")
	answerPrompt(t, s, "geheim")
	waitUntil(t, "the client to listen in", func() bool {
		u, ok := s.b.State().Users[murmurSession]
		return ok && slices.Contains(u.Listening, 8)
	})
}

// Joining a channel with a wrong password goes as listening in does: the
// prompt asks once more, saying so, both wrong passwords leave the tokens,
// and after the second the chat is told instead of asking again.
func TestGTKJoiningWrongPasswordAsksOnceMore(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	c := s.connect(t, m)
	s.waitConnected(t)
	wrong := wrongPasswords(t, s)
	waitUntil(t, "the locked channel", func() bool { _, ok := s.b.State().Channels[7]; return ok })
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	const body = "You may not enter the channel Locked. If it has a password, enter it here."
	promptTitled(t, s, "Password")
	onMain(func() {
		if label := shownAlertNow(s).ResponseLabel("ok"); label != "_Join" {
			t.Errorf("button %q", label)
		}
		if got := shownAlertNow(s).Body(); got != body {
			t.Errorf("body %q, want %q", got, body)
		}
	})
	answerPrompt(t, s, "falsch")
	promptTitled(t, s, "Not accepted")
	onMain(func() {
		if got := shownAlertNow(s).Body(); got != body {
			t.Errorf("body after a wrong password %q, want %q", got, body)
		}
	})
	answerPrompt(t, s, "auch falsch")
	want := [][]string{{"falsch"}, nil, {"auch falsch"}, nil}
	waitUntil(t, "both wrong passwords to leave the tokens", func() bool {
		got := c.tokenLists()
		return len(got) == len(want) && slices.EqualFunc(got, want, slices.Equal)
	})
	waitUntil(t, "no prompt to be shown", func() bool { return shownAlert(s) == nil })
	waitUntil(t, "the chat to be told", func() bool {
		return slices.Equal(wrong(), []bus.ChannelPasswordWrong{{ChannelID: 7}})
	})
}

// The right password at the second prompt lets the user in, and the chat
// is told nothing.
func TestGTKJoiningRightPasswordAfterAWrongOne(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	c := s.connect(t, m)
	s.waitConnected(t)
	wrong := wrongPasswords(t, s)
	waitUntil(t, "the locked channel", func() bool { _, ok := s.b.State().Channels[7]; return ok })
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	promptTitled(t, s, "Password")
	answerPrompt(t, s, "falsch")
	promptTitled(t, s, "Not accepted")
	answerPrompt(t, s, "geheim")
	waitUntil(t, "the user to be in the channel", func() bool {
		u, ok := s.b.State().Users[murmurSession]
		return ok && u.Channel == 7
	})
	if got := c.tokenLists(); !slices.EqualFunc(got, [][]string{{"falsch"}, nil, {"geheim"}}, slices.Equal) {
		t.Errorf("tokens %q", got)
	}
	if got := wrong(); len(got) != 0 {
		t.Errorf("the chat was told %+v", got)
	}
}
