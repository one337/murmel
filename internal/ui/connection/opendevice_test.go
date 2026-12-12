package connection

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
)

// stuckDevices is a sound system whose devices open only when released,
// as a sound server may keep a recording waiting (or never answer), or
// refuse them at once.
type stuckDevices struct {
	audiotest.Opener
	refuse  bool
	opening chan struct{}      // closed when the first Open begins
	release chan struct{}      // closing it lets Open return
	opened  chan device.Stream // the stream Open returned
	once    sync.Once
}

// let lets Open return.
func (d *stuckDevices) let() { d.once.Do(func() { close(d.release) }) }

func newStuckDevices(refuse bool) *stuckDevices {
	return &stuckDevices{refuse: refuse, opening: make(chan struct{}), release: make(chan struct{}), opened: make(chan device.Stream, 1)}
}

func (d *stuckDevices) Open(r device.Request) (device.Stream, error) {
	close(d.opening)
	if d.refuse {
		return nil, errors.New("device: open capture stream (48 kHz mono S16): access denied")
	}
	<-d.release
	s, err := d.Opener.Open(r)
	d.opened <- s
	return s, err
}

// mainLoopFree fails if the main loop does not run a call within a
// second.
func mainLoopFree(t *testing.T, what string) {
	t.Helper()
	done := make(chan struct{})
	glib.IdleAdd(func() bool { close(done); return false })
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("%s: the main loop is blocked", what)
	}
}

// closedStream reports whether s, from audiotest, is closed.
func closedStream(s device.Stream) bool {
	_, err := s.Read()
	return err != nil
}

func TestGTKOpeningTheDeviceDoesNotBlockTheWindow(t *testing.T) {
	needGTK(t)
	devs := newStuckDevices(false)
	s := newSessionWith(t, "", devs)
	t.Cleanup(devs.let) // before the session ends, should the main loop wait for Open
	var connected atomic.Bool
	defer bus.Subscribe(s.b, func(bus.Connected) { connected.Store(true) })()
	m := startMurmur(t)
	s.connect(t, m)
	select {
	case <-devs.opening:
	case <-time.After(10 * time.Second):
		t.Fatal("the connection never opened its sound devices")
	}
	mainLoopFree(t, "while the device opens")
	waitUntil(t, "the connection to be reported", connected.Load)

	// Leaving does not wait for the device either; the device that opens
	// afterwards is closed at once.
	var left atomic.Bool
	defer bus.Subscribe(s.b, func(bus.Disconnected) { left.Store(true) })()
	glib.IdleAdd(func() bool { s.b.Emit(bus.DisconnectRequested{}); return false })
	mainLoopFree(t, "after leaving while the device opens")
	waitUntil(t, "leaving to finish while the device opens", left.Load)
	devs.let()
	var st device.Stream
	select {
	case st = <-devs.opened:
	case <-time.After(10 * time.Second):
		t.Fatal("the device never opened")
	}
	waitUntil(t, "the late device to be closed", func() bool { return closedStream(st) })
}

func TestGTKRefusedDeviceStillConnects(t *testing.T) {
	needGTK(t)
	devs := newStuckDevices(true)
	s := newSessionWith(t, "", devs)
	var connected atomic.Bool
	defer bus.Subscribe(s.b, func(bus.Connected) { connected.Store(true) })()
	m := startMurmur(t)
	s.connect(t, m)
	select {
	case <-devs.opening:
	case <-time.After(10 * time.Second):
		t.Fatal("the connection never opened its sound devices")
	}
	mainLoopFree(t, "after the device was refused")
	waitUntil(t, "the connection to be reported", connected.Load)
}
