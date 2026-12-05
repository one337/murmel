package gumble

import (
	"encoding/binary"
	"net"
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
			case n == 12:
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
			resp, err := PingVersion(srv.addr(), c.version, 0, 2*time.Second)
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
