package gumble

import (
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"google.golang.org/protobuf/proto"
)

const (
	msgChannelState = 7
	msgTextMessage  = 11
)

// eventRecorder records the events the tests look at; onText runs for
// every text message.
type eventRecorder struct {
	mu          sync.Mutex
	disconnects []DisconnectType
	fallbacks   int
	onText      func()
}

func (r *eventRecorder) OnConnect(*ConnectEvent) {}
func (r *eventRecorder) OnDisconnect(e *DisconnectEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.disconnects = append(r.disconnects, e.Type)
}

func (r *eventRecorder) OnTextMessage(*TextMessageEvent) {
	if r.onText != nil {
		r.onText()
	}
}
func (r *eventRecorder) OnUserChange(*UserChangeEvent)                   {}
func (r *eventRecorder) OnChannelChange(*ChannelChangeEvent)             {}
func (r *eventRecorder) OnPermissionDenied(*PermissionDeniedEvent)       {}
func (r *eventRecorder) OnUserList(*UserListEvent)                       {}
func (r *eventRecorder) OnACL(*ACLEvent)                                 {}
func (r *eventRecorder) OnBanList(*BanListEvent)                         {}
func (r *eventRecorder) OnContextActionChange(*ContextActionChangeEvent) {}
func (r *eventRecorder) OnServerConfig(*ServerConfigEvent)               {}
func (r *eventRecorder) OnVoiceFallback(*VoiceFallbackEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fallbacks++
}

func (r *eventRecorder) seen() (disconnects []DisconnectType, fallbacks int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]DisconnectType(nil), r.disconnects...), r.fallbacks
}

// panicky replaces the handler of message type typ with one that panics,
// for the test.
func panicky(t *testing.T, typ int) {
	t.Helper()
	old := handlers[typ]
	handlers[typ] = func(*Client, []byte) error { panic("handler failed") }
	t.Cleanup(func() { handlers[typ] = old })
}

// serveOnce accepts one client, syncs it after it authenticated, sends
// after once start is closed (the test does that when Dial has returned:
// a connection that ends during the sync makes Dial fail), and reports
// when the client closed the connection.
func serveOnce(t *testing.T, after []proto.Message) (addr string, closed <-chan struct{}, start chan<- struct{}) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", selfStateTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	done, begin := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		conn := NewConn(nc)
		for {
			typ, _, err := conn.ReadPacket()
			if err != nil {
				return
			}
			if typ == msgAuthenticate {
				break
			}
		}
		msgs := []proto.Message{
			&MumbleProto.ChannelState{ChannelId: proto.Uint32(0), Name: proto.String("Root")},
			&MumbleProto.UserState{Session: proto.Uint32(1), Name: proto.String("Tester"), ChannelId: proto.Uint32(0)},
			&MumbleProto.ServerSync{Session: proto.Uint32(1)},
		}
		for _, m := range msgs {
			if err := conn.WriteProto(m); err != nil {
				return
			}
		}
		if len(after) > 0 {
			select {
			case <-begin:
			case <-time.After(5 * time.Second):
				return
			}
			for _, m := range after {
				if err := conn.WriteProto(m); err != nil {
					return
				}
			}
		}
		for {
			if _, _, err := conn.ReadPacket(); err != nil {
				return // the client closed the connection
			}
		}
	}()
	return ln.Addr().String(), done, begin
}

func dialTest(addr string, rec *eventRecorder) (*Client, error) {
	cfg := NewConfig()
	cfg.Username = "Tester"
	cfg.Listeners.Attach(rec)
	return DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, addr, cfg, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the test server's throwaway certificate
}

// waitClosed fails unless the client closed the connection, reported the
// end as DisconnectServerData and left its state lock free.
func waitClosed(t *testing.T, client *Client, rec *eventRecorder, closed <-chan struct{}) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the client kept the connection open")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		d, _ := rec.seen()
		if len(d) == 1 && d[0] == DisconnectServerData {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("disconnect events %v, want one DisconnectServerData", d)
		}
		time.Sleep(10 * time.Millisecond)
	}
	lockFree(t, client)
	if s := client.State(); s != StateDisconnected {
		t.Errorf("client state %v after the end", s)
	}
}

// A panic in a message handler ends the connection, not the program.
func TestHandlerPanicEndsTheConnection(t *testing.T) {
	panicky(t, msgTextMessage)
	addr, closed, start := serveOnce(t, []proto.Message{&MumbleProto.TextMessage{Message: proto.String("hi")}})
	rec := &eventRecorder{}
	client, err := dialTest(addr, rec)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	close(start)
	waitClosed(t, client, rec, closed)
}

// A panic in a listener the handler calls ends the connection too.
func TestListenerPanicEndsTheConnection(t *testing.T) {
	addr, closed, start := serveOnce(t, []proto.Message{&MumbleProto.TextMessage{Message: proto.String("hi")}})
	rec := &eventRecorder{onText: func() { panic("listener failed") }}
	client, err := dialTest(addr, rec)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	close(start)
	waitClosed(t, client, rec, closed)
}

// A panic before the server synced makes Dial fail with ErrServerData.
func TestPanicBeforeSyncFailsTheDial(t *testing.T) {
	panicky(t, msgChannelState)
	addr, closed, _ := serveOnce(t, nil)
	_, err := dialTest(addr, &eventRecorder{})
	if !errors.Is(err, ErrServerData) {
		t.Fatalf("dial error %v, want ErrServerData", err)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the client kept the connection open")
	}
}

// panickingAudio is an audio listener that panics on the first stream.
type panickingAudio struct{}

func (panickingAudio) OnAudioStream(*AudioStreamEvent) { panic("audio listener failed") }

// A panic while dispatching audio closes the connection; the dispatch
// goroutine goes on draining the queue and ends when it is closed.
func TestAudioPanicClosesTheConnection(t *testing.T) {
	client, user, _ := newDispatchTestClient(t)
	client.Config.AudioListeners.Attach(panickingAudio{})
	near, far := net.Pipe()
	t.Cleanup(func() { _ = far.Close() })
	client.Conn = NewConn(near)

	ended := make(chan struct{})
	go func() {
		defer close(ended)
		client.audioDispatchRoutine()
	}()
	packet := buildUDPTunnelPacket(user.Session, 0, sineFrame(t), nil)
	for range 3 { // the later packets are drained, not stuck
		if err := client.handleUDPTunnel(packet); err != nil {
			t.Fatalf("handleUDPTunnel: %v", err)
		}
	}
	closedConn := make(chan struct{})
	go func() {
		defer close(closedConn)
		var b [1]byte
		_, _ = far.Read(b[:]) // returns once the client closes its end
	}()
	select {
	case <-closedConn:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stayed open")
	}
	if !client.serverDataFault.Load() {
		t.Error("the fault was not recorded")
	}
	close(client.audioQueue)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the dispatch goroutine did not end with the queue")
	}
}

// A panic while handling a UDP datagram moves voice to TCP and tells the
// listeners; the connection stays.
func TestUDPPanicFallsBackToTCP(t *testing.T) {
	client, _, fake := udpVoiceClient(t, false)
	rec := &eventRecorder{}

	// A voice datagram for a known user, queued into a closed channel: a
	// state the client itself never reaches, used here only to make the
	// hand-over panic.
	func() {
		client.volatile.Lock()
		defer client.volatile.Unlock()
		client.Config.Listeners.Attach(rec)
		client.Users = Users{42: &User{Session: 42, client: client}}
		client.audioQueue = make(chan *audioJob)
		close(client.audioQueue)
	}()
	fake.sendEncrypted(t, buildUDPTunnelPacket(42, 0, []byte{0xAA, 0xBB}, nil))

	waitTransport(t, client, "tcp", 2*time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, f := rec.seen(); f == 1 {
			break
		}
		if time.Now().After(deadline) {
			_, f := rec.seen()
			t.Fatalf("%d fallback events, want 1", f)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client.serverDataFault.Load() {
		t.Error("the UDP fault ended the connection")
	}
	if s := client.UDPVoiceStats(); s.Fallbacks != 1 {
		t.Errorf("Fallbacks = %d, want 1", s.Fallbacks)
	}
	// Not for a moment, but for good: the same datagram would come again.
	select {
	case <-client.udpVoice.closed:
	case <-time.After(2 * time.Second):
		t.Error("the UDP transport goes on after the fault")
	}
}
