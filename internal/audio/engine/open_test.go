package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// Start and Stop run on the GTK main loop; opening a device can hang in
// the sound server (a recording the server neither starts nor refuses
// gives up only after libpulse's 30 s). These tests open through a
// device that hangs or refuses.

// quick is how long Start or Stop may take at most: far less than a hung
// device, enough for a loaded test machine.
const quick = time.Second

// newEngine dials the test server and makes an engine on the connection
// that opens its device through open; it is not started.
func newEngine(t *testing.T, open func(device.Request) (IO, error)) (*Engine, *voiceServer) {
	t.Helper()
	eng, srv, _ := newEngineWith(t, Options{Open: open})
	return eng, srv
}

// newEngineWith is newEngine with opts (sending continuously) and the
// engine's bus.
func newEngineWith(t *testing.T, opts Options) (*Engine, *voiceServer, *bus.Bus) {
	t.Helper()
	gumble.RegisterMurmelOpusCodec()
	addr, ready := startVoiceServer(t, &MumbleProto.UserState{})
	cfg := gumble.NewConfig()
	cfg.Username = "Tester"
	cfg.UDPVoice = false
	client, err := gumble.DialWithDialer(new(net.Dialer), addr, cfg, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the test server's own certificate
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Disconnect() })
	srv := <-ready
	b := bus.New(nil)
	t.Cleanup(b.Close)
	opts.Mode = TransmitContinuous
	eng, err := New(client, b, selfSession, opts)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	return eng, srv, b
}

// timed runs f and fails if it does not return within quick.
func timed(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(quick):
		t.Fatalf("%s did not return within %v while the device was opening", what, quick)
	}
}

func TestHangingDeviceHoldsUpNeitherStartNorStop(t *testing.T) {
	opening := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	let := func() { once.Do(func() { close(release) }) }
	t.Cleanup(let)
	late := newLoudIO()
	eng, srv := newEngine(t, func(device.Request) (IO, error) {
		close(opening)
		<-release
		return late, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timed(t, "Start", func() { eng.Start(ctx) })
	select {
	case <-opening:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine never opened its device")
	}
	timed(t, "Stop", func() { cancel(); eng.Stop() })

	// The device the sound server hands over after all is closed at once
	// and never used.
	let()
	select {
	case <-late.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the device that opened after Stop was not closed")
	}
	if p, _ := srv.counts(); p != 0 {
		t.Fatalf("%d voice packets sent from the device that opened after Stop", p)
	}
}

func TestRefusedDeviceHoldsUpNeitherStartNorStop(t *testing.T) {
	opened := make(chan struct{})
	eng, srv := newEngine(t, func(device.Request) (IO, error) {
		close(opened)
		return nil, errors.New("device: open capture stream (48 kHz mono S16): access denied")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timed(t, "Start", func() { eng.Start(ctx) })
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine never tried to open its device")
	}
	noMorePackets(t, srv, "without a device")
	timed(t, "Stop", func() { cancel(); eng.Stop() })
}

func TestStoppedBeforeOpeningBeginsOpensNothing(t *testing.T) {
	hold := make(chan struct{})
	wait := func() { <-hold }
	openBegins.Store(&wait)
	t.Cleanup(func() { openBegins.Store(nil) })
	var opened atomic.Bool
	eng, _ := newEngine(t, func(device.Request) (IO, error) {
		opened.Store(true)
		// Refused, so that a wrong opening is reported here rather than
		// in a capture loop without a context.
		return nil, errors.New("device: opened after Stop")
	})
	ctx, cancel := context.WithCancel(context.Background())
	timed(t, "Start", func() { eng.Start(ctx) })
	timed(t, "Stop", func() { cancel(); eng.Stop() })
	// Stop's release has run once the engine has no context left.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		eng.devMu.RLock()
		gone := eng.ctx == nil
		eng.devMu.RUnlock()
		if gone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Stop never released the engine")
		}
	}
	close(hold)
	// The opening that begins now finds the engine stopped and opens
	// nothing; give it time to go wrong.
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if opened.Load() {
			t.Fatal("the engine opened its device after it was stopped")
		}
	}
}
