package connection

import (
	"fmt"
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

// askedDevices is the synthetic sound system that refuses the microphone
// without trying it while allowed says no (as device.System does) and
// counts the streams opened with it.
type askedDevices struct {
	audiotest.Opener
	allowed  *atomic.Bool
	mu       sync.Mutex
	captures int
}

func (d *askedDevices) Open(r device.Request) (device.Stream, error) {
	if !r.PlaybackOnly && !d.allowed.Load() {
		return nil, fmt.Errorf("%w (%w)", device.ErrCaptureNotAllowed, device.ErrCapture)
	}
	if !r.PlaybackOnly {
		d.mu.Lock()
		d.captures++
		d.mu.Unlock()
	}
	return d.Opener.Open(r)
}

// captured reports whether a stream with the microphone was opened.
func (d *askedDevices) captured() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.captures > 0
}

// micSession is a session whose microphone access is allowed when allowed
// says so (as snapctl would).
func micSession(t *testing.T, allowed *atomic.Bool) (*session, *askedDevices, <-chan bus.AudioDevices) {
	t.Helper()
	devs := &askedDevices{allowed: allowed}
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
	var granted atomic.Int32
	t.Cleanup(bus.Subscribe(s.b, func(bus.AudioPermissionGranted) { granted.Add(1) }))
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
	if granted.Load() != 0 {
		t.Error("announced as allowed while it is not")
	}
	// Allowed now: the microphone opens in this connection.
	allowed.Store(true)
	pressResponse(t, a, "Check _Again")
	nextReport(t, reports, "allowed", bus.AudioDeviceOK)
	if !devs.captured() {
		t.Error("the microphone was not opened")
	}
	waitUntil(t, "the announcement that it is allowed", func() bool { return granted.Load() == 1 })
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

// Asked for without a connection (the preferences), the instructions show
// as well, and Check Again announces that the microphone is allowed.
func TestGTKMicInstructionsWithoutAConnection(t *testing.T) {
	needGTK(t)
	var allowed atomic.Bool
	s, _, _ := micSession(t, &allowed)
	granted := make(chan struct{}, 1)
	t.Cleanup(bus.Subscribe(s.b, func(bus.AudioPermissionGranted) { granted <- struct{}{} }))
	s.b.Emit(bus.AudioPermissionHelpRequested{})
	var a *adw.AlertDialog
	waitUntil(t, "the instructions", func() bool { a = micAlert(s); return a != nil })
	allowed.Store(true)
	pressResponse(t, a, "Check _Again")
	select {
	case <-granted:
	case <-time.After(10 * time.Second):
		t.Fatal("not announced as allowed")
	}
	waitUntil(t, "the instructions closed", func() bool { return micAlert(s) == nil })
}
