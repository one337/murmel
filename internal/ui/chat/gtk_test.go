package chat

import (
	"context"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/testguard"
)

// The GTK tests need GTK and a display. tools/verify.sh runs them under
// xvfb-run with MURMEL_GTK_TESTS=1 in a throwaway HOME; without it they
// are skipped, so a plain `go test` never opens a display.

var gtkReady bool

// GTK must run on the main thread: TestMain keeps it there and runs the
// GLib main loop while the tests run on other goroutines.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	testguard.Check()
	if os.Getenv("MURMEL_GTK_TESTS") == "" || !gtk.InitCheck() {
		os.Exit(m.Run())
	}
	adw.Init()
	gtkReady = true
	bus.SetMainLoop(func(f func() bool) { glib.IdleAdd(f) })
	loop := glib.NewMainLoop(nil, false)
	code := 0
	go func() {
		code = m.Run()
		glib.IdleAdd(func() bool { loop.Quit(); return false })
	}()
	loop.Run()
	os.Exit(code)
}

// needGTK skips a test without GTK and a display, except in CI, where a
// GTK test that cannot run is a failure.
func needGTK(t *testing.T) {
	t.Helper()
	if gtkReady {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatal("GTK test cannot run in CI: GTK did not start (tools/verify.sh runs it under xvfb-run with MURMEL_GTK_TESTS=1)")
	}
	t.Skip("needs GTK and a display: run with MURMEL_GTK_TESTS=1 under xvfb-run (tools/verify.sh)")
}

// onMain runs f on the GTK main loop and waits for it.
func onMain(f func()) {
	done := make(chan struct{})
	glib.IdleAdd(func() bool { f(); close(done); return false })
	<-done
}

// chatWindow shows a chat view connected to a server with a channel
// "Quiet" and a user "anna" besides oneself.
func chatWindow(t *testing.T) (*View, *bus.Bus) {
	v, b, _ := chatWindowWith(t)
	return v, b
}

// chatWindowIn is chatWindow with the messages in look l (the classic
// look's rows have their own tests).
func chatWindowIn(t *testing.T, l look) (*View, *bus.Bus) {
	v, b := chatWindow(t)
	onMain(func() { v.setLook(l) })
	return v, b
}

// chatWindowWith is chatWindow that also returns the window.
func chatWindowWith(t *testing.T) (*View, *bus.Bus, *gtk.Window) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var v *View
	var win *gtk.Window
	onMain(func() {
		v = NewView(ctx, b, nil)
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 500)
		win.SetChild(v.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(bus.Connected{SelfSession: 1,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 4, Name: "Quiet"}},
		Users:    []bus.UserInfo{{Session: 1, Name: "me"}, {Session: 7, Name: "anna", Channel: 4}},
	})
	waitUntil(t, "the connection", func() bool { return v.bus.State().SelfSession == 1 })
	return v, b, win
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	ok := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		onMain(func() { ok = cond() })
		if ok {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// errorRows lists the texts of the error rows in the conversation shown.
func errorRows(v *View) []string {
	var out []string
	var texts func(w gtk.Widgetter) []string
	texts = func(w gtk.Widgetter) []string {
		var l []string
		if label, ok := coreglib.BaseObject(w).Cast().(*gtk.Label); ok && label.Text() != "" {
			l = append(l, label.Text())
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			l = append(l, texts(c)...)
		}
		return l
	}
	for c := v.visible().list.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		row, ok := coreglib.BaseObject(c).Cast().(*gtk.ListBoxRow)
		if !ok || row.Child() == nil || !gtk.BaseWidget(row.Child()).HasCSSClass("error") {
			continue
		}
		if l := texts(row.Child()); len(l) > 0 {
			out = append(out, l[len(l)-1]) // the time stamp comes first
		}
	}
	return out
}

// Refusals from the server show as error rows in the conversation shown,
// one each; one's own Enter (the password prompt answers it) shows none.
func TestGTKRefusalsShowInTheChat(t *testing.T) {
	needGTK(t)
	v, b := chatWindowIn(t, lookClassic)
	b.Emit(bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 4,
		Permission: int(gumble.PermissionMuteDeafen)})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 4,
		Permission: int(gumble.PermissionEnter)})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyText, Text: "Not now"})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyChannelFull})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 4,
		Permission: int(gumble.PermissionListen)})
	want := []string{
		"You do not have the “Mute/Deafen” permission in Quiet.",
		"Refused by the server: Not now",
		"The channel is full.",
		"You do not have the “Listen” permission in Quiet.",
	}
	var got []string
	waitUntil(t, "the error rows", func() bool { got = errorRows(v); return len(got) >= len(want) })
	time.Sleep(100 * time.Millisecond)
	onMain(func() { got = errorRows(v) })
	if len(got) != len(want) {
		t.Fatalf("error rows %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("error row %d: %q, want %q", i, got[i], want[i])
		}
	}
}

// A second wrong channel password shows as a quiet log line, not as an
// error.
func TestGTKWrongPasswordIsAQuietLine(t *testing.T) {
	needGTK(t)
	v, b := chatWindowIn(t, lookClassic)
	b.Emit(bus.ChannelPasswordWrong{ChannelID: 4, Listen: true})
	waitUntil(t, "the row", func() bool { return len(v.channel.hist.items) >= 1 })
	onMain(func() {
		items := v.channel.hist.items
		_, classes, labels := rowShape(items[len(items)-1].row)
		if len(labels) == 0 || labels[len(labels)-1] != "Listening in on Quiet was refused: password not accepted." {
			t.Errorf("labels %q", labels)
		}
		if !slices.Contains(classes, "log-line") || slices.Contains(classes, "error") {
			t.Errorf("classes %q, want a log line, no error", classes)
		}
	})
}

// That the server lacks a link's channel shows as a quiet line, too.
func TestGTKNotesAfterConnectingAreQuietLines(t *testing.T) {
	needGTK(t)
	v, b := chatWindowIn(t, lookClassic)
	b.Emit(bus.LinkChannelMissing{Path: []string{"Games", "Chess"}})
	b.Emit(bus.RegisteredNameUsed{Name: "Alex", Username: "Simon"})
	b.Emit(bus.NotReturned{Path: []string{"Games", "Chess"}, Gone: true})
	b.Emit(bus.NotReturned{Path: []string{"Games", "Chess"}})
	waitUntil(t, "the rows", func() bool { return len(v.channel.hist.items) >= 4 })
	onMain(func() {
		items := v.channel.hist.items
		for i, want := range []string{
			"The channel “Games / Chess” from the link does not exist on this server.",
			"This server knows you as Alex: your certificate is registered here under that name. The username Simon of the connection does not apply here.",
			"The channel “Games / Chess” you were in last no longer exists.",
			"You may no longer enter the channel “Games / Chess” you were in last.",
		} {
			_, classes, labels := rowShape(items[len(items)-4+i].row)
			if len(labels) == 0 || labels[len(labels)-1] != want {
				t.Errorf("labels %q, want %q", labels, want)
			}
			if !slices.Contains(classes, "log-line") || slices.Contains(classes, "error") {
				t.Errorf("classes %q, want a log line, no error", classes)
			}
		}
	})
}

// rowShape describes a chat row's top box: its orientation, its style
// classes and the texts of the labels in it, in order.
func rowShape(row *gtk.ListBoxRow) (vertical bool, classes, labels []string) {
	box := gtk.BaseWidget(row.Child())
	if b, ok := coreglib.BaseObject(row.Child()).Cast().(*gtk.Box); ok {
		vertical = b.Orientation() == gtk.OrientationVertical
	}
	classes = box.CSSClasses()
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if label, ok := coreglib.BaseObject(w).Cast().(*gtk.Label); ok {
			labels = append(labels, label.Text())
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(row.Child())
	return vertical, classes, labels
}

// An error row is a log line, time and text side by side, in the error
// color: a refusal, as well as a message that could not be sent.
func TestGTKErrorRowsAreLogLines(t *testing.T) {
	needGTK(t)
	v, b := chatWindowIn(t, lookClassic)
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 7, Name: "anna", Channel: 0},
		Changed: bus.UserChangeChannel})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyChannelFull})
	waitUntil(t, "the rows", func() bool { return len(v.channel.hist.items) >= 2 })
	onMain(func() { v.channel.append(rowStyle{kind: rowError, at: time.Now(), content: errorRowText("")}) })
	type shape struct {
		vertical bool
		log, err bool
		labels   int
		text     string
	}
	var got []shape
	onMain(func() {
		for _, r := range v.channel.hist.items {
			vertical, classes, labels := rowShape(r.row)
			s := shape{vertical: vertical, labels: len(labels)}
			for _, c := range classes {
				s.log = s.log || c == "log-line"
				s.err = s.err || c == "error"
			}
			if len(labels) > 0 {
				s.text = labels[len(labels)-1]
			}
			got = append(got, s)
		}
	})
	want := []shape{
		{log: true, labels: 2, text: "anna joined the channel"},
		{log: true, err: true, labels: 2, text: "The channel is full."},
		{log: true, err: true, labels: 2, text: "Message not delivered."},
	}
	if len(got) != len(want) {
		t.Fatalf("rows %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// When voice moves to TCP because of a faulty UDP packet, the channel chat
// says so in one log line.
func TestGTKVoiceFallbackShowsInTheChat(t *testing.T) {
	needGTK(t)
	v, b := chatWindowIn(t, lookClassic)
	b.Emit(bus.VoiceFallback{})
	waitUntil(t, "the log line", func() bool { return len(v.channel.hist.items) >= 1 })
	time.Sleep(100 * time.Millisecond)
	var n int
	var log bool
	var text string
	onMain(func() {
		n = len(v.channel.hist.items)
		_, classes, labels := rowShape(v.channel.hist.items[0].row)
		for _, c := range classes {
			log = log || c == "log-line"
		}
		if len(labels) > 0 {
			text = labels[len(labels)-1]
		}
	})
	want := "Voice now goes over TCP because a UDP packet from the server was faulty."
	if n != 1 || !log || text != want {
		t.Errorf("%d rows, log line %v, text %q; want 1 log line %q", n, log, text, want)
	}
}
