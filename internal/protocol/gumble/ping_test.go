package gumble

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleUDP"
)

// Ping replies arriving while a ping is being sent are counted without a
// data race (run with -race), and the sent ping carries a count that was
// valid at some point.
func TestPingCountsRepliesWhileSending(t *testing.T) {
	client, packets := framingConn(t)
	client.end = make(chan struct{})
	const replies = 200

	var wg sync.WaitGroup
	wg.Go(client.pingRoutine)
	wg.Go(func() {
		for range replies {
			if err := client.handlePing(nil); err != nil {
				t.Errorf("handlePing: %v", err)
			}
		}
	})

	p := <-packets
	if p.pType != 3 {
		t.Fatalf("first packet type %d, want 3 (Ping)", p.pType)
	}
	var ping MumbleProto.Ping
	if err := proto.Unmarshal(p.body, &ping); err != nil {
		t.Fatal(err)
	}
	if n := ping.GetTcpPackets(); n > replies {
		t.Errorf("ping reports %d received packets, more than the %d replies", n, replies)
	}
	close(client.end)
	wg.Wait()
}

// fakePingServer answers the server list's pings like a server that knows
// the legacy format (legacy), the MumbleUDP format (modern), or both, and
// counts the requests of each format it received.
type fakePingServer struct {
	conn                   net.PacketConn
	legacyIn, protobufIn   atomic.Int32
	legacyOut, protobufOut bool
}

func newFakePingServer(t *testing.T, legacy, modern bool) *fakePingServer {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f := &fakePingServer{conn: conn, legacyOut: legacy, protobufOut: modern}
	go func() {
		buf := make([]byte, 1024)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			in := buf[:n]
			switch {
			// A legacy ping starts with four zero bytes; one in the new
			// format, which can be 12 bytes long too, with header byte 1.
			case n == 12 && in[0] == 0:
				f.legacyIn.Add(1)
				if f.legacyOut {
					reply := make([]byte, 24)
					binary.BigEndian.PutUint32(reply, legacy16)
					copy(reply[4:12], in[4:12])
					binary.BigEndian.PutUint32(reply[12:], 3)
					binary.BigEndian.PutUint32(reply[16:], 100)
					binary.BigEndian.PutUint32(reply[20:], 558000)
					_, _ = conn.WriteTo(reply, from)
				}
			case n > 1 && in[0] == udpProtobufPing:
				f.protobufIn.Add(1)
				var req MumbleUDP.Ping
				if f.protobufOut && proto.Unmarshal(in[1:], &req) == nil && req.GetRequestExtendedInformation() {
					reply, _ := proto.MarshalOptions{}.MarshalAppend([]byte{udpProtobufPing}, &MumbleUDP.Ping{
						Timestamp: req.GetTimestamp(), ServerVersionV2: full16,
						UserCount: 4, MaxUserCount: 100, MaxBandwidthPerUser: 558000,
					})
					_, _ = conn.WriteTo(reply, from)
				}
			}
		}
	}()
	return f
}

func (f *fakePingServer) addr() string { return f.conn.LocalAddr().String() }

// A ping to a server of unknown version goes out in both formats and
// takes the first reply, from a server that knows either format; with a
// known version it takes only that version's format, as the official
// client's connection dialog does.
func TestPingVersion(t *testing.T) {
	for _, c := range []struct {
		name                string
		legacy, modern      bool
		version             uint64
		wantLegacy, wantNew bool
		users               int
		patch               uint16
	}{
		{"unknown, server of 1.4", true, false, 0, true, true, 3, 255},
		{"unknown, server that knows only the new format", false, true, 0, true, true, 4, 870},
		{"known 1.6", true, true, full16, false, true, 4, 870},
		{"known 1.5.0 from a legacy reply", true, true, 1<<48 | 5<<32, false, true, 4, 870},
		{"known 1.4", true, true, versionFromComponents(1, 4, 255), true, false, 3, 255},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newFakePingServer(t, c.legacy, c.modern)
			resp, err := PingVersion(context.Background(), srv.addr(), c.version, 0, 2*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, patch := resp.Version.SemanticVersion(); resp.ConnectedUsers != c.users || patch != c.patch ||
				resp.MaximumUsers != 100 || resp.MaximumBitrate != 558000 || resp.Ping <= 0 {
				t.Fatalf("reply %+v", resp)
			}
			// The other format's request may still be on its way.
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) && ((srv.legacyIn.Load() > 0) != c.wantLegacy || (srv.protobufIn.Load() > 0) != c.wantNew) {
				time.Sleep(5 * time.Millisecond)
			}
			if (srv.legacyIn.Load() > 0) != c.wantLegacy || (srv.protobufIn.Load() > 0) != c.wantNew {
				t.Fatalf("server received %d legacy and %d new requests", srv.legacyIn.Load(), srv.protobufIn.Load())
			}
		})
	}
}

// Ping is PingVersion for an unknown version.
func TestPingWithoutVersion(t *testing.T) {
	srv := newFakePingServer(t, false, true)
	resp, err := Ping(srv.addr(), 0, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Version.Full() != full16 {
		t.Fatalf("version %#x", resp.Version.Full())
	}
}

// A ping to a closed port fails at once with the error of the send, also
// when the ping goes out in both formats and only the second packet gets
// the error; it does not wait for the timeout.
func TestPingToClosedPortFailsAtOnce(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := conn.LocalAddr().String()
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	const timeout = 10 * time.Second
	for _, c := range []struct {
		name    string
		version uint64
	}{
		{"unknown", 0},
		{"known 1.4", versionFromComponents(1, 4, 255)},
		{"known 1.5", versionFromComponents(1, 5, 0)},
	} {
		for _, interval := range []time.Duration{0, 500 * time.Millisecond} {
			t.Run(c.name+"/interval "+interval.String(), func(t *testing.T) {
				start := time.Now()
				resp, err := PingVersion(context.Background(), addr, c.version, interval, timeout)
				if err == nil {
					t.Fatalf("reply %+v from a closed port", resp)
				}
				if took := time.Since(start); took > timeout/2 {
					t.Fatalf("error %v after %v, want it at once", err, took)
				}
				var nerr net.Error
				if errors.As(err, &nerr) && nerr.Timeout() {
					t.Fatalf("timeout error %v, want the error of the send", err)
				}
			})
		}
	}
}

// A ping whose resend cannot be sent ends with the error of that send, not
// with the timeout: over a connection whose writes fail after the first
// ping, in both formats and in one.
func TestPingEndsWhenAResendFails(t *testing.T) {
	const timeout = 10 * time.Second
	for _, c := range []struct {
		name    string
		version uint64
		writes  int // writes of the first ping
	}{
		{"unknown", 0, 2},
		{"known 1.4", versionFromComponents(1, 4, 255), 1},
		{"known 1.5", versionFromComponents(1, 5, 0), 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			conn := newFailingConn(c.writes)
			start := time.Now()
			resp, err := ping(context.Background(), conn, c.version, 50*time.Millisecond, start.Add(timeout))
			if !errors.Is(err, errResendFailed) {
				t.Fatalf("reply %+v, error %v after %v, want %v", resp, err, time.Since(start), errResendFailed)
			}
			if took := time.Since(start); took > timeout/2 {
				t.Fatalf("ended after %v, want it at the failed resend", took)
			}
		})
	}
}

var errResendFailed = errors.New("resend failed")

// failingConn is a connection to a server that never answers: its first
// writes go out, every later one fails with errResendFailed; a read waits
// for the read deadline.
type failingConn struct {
	mu       sync.Mutex
	ok       int // writes that still go out
	deadline time.Time
	changed  chan struct{} // closed and replaced when the deadline changes
}

func newFailingConn(ok int) *failingConn {
	return &failingConn{ok: ok, changed: make(chan struct{})}
}

func (c *failingConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ok == 0 {
		return 0, errResendFailed
	}
	c.ok--
	return len(b), nil
}

func (c *failingConn) Read([]byte) (int, error) {
	for {
		c.mu.Lock()
		deadline, changed := c.deadline, c.changed
		c.mu.Unlock()
		var expired <-chan time.Time
		if !deadline.IsZero() {
			if !time.Now().Before(deadline) {
				return 0, os.ErrDeadlineExceeded
			}
			expired = time.After(time.Until(deadline))
		}
		select {
		case <-expired:
		case <-changed:
		}
	}
}

func (c *failingConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	close(c.changed)
	c.changed = make(chan struct{})
	return nil
}

func (c *failingConn) SetDeadline(t time.Time) error    { return c.SetReadDeadline(t) }
func (c *failingConn) SetWriteDeadline(time.Time) error { return nil }
func (c *failingConn) Close() error                     { return nil }
func (c *failingConn) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (c *failingConn) RemoteAddr() net.Addr             { return &net.UDPAddr{} }

// A ping to a server that never answers ends as soon as its context ends,
// with the error of the context, not with the timeout.
func TestPingEndsWithItsContext(t *testing.T) {
	srv := newFakePingServer(t, false, false) // receives, never answers
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for srv.legacyIn.Load()+srv.protobufIn.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	const timeout = 10 * time.Second
	start := time.Now()
	resp, err := PingVersion(ctx, srv.addr(), 0, 500*time.Millisecond, timeout)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("reply %+v, error %v, want %v", resp, err, context.Canceled)
	}
	if took := time.Since(start); took > timeout/2 {
		t.Fatalf("ended after %v, want it when the context ends", took)
	}
}
