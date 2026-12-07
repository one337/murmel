package connection

import (
	"context"
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleUDP"
	"github.com/one337/murmel/internal/settings"
)

// A saved server's row pings in both formats until a reply names the
// server's version, then only in the format of that version, as the
// connection dialog of the official client does.
func TestSavedRowPingsInTheServersFormat(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var legacy, modern atomic.Int32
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
				legacy.Add(1)
				reply := make([]byte, 24)
				binary.BigEndian.PutUint32(reply, 1<<16|6<<8|255)
				copy(reply[4:12], in[4:12])
				_, _ = conn.WriteTo(reply, from)
			case n > 1 && in[0] == 1:
				modern.Add(1)
				var req MumbleUDP.Ping
				if proto.Unmarshal(in[1:], &req) == nil {
					reply, _ := proto.MarshalOptions{}.MarshalAppend([]byte{1}, &MumbleUDP.Ping{
						Timestamp: req.GetTimestamp(), ServerVersionV2: 1<<48 | 6<<32 | 870<<16, MaxUserCount: 10,
					})
					_, _ = conn.WriteTo(reply, from)
				}
			}
		}
	}()
	port := conn.LocalAddr().(*net.UDPAddr).Port
	r := &serverRow{entry: settings.ServerEntry{Host: "127.0.0.1", Port: port}}

	waitBoth := func(wantLegacy, wantModern int32) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && (legacy.Load() != wantLegacy || modern.Load() != wantModern) {
			time.Sleep(5 * time.Millisecond)
		}
		if legacy.Load() != wantLegacy || modern.Load() != wantModern {
			t.Fatalf("%d legacy and %d new pings, want %d and %d", legacy.Load(), modern.Load(), wantLegacy, wantModern)
		}
	}
	if _, err := r.ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitBoth(1, 1)
	if v := r.version.Load(); v < 1<<48|6<<32 {
		t.Fatalf("version %#x after the first answer", v)
	}
	if _, err := r.ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitBoth(1, 2)
}
