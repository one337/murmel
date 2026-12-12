package connection

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
)

// askedDevices is the synthetic sound system that records what was asked
// to open.
type askedDevices struct {
	audiotest.Opener
	mu    sync.Mutex
	asked []device.Request
}

func (d *askedDevices) Open(r device.Request) (device.Stream, error) {
	d.mu.Lock()
	d.asked = append(d.asked, r)
	d.mu.Unlock()
	return d.Opener.Open(r)
}

// captured reports whether the microphone was asked for.
func (d *askedDevices) captured() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range d.asked {
		if !r.PlaybackOnly {
			return true
		}
	}
	return false
}

// micSession is a session whose microphone access is allowed when allowed
// says so (as snapctl would).
func micSession(t *testing.T, allowed *atomic.Bool) (*session, *askedDevices, <-chan bus.AudioDevices) {
	t.Helper()
	devs := &askedDevices{}
	s := newSessionWith(t, "", devs)
	onMain(func() { s.ctrl.recordAllowed = allowed.Load })
	reports := make(chan bus.AudioDevices, 16)
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.AudioDevices) { reports <- ev }))
	return s, devs, reports
}

// nextReport waits for an AudioDevices report with input in.
func nextReport(t *testing.T, reports <-chan bus.AudioDevices, what string, in bus.AudioDeviceState) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev := <-reports:
			if ev.Input == in {
				return
			}
		case <-deadline:
			t.Fatalf("%s: no report with input %v", what, in)
		}
	}
}

// micAlert is the instructions dialog if the window shows it (a closing
// one, no longer mapped, does not count).
func micAlert(s *session) *adw.AlertDialog {
	a := shownAlert(s)
	if a == nil {
		return nil
	}
	var shown bool
	onMain(func() { shown = a.Heading() == "Microphone Not Allowed" && a.Mapped() })
	if !shown {
		return nil
	}
	return a
}

// pressResponse clicks the alert's button labelled label, as the user
// does, once the alert has taken the focus (it takes no response while it
// is still coming in).
func pressResponse(t *testing.T, a *adw.AlertDialog, label string) {
	t.Helper()
	waitUntil(t, "the alert ready", func() bool {
		var ok bool
		onMain(func() {
			f := gtk.BaseWidget(a).Root().Focus()
			ok = f != nil && gtk.BaseWidget(f).IsAncestor(a)
		})
		return ok
	})
	onMain(func() {
		b := buttonLabelled(a, label)
		if b == nil {
			t.Fatalf("no %q button", label)
		}
		b.Activate()
	})
}

func buttonLabelled(w gtk.Widgetter, label string) *gtk.Button {
	if b, ok := w.(*gtk.Button); ok && b.Label() == label {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := buttonLabelled(c, label); b != nil {
			return b
		}
	}
	return nil
}

// A Snap without microphone access does not even try the microphone: the
// connection opens the output only and shows the instructions, once.
// Check Again, still not allowed, shows them again; allowed, it opens the
// microphone in the running connection.
func TestGTKMicNotAllowedShowsTheInstructions(t *testing.T) {
	needGTK(t)
	var allowed atomic.Bool
	s, devs, reports := micSession(t, &allowed)
	m := startMurmur(t)
	s.connect(t, m)
	nextReport(t, reports, "connected", bus.AudioDeviceNotAllowed)
	var a *adw.AlertDialog
	waitUntil(t, "the instructions", func() bool { a = micAlert(s); return a != nil })
	if devs.captured() {
		t.Fatal("the microphone was tried")
	}
	// Focus on Check Again, the command not selected, the copy button
	// named.
	waitUntil(t, "the focus on Check Again", func() bool {
		var ok bool
		onMain(func() {
			f := gtk.BaseWidget(a).Root().Focus()
			fb, isButton := coreglib.BaseObject(f).Cast().(*gtk.Button)
			ok = f != nil && isButton && fb.Label() == "Check _Again"
		})
		return ok
	})
	onMain(func() {
		var cmd *gtk.Label
		var walk func(w gtk.Widgetter)
		walk = func(w gtk.Widgetter) {
			if l, ok := w.(*gtk.Label); ok && l.Label() == snapConnectCommand {
				cmd = l
			}
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				walk(c)
			}
		}
		walk(a)
		if cmd == nil {
			t.Fatal("no command")
		}
		if start, end, sel := cmd.SelectionBounds(); sel && start != end {
			t.Errorf("the command is selected (%d–%d)", start, end)
		}
		if !cmd.Selectable() {
			t.Error("the command cannot be selected with the mouse")
		}
		var copyBtn *gtk.Button
		walk = func(w gtk.Widgetter) {
			if b, ok := w.(*gtk.Button); ok && b.TooltipText() == "Copy Command" {
				copyBtn = b
			}
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				walk(c)
			}
		}
		walk(a)
		if copyBtn == nil {
			t.Error("no copy button with a tooltip")
		}
	})

	// Still not allowed: shown again.
	old := a
	pressResponse(t, a, "Check _Again")
	waitUntil(t, "the instructions again", func() bool {
		a = micAlert(s)
		return a != nil && coreglib.BaseObject(a).Native() != coreglib.BaseObject(old).Native()
	})
	if devs.captured() {
		t.Fatal("the microphone was tried while not allowed")
	}
	// Allowed now: the microphone opens in this connection.
	allowed.Store(true)
	pressResponse(t, a, "Check _Again")
	nextReport(t, reports, "allowed", bus.AudioDeviceOK)
	if !devs.captured() {
		t.Error("the microphone was not opened")
	}
	time.Sleep(300 * time.Millisecond)
	if micAlert(s) != nil {
		t.Error("the instructions show although the microphone is allowed")
	}
}

// The instructions show once per connection; the hint's button asks for
// them again.
func TestGTKMicInstructionsOnceAndOnRequest(t *testing.T) {
	needGTK(t)
	var allowed atomic.Bool
	s, _, reports := micSession(t, &allowed)
	m := startMurmur(t)
	s.connect(t, m)
	nextReport(t, reports, "connected", bus.AudioDeviceNotAllowed)
	var a *adw.AlertDialog
	waitUntil(t, "the instructions", func() bool { a = micAlert(s); return a != nil })
	pressResponse(t, a, "_Close")
	waitUntil(t, "the dialog closed", func() bool { return micAlert(s) == nil })
	s.b.Emit(bus.AudioDevices{Input: bus.AudioDeviceNotAllowed, Output: bus.AudioDeviceOK})
	time.Sleep(300 * time.Millisecond)
	if micAlert(s) != nil {
		t.Fatal("the instructions showed twice in one connection")
	}
	s.b.Emit(bus.AudioPermissionHelpRequested{})
	waitUntil(t, "the instructions on request", func() bool { return micAlert(s) != nil })
}

// In a Snap, snapctl decides: 0 allowed, 1 not; no answer tries the
// microphone. Outside a Snap it is allowed whatever snapctl would say.
// snapctl is a stand-in script on PATH.
func TestRecordAllowedAsSnapctlSays(t *testing.T) {
	dir := t.TempDir()
	stub := func(code int) {
		t.Helper()
		script := fmt.Sprintf("#!/bin/sh\n[ \"$1 $2\" = \"is-connected audio-record\" ] || exit 9\nexit %d\n", code)
		if err := os.WriteFile(filepath.Join(dir, "snapctl"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("SNAP_NAME", "murmel")
	for _, tt := range []struct {
		code int
		want bool
	}{{0, true}, {1, false}, {2, true}} {
		stub(tt.code)
		if got := snapRecordAllowed(); got != tt.want {
			t.Errorf("snapctl exit %d: allowed %v, want %v", tt.code, got, tt.want)
		}
	}
	stub(1)
	if err := os.Unsetenv("SNAP_NAME"); err != nil {
		t.Fatal(err)
	}
	if !snapRecordAllowed() {
		t.Error("outside a Snap: not allowed")
	}
}
