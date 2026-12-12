package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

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
func newEngine(t *testing.T, open func(string, string, time.Duration) (IO, error)) (*Engine, *voiceServer) {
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
	eng, err := New(client, bus.New(nil), selfSession, Options{Mode: TransmitContinuous, Open: open})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	return eng, srv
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
	eng, srv := newEngine(t, func(string, string, time.Duration) (IO, error) {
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
	eng, srv := newEngine(t, func(string, string, time.Duration) (IO, error) {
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
