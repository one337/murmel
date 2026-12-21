package engine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/protocol/gumble/varint"
)

// The tests in this file connect a real gumble client to a minimal Mumble
// server in the test process and count the voice packets that arrive
// there (over the TCP tunnel). The own user's state reaches the engine the
// way it does on a real server: as UserState messages.

const (
	msgUDPTunnel = 1
	selfSession  = 1
)

// voiceServer is the server side of one test connection.
type voiceServer struct {
	conn *gumble.Conn

	mu          sync.Mutex
	packets     int // voice packets received
	terminators int // of them with the end-of-stream flag
}

func (s *voiceServer) counts() (packets, terminators int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.packets, s.terminators
}

// setState sends a UserState for the own user, as a server does when it or
// the user changes the user's mute, deafen or suppress flags.
func (s *voiceServer) setState(t *testing.T, st *MumbleProto.UserState) {
	t.Helper()
	st.Session = proto.Uint32(selfSession)
	if err := s.conn.WriteProto(st); err != nil {
		t.Fatalf("send UserState: %v", err)
	}
}

func testTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "voice test server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
}

// startVoiceServer accepts one client, announces the own user in the state
// initial (Session is filled in) and counts the voice packets it receives.
func startVoiceServer(t *testing.T, initial *MumbleProto.UserState) (addr string, srv <-chan *voiceServer) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", testTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ready := make(chan *voiceServer, 1)
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		s := &voiceServer{conn: gumble.NewConn(nc)}
		t.Cleanup(func() { _ = nc.Close() })
		for {
			typ, _, err := s.conn.ReadPacket()
			if err != nil {
				return
			}
			if typ == 2 { // Authenticate
				break
			}
		}
		initial.Session = proto.Uint32(selfSession)
		initial.Name = proto.String("Tester")
		initial.ChannelId = proto.Uint32(0)
		for _, m := range []proto.Message{
			&MumbleProto.Version{VersionV1: proto.Uint32(1<<16 | 4<<8)},
			&MumbleProto.CodecVersion{Alpha: proto.Int32(0), Beta: proto.Int32(0), PreferAlpha: proto.Bool(true), Opus: proto.Bool(true)},
			&MumbleProto.ChannelState{ChannelId: proto.Uint32(0), Name: proto.String("Root")},
			initial,
			&MumbleProto.ServerSync{Session: proto.Uint32(selfSession), MaxBandwidth: proto.Uint32(558000), WelcomeText: proto.String("")},
		} {
			if err := s.conn.WriteProto(m); err != nil {
				return
			}
		}
		ready <- s
		for {
			typ, body, err := s.conn.ReadPacket()
			if err != nil {
				return
			}
			if typ != msgUDPTunnel || len(body) < 2 {
				continue
			}
			// Header byte, sequence, then the Opus length whose 0x2000
			// bit marks the end of the stream.
			_, n := varint.Decode(body[1:])
			if n <= 0 {
				continue
			}
			l, m := varint.Decode(body[1+n:])
			if m <= 0 {
				continue
			}
			s.mu.Lock()
			s.packets++
			if l&0x2000 != 0 {
				s.terminators++
			}
			s.mu.Unlock()
		}
	}()
	return ln.Addr().String(), ready
}

// loudIO is a microphone that always hears a loud tone, a frame every
// millisecond (faster than real time keeps the tests short).
type loudIO struct {
	buf  [480]int16
	errs chan error
	done chan struct{}
	once sync.Once
}

func newLoudIO() *loudIO {
	l := &loudIO{errs: make(chan error), done: make(chan struct{})}
	for i := range l.buf {
		if i%20 < 10 {
			l.buf[i] = 12000
		} else {
			l.buf[i] = -12000
		}
	}
	return l
}

func (l *loudIO) Read() ([]int16, error) {
	select {
	case <-l.done:
		return nil, net.ErrClosed
	case <-time.After(time.Millisecond):
	}
	return l.buf[:], nil
}
func (l *loudIO) Write([]int16) error  { return nil }
func (l *loudIO) Errors() <-chan error { return l.errs }
func (l *loudIO) Close() error         { l.once.Do(func() { close(l.done) }); return nil }

// connectEngine dials the test server and starts an engine on the
// connection that sends continuously while it may.
func connectEngine(t *testing.T, initial *MumbleProto.UserState, opts Options) (*Engine, *gumble.Client, *voiceServer) {
	t.Helper()
	gumble.RegisterMurmelOpusCodec()
	addr, ready := startVoiceServer(t, initial)
	cfg := gumble.NewConfig()
	cfg.Username = "Tester"
	cfg.UDPVoice = false
	client, err := gumble.DialWithDialer(new(net.Dialer), addr, cfg, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the test server's own certificate
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Disconnect() })
	srv := <-ready

	opts.Mode = TransmitContinuous
	if opts.Open == nil {
		opts.Open = func(device.Request) (IO, error) { return newLoudIO(), nil }
	}
	eng, err := New(client, bus.New(nil), selfSession, opts)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	eng.Start(ctx)
	t.Cleanup(func() { cancel(); eng.Stop() })
	return eng, client, srv
}

// settle waits until no more voice packets arrive and returns the counts.
func settle(t *testing.T, srv *voiceServer) (packets, terminators int) {
	t.Helper()
	last, _ := srv.counts()
	for range 20 {
		time.Sleep(150 * time.Millisecond)
		p, term := srv.counts()
		if p == last {
			return p, term
		}
		last = p
	}
	t.Fatalf("voice packets keep arriving (%d so far)", last)
	return 0, 0
}

// waitPackets waits until at least n voice packets arrived.
func waitPackets(t *testing.T, srv *voiceServer, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if p, _ := srv.counts(); p >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	p, _ := srv.counts()
	t.Fatalf("%d voice packets arrived, want at least %d", p, n)
}

// noMorePackets checks that no voice packet arrives for a while.
func noMorePackets(t *testing.T, srv *voiceServer, what string) {
	t.Helper()
	before, _ := srv.counts()
	time.Sleep(300 * time.Millisecond)
	if after, _ := srv.counts(); after != before {
		t.Fatalf("%s: %d voice packets arrived, want none", what, after-before)
	}
}

func TestVoiceIsSentWhileAllowed(t *testing.T) {
	_, _, srv := connectEngine(t, &MumbleProto.UserState{}, Options{})
	waitPackets(t, srv, 20)
}

// Each state in which the server drops the own voice stops the sending:
// the open stream ends with one packet that carries the end-of-stream flag,
// then nothing is sent until the state is lifted again.
func TestNoVoiceWhileServerWouldDropIt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		set, off *MumbleProto.UserState
	}{
		{"muted by the server", &MumbleProto.UserState{Mute: proto.Bool(true)}, &MumbleProto.UserState{Mute: proto.Bool(false)}},
		{"deafened by the server", &MumbleProto.UserState{Mute: proto.Bool(true), Deaf: proto.Bool(true)},
			&MumbleProto.UserState{Mute: proto.Bool(false), Deaf: proto.Bool(false)}},
		{"not allowed to speak", &MumbleProto.UserState{Suppress: proto.Bool(true)}, &MumbleProto.UserState{Suppress: proto.Bool(false)}},
		{"muted themselves", &MumbleProto.UserState{SelfMute: proto.Bool(true)}, &MumbleProto.UserState{SelfMute: proto.Bool(false)}},
		{"deafened themselves", &MumbleProto.UserState{SelfMute: proto.Bool(true), SelfDeaf: proto.Bool(true)},
			&MumbleProto.UserState{SelfMute: proto.Bool(false), SelfDeaf: proto.Bool(false)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, srv := connectEngine(t, &MumbleProto.UserState{}, Options{})
			waitPackets(t, srv, 20)
			_, term0 := srv.counts()
			srv.setState(t, tc.set)
			_, term := settle(t, srv)
			if term != term0+1 {
				t.Fatalf("%d end-of-stream packets after the change, want 1", term-term0)
			}
			noMorePackets(t, srv, tc.name)

			srv.setState(t, tc.off)
			p, _ := srv.counts()
			waitPackets(t, srv, p+20)
		})
	}
}

// A connection that starts in a state the server drops never sends a
// single voice packet: the decision is made before the first frame.
func TestNoVoiceWhenConnectingInto(t *testing.T) {
	for _, tc := range []struct {
		name    string
		initial *MumbleProto.UserState
	}{
		{"a channel without the right to speak", &MumbleProto.UserState{Suppress: proto.Bool(true)}},
		{"server mute", &MumbleProto.UserState{Mute: proto.Bool(true)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, srv := connectEngine(t, tc.initial, Options{})
			time.Sleep(500 * time.Millisecond)
			if p, _ := srv.counts(); p != 0 {
				t.Fatalf("%d voice packets arrived, want none", p)
			}
		})
	}
}

// Muting oneself here holds the voice back at once, before the server
// confirms it; a mute set before connecting applies from the start.
func TestSelfMuteHoldsVoiceBackAtOnce(t *testing.T) {
	eng, _, srv := connectEngine(t, &MumbleProto.UserState{}, Options{})
	waitPackets(t, srv, 20)
	eng.SetSelfMuted(true)
	settle(t, srv)
	noMorePackets(t, srv, "muted here, not yet confirmed")
	eng.SetSelfMuted(false)
	p, _ := srv.counts()
	waitPackets(t, srv, p+20)
}

func TestSelfMutedBeforeConnecting(t *testing.T) {
	_, _, srv := connectEngine(t, &MumbleProto.UserState{}, Options{SelfMuted: true})
	time.Sleep(500 * time.Millisecond)
	if p, _ := srv.counts(); p != 0 {
		t.Fatalf("%d voice packets arrived, want none", p)
	}
}

func TestNotAllowedAfterDisconnect(t *testing.T) {
	eng, client, srv := connectEngine(t, &MumbleProto.UserState{}, Options{})
	waitPackets(t, srv, 1)
	_ = client.Disconnect()
	deadline := time.Now().Add(2 * time.Second)
	for eng.mayTransmit() {
		if time.Now().After(deadline) {
			t.Fatal("sending still allowed after the connection ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServerPasses(t *testing.T) {
	if serverPasses(nil) {
		t.Fatal("an unknown user passes")
	}
	for _, tc := range []struct {
		name string
		u    gumble.User
		want bool
	}{
		{"free", gumble.User{}, true},
		{"muted", gumble.User{Muted: true}, false},
		{"deafened", gumble.User{Deafened: true}, false},
		{"suppressed", gumble.User{Suppressed: true}, false},
		{"self-muted", gumble.User{SelfMuted: true}, false},
		{"self-deafened", gumble.User{SelfDeafened: true}, false},
	} {
		if got := serverPasses(&tc.u); got != tc.want {
			t.Errorf("%s: serverPasses = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Frames taken while sending was not allowed never go out as pre-roll.
func TestLastFrames(t *testing.T) {
	frames := [][]int16{{1}, {2}, {3}}
	for _, tc := range []struct{ n, want int }{{0, 0}, {2, 2}, {3, 3}, {9, 3}} {
		got := lastFrames(frames, tc.n)
		if len(got) != tc.want {
			t.Fatalf("lastFrames(3 frames, %d) = %d frames, want %d", tc.n, len(got), tc.want)
		}
		if tc.want > 0 && got[len(got)-1][0] != 3 {
			t.Fatalf("lastFrames(3 frames, %d) does not end with the newest frame", tc.n)
		}
	}
}

// steppedIO hands out exactly the frames the test feeds, one per Read; a
// Read asks for the next frame only after the previous one went through
// the capture loop.
type steppedIO struct {
	want   chan struct{}
	frames chan []int16
	errs   chan error
	done   chan struct{}
	once   sync.Once
}

func newSteppedIO() *steppedIO {
	return &steppedIO{want: make(chan struct{}), frames: make(chan []int16), errs: make(chan error), done: make(chan struct{})}
}

func (s *steppedIO) Read() ([]int16, error) {
	select {
	case s.want <- struct{}{}:
	case <-s.done:
		return nil, net.ErrClosed
	}
	select {
	case f := <-s.frames:
		return f, nil
	case <-s.done:
		return nil, net.ErrClosed
	}
}
func (s *steppedIO) Write([]int16) error  { return nil }
func (s *steppedIO) Errors() <-chan error { return s.errs }
func (s *steppedIO) Close() error         { s.once.Do(func() { close(s.done) }); return nil }

// processed waits until the capture loop asks for the next frame, i.e. it
// is done with the previous one; feed then hands that frame over.
func (s *steppedIO) processed()     { <-s.want }
func (s *steppedIO) feed(f []int16) { s.frames <- f }
func (s *steppedIO) feedN(f []int16, n int) {
	for range n {
		s.processed()
		s.feed(f)
	}
}

// voiceActivationPackets sends one spoken episode by voice activation,
// starting right after the microphone was unmuted, and counts the packets
// of 10 ms that reach the server. mutedBefore: the microphone was muted
// during the silence before.
func voiceActivationPackets(t *testing.T, mutedBefore bool) int {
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
	defer client.Disconnect() //nolint:errcheck // the test is over
	srv := <-ready
	mic := newSteppedIO()
	eng, err := New(client, bus.New(nil), selfSession, Options{
		Mode:         TransmitVoiceActivation,
		PacketFrames: 1,
		SelfMuted:    mutedBefore,
		Open:         func(device.Request) (IO, error) { return mic, nil },
	})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	eng.Start(ctx)
	defer func() { cancel(); eng.Stop() }()

	silence := make([]int16, 480)
	loud := newLoudIO().buf[:]
	mic.feedN(silence, 20)
	mic.processed()
	eng.SetSelfMuted(false)
	mic.feed(loud)
	mic.feedN(loud, 29)
	mic.feedN(silence, 60)
	p, term := settle(t, srv)
	if term != 1 {
		t.Fatalf("%d end-of-stream packets, want 1", term)
	}
	return p
}

// The pre-roll sent at the start of speech holds only frames taken while
// the microphone was not muted: the six silent frames before the first loud
// one were taken while muted and stay here.
func TestPreRollLeavesOutMutedFrames(t *testing.T) {
	free := voiceActivationPackets(t, false)
	unmuted := voiceActivationPackets(t, true)
	if unmuted != free-6 {
		t.Fatalf("%d packets after unmuting, %d without muting: want exactly six less", unmuted, free)
	}
}

// The level meter learns from the engine whether the voice is really
// sent: while it is held back, detected speech is reported as not sent.
func TestInputLevelReportsHeldBackVoice(t *testing.T) {
	eng, _, srv := connectEngine(t, &MumbleProto.UserState{}, Options{})
	var mu sync.Mutex
	var last bus.InputLevel
	unsub := bus.Subscribe(eng.b, func(ev bus.InputLevel) {
		mu.Lock()
		last = ev
		mu.Unlock()
	})
	defer unsub()
	expect := func(what string, transmitting bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			mu.Lock()
			ev := last
			mu.Unlock()
			if ev.Detected && ev.Transmitting == transmitting {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: last level %+v, want detected speech with Transmitting %v", what, ev, transmitting)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitPackets(t, srv, 1)
	expect("free", true)
	for _, tc := range []struct {
		name     string
		set, off *MumbleProto.UserState
	}{
		{"muted by the server", &MumbleProto.UserState{Mute: proto.Bool(true)}, &MumbleProto.UserState{Mute: proto.Bool(false)}},
		{"not allowed to speak", &MumbleProto.UserState{Suppress: proto.Bool(true)}, &MumbleProto.UserState{Suppress: proto.Bool(false)}},
		{"deafened by the server", &MumbleProto.UserState{Mute: proto.Bool(true), Deaf: proto.Bool(true)},
			&MumbleProto.UserState{Mute: proto.Bool(false), Deaf: proto.Bool(false)}},
		{"muted themselves", &MumbleProto.UserState{SelfMute: proto.Bool(true)}, &MumbleProto.UserState{SelfMute: proto.Bool(false)}},
		{"deafened themselves", &MumbleProto.UserState{SelfMute: proto.Bool(true), SelfDeaf: proto.Bool(true)},
			&MumbleProto.UserState{SelfMute: proto.Bool(false), SelfDeaf: proto.Bool(false)}},
	} {
		srv.setState(t, tc.set)
		expect(tc.name, false)
		srv.setState(t, tc.off)
		expect(tc.name+", lifted", true)
	}
}
