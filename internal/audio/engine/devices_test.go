package engine

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
)

// soundSystem is a sound system whose microphone and output can be there
// or not, and come and go. It records what was asked to open.
type soundSystem struct {
	mu       sync.Mutex
	mic, out bool
	asked    []device.Request
	open     []*countIO
	frozen   *device.List // when set, Devices lists this whatever there is
	// notAllowed: the microphone may not be used; asked for it, the
	// system refuses without trying it (as device.System does).
	notAllowed bool
	captured   int // streams opened with the microphone
}

func (s *soundSystem) set(mic, out bool) {
	s.mu.Lock()
	s.mic, s.out = mic, out
	s.mu.Unlock()
}

func (s *soundSystem) Open(r device.Request) (IO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, r)
	if !r.PlaybackOnly && s.notAllowed {
		return nil, fmt.Errorf("%w (%w)", device.ErrCaptureNotAllowed, device.ErrCapture)
	}
	if !r.PlaybackOnly && !s.mic {
		return nil, fmt.Errorf("%w: open: no such source", device.ErrCapture)
	}
	if !r.CaptureOnly && !s.out {
		return nil, fmt.Errorf("%w: open: no such sink", device.ErrPlayback)
	}
	io := &countIO{loudIO: newLoudIO()}
	s.open = append(s.open, io)
	if !r.PlaybackOnly {
		s.captured++
	}
	return io, nil
}

// countIO is a loudIO that counts what is played.
type countIO struct {
	*loudIO
	writes atomic.Int32
}

func (c *countIO) Write(f []int16) error {
	c.writes.Add(1)
	return c.loudIO.Write(f)
}

// Devices lists the microphone and the output; an output brings its
// monitor, which is no microphone.
func (s *soundSystem) Devices() (*device.List, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen != nil {
		return s.frozen, nil
	}
	l := &device.List{}
	if s.mic {
		l.Capture = append(l.Capture, device.Info{Name: "Microphone"})
	}
	if s.out {
		l.Capture = append(l.Capture, device.Info{Name: "Monitor of Speakers"})
		l.Playback = append(l.Playback, device.Info{Name: "Speakers"})
	}
	return l, nil
}

// requests returns what was asked to open so far.
func (s *soundSystem) requests() []device.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]device.Request(nil), s.asked...)
}

// latest returns the stream opened last.
func (s *soundSystem) latest() *countIO {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.open) == 0 {
		return nil
	}
	return s.open[len(s.open)-1]
}

// started starts an engine on sys and returns the AudioDevices reports.
func started(t *testing.T, sys *soundSystem) (*Engine, *voiceServer, <-chan bus.AudioDevices) {
	t.Helper()
	eng, srv, b := newEngineWith(t, Options{Open: sys.Open, Devices: sys.Devices, DevicesEvery: 20 * time.Millisecond})
	reports := make(chan bus.AudioDevices, 16)
	t.Cleanup(bus.Subscribe(b, func(ev bus.AudioDevices) { reports <- ev }))
	ctx, cancel := context.WithCancel(context.Background())
	eng.Start(ctx)
	t.Cleanup(func() { cancel(); eng.Stop() })
	return eng, srv, reports
}

// wantReport waits for the next report and checks it.
func wantReport(t *testing.T, reports <-chan bus.AudioDevices, what string, in, out bus.AudioDeviceState) {
	t.Helper()
	select {
	case ev := <-reports:
		if ev.Input != in || ev.Output != out {
			t.Fatalf("%s: reported input %v, output %v; want %v, %v", what, ev.Input, ev.Output, in, out)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: no report (want input %v, output %v)", what, in, out)
	}
}

func TestBothDevicesAreReported(t *testing.T) {
	sys := &soundSystem{mic: true, out: true}
	_, _, reports := started(t, sys)
	wantReport(t, reports, "microphone and output", bus.AudioDeviceOK, bus.AudioDeviceOK)
	if r := sys.requests(); len(r) != 1 || r[0].PlaybackOnly || r[0].CaptureOnly {
		t.Errorf("asked %+v, want the pair once", r)
	}
}

// Without a microphone the output opens alone: one can listen.
func TestWithoutAMicrophoneTheOutputOpensAlone(t *testing.T) {
	sys := &soundSystem{out: true}
	_, _, reports := started(t, sys)
	wantReport(t, reports, "no microphone", bus.AudioDeviceMissing, bus.AudioDeviceOK)
	r := sys.requests()
	if len(r) != 2 || !r[1].PlaybackOnly || sys.latest() == nil {
		t.Errorf("asked %+v, want the pair, then the output alone, open", r)
	}
}

// Without an output the microphone opens alone: one can speak.
func TestWithoutAnOutputTheMicrophoneOpensAlone(t *testing.T) {
	sys := &soundSystem{mic: true}
	_, srv, reports := started(t, sys)
	wantReport(t, reports, "no output", bus.AudioDeviceOK, bus.AudioDeviceMissing)
	if r := sys.requests(); len(r) != 2 || !r[1].CaptureOnly {
		t.Errorf("asked %+v, want the pair, then the microphone alone", r)
	}
	waitPackets(t, srv, 5)
}

func TestWithoutAnyDeviceBothAreMissing(t *testing.T) {
	sys := &soundSystem{}
	_, _, reports := started(t, sys)
	wantReport(t, reports, "nothing", bus.AudioDeviceMissing, bus.AudioDeviceMissing)
}

// A microphone that may not be used is reported so and the output opens
// alone; allowed later, the microphone opens with the output.
func TestAMicrophoneNotAllowedIsNotTried(t *testing.T) {
	sys := &soundSystem{mic: true, out: true, notAllowed: true}
	eng, _, reports := started(t, sys)
	wantReport(t, reports, "not allowed", bus.AudioDeviceNotAllowed, bus.AudioDeviceOK)
	sys.mu.Lock()
	captured := sys.captured
	sys.mu.Unlock()
	if captured != 0 {
		t.Fatalf("%d streams with the microphone while it is not allowed", captured)
	}
	if r := sys.requests(); !r[len(r)-1].PlaybackOnly {
		t.Errorf("asked %+v last, want the output alone", r[len(r)-1])
	}
	first := sys.latest()
	// AllowCapture opens again only after "not allowed": the same report
	// stays while it still is not.
	eng.AllowCapture()
	time.Sleep(100 * time.Millisecond)
	sys.mu.Lock()
	sys.notAllowed = false
	sys.mu.Unlock()
	eng.AllowCapture()
	wantReport(t, reports, "allowed", bus.AudioDeviceOK, bus.AudioDeviceOK)
	r := sys.requests()
	if last := r[len(r)-1]; last.PlaybackOnly || last.CaptureOnly {
		t.Errorf("asked %+v after allowing, want the pair", last)
	}
	select {
	case <-first.done:
	case <-time.After(5 * time.Second):
		t.Error("the output opened alone was not closed")
	}
}

// A microphone plugged in later is opened, and one that goes away is
// reported; the same for the output.
func TestDevicesThatComeAndGo(t *testing.T) {
	sys := &soundSystem{out: true}
	_, _, reports := started(t, sys)
	wantReport(t, reports, "no microphone", bus.AudioDeviceMissing, bus.AudioDeviceOK)
	sys.set(true, true)
	wantReport(t, reports, "microphone plugged in", bus.AudioDeviceOK, bus.AudioDeviceOK)
	sys.set(true, false)
	wantReport(t, reports, "output gone", bus.AudioDeviceOK, bus.AudioDeviceMissing)
	sys.set(true, true)
	wantReport(t, reports, "output back", bus.AudioDeviceOK, bus.AudioDeviceOK)
}

// A device that stops while in use (unplugged, sound server gone) is
// opened again, which reports what is left.
func TestADeviceThatStopsIsOpenedAgain(t *testing.T) {
	sys := &soundSystem{mic: true, out: true}
	_, _, reports := started(t, sys)
	wantReport(t, reports, "both", bus.AudioDeviceOK, bus.AudioDeviceOK)
	first := sys.latest()
	// The list stays the same: only the stop tells.
	list, _ := sys.Devices()
	sys.mu.Lock()
	sys.frozen = list
	sys.mic = false
	sys.mu.Unlock()
	first.errs <- device.ErrDeviceGone
	wantReport(t, reports, "after the stop", bus.AudioDeviceMissing, bus.AudioDeviceOK)
}

// Without an output nothing is played into the microphone-only stream
// (it would fill up, and the stall watch would reopen it over and over).
func TestWithoutAnOutputNothingIsPlayed(t *testing.T) {
	sys := &soundSystem{mic: true}
	eng, _, reports := started(t, sys)
	wantReport(t, reports, "no output", bus.AudioDeviceOK, bus.AudioDeviceMissing)
	io := sys.latest()
	decodeValues(eng.mix)
	for i := range 30 {
		eng.mix.push(7, value(int64(i), 100), time.Now())
		time.Sleep(10 * time.Millisecond)
	}
	if n := io.writes.Load(); n != 0 {
		t.Errorf("%d frames played without an output", n)
	}
	// With the output the same voice is played (the test can tell).
	sys.set(true, true)
	wantReport(t, reports, "output plugged in", bus.AudioDeviceOK, bus.AudioDeviceOK)
	io = sys.latest()
	for i := range 30 {
		eng.mix.push(7, value(int64(30+i), 100), time.Now())
		time.Sleep(10 * time.Millisecond)
	}
	if io.writes.Load() == 0 {
		t.Error("nothing played with the output")
	}
}

// A device that comes or goes is announced, each time once, also when the
// microphone and the output in use stay; nothing is announced otherwise.
func TestDeviceChangesAreAnnounced(t *testing.T) {
	sys := &soundSystem{mic: true, out: true}
	eng, _, b := newEngineWith(t, Options{Open: sys.Open, Devices: sys.Devices, DevicesEvery: 20 * time.Millisecond})
	var changes atomic.Int32
	t.Cleanup(bus.Subscribe(b, func(bus.SoundDevicesChanged) { changes.Add(1) }))
	ctx, cancel := context.WithCancel(context.Background())
	eng.Start(ctx)
	t.Cleanup(func() { cancel(); eng.Stop() })
	want := func(what string, n int32) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); changes.Load() < n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: announced %d times, want %d", what, changes.Load(), n)
			}
		}
		time.Sleep(100 * time.Millisecond)
		if got := changes.Load(); got != n {
			t.Fatalf("%s: announced %d times, want %d", what, got, n)
		}
	}
	want("at the start", 0)
	sys.set(false, true)
	want("microphone gone", 1)
	sys.set(true, true)
	want("microphone back", 2)
}
