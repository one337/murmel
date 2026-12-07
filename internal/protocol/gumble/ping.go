package gumble

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleUDP"
	"google.golang.org/protobuf/proto"
)

// PingResponse contains information about a server that responded to a UDP
// ping packet.
type PingResponse struct {
	// The address of the pinged server.
	Address *net.UDPAddr
	// The round-trip time from the client to the server.
	Ping time.Duration
	// The server's version. Only the Version and V2 fields and the Full
	// and SemanticVersion methods of the value will be valid.
	Version Version
	// The number users currently connected to the server.
	ConnectedUsers int
	// The maximum number of users that can connect to the server.
	MaximumUsers int
	// The maximum audio bitrate per user for the server.
	MaximumBitrate int
}

// Ping is PingVersion for a server whose version is not known.
func Ping(address string, interval, timeout time.Duration) (*PingResponse, error) {
	return PingVersion(context.Background(), address, 0, interval, timeout)
}

// PingVersion sends a UDP ping packet to the given server, asking for its
// details, as the connection dialog of the official client does
// (ConnectDialog.cpp sendPing, udpReply). serverVersion is the version an
// earlier reply reported (PingResponse.Version.Full()), or 0 if it is not
// known: then the ping goes out in the legacy format and in the format of
// Mumble 1.5, for a server that knows only the newer one; otherwise in the
// format of that version. Replies are read in both formats. If interval is
// positive, the ping is retransmitted at every interval. The ping ends
// with ctx, then with the error of ctx.
//
// Returns a PingResponse and nil on success. The function will return nil and
// an error if a packet cannot be sent (for example because the server's port
// is closed) or a valid response is not received after the given timeout.
func PingVersion(ctx context.Context, address string, serverVersion uint64, interval, timeout time.Duration) (*PingResponse, error) {
	if timeout < 0 {
		return nil, errors.New("gumble: timeout must be positive")
	}
	deadline := time.Now().Add(timeout)
	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "udp", address)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	return ping(ctx, conn, serverVersion, interval, deadline)
}

// ping is PingVersion over conn, a connection to the server, until
// deadline.
func ping(ctx context.Context, conn net.Conn, serverVersion uint64, interval time.Duration, deadline time.Time) (*PingResponse, error) {
	_ = conn.SetReadDeadline(deadline) // fails only on a closed connection, and then so does the read
	stop := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })
	defer stop()

	var (
		idsLock sync.Mutex
		ids     = make(map[uint64]time.Time)
	)

	// A lost ping gets no reply and ends in the timeout. A packet that
	// cannot be sent ends the ping with that error: the error of a closed
	// port can arrive on the second packet of a ping in both formats.
	buildSendPacket := func() error {
		var id [8]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil
		}
		stamp := binary.LittleEndian.Uint64(id[:])
		func() {
			idsLock.Lock()
			defer idsLock.Unlock()
			ids[stamp] = time.Now()
		}()
		if serverVersion < protobufUDPVersion {
			if _, err := conn.Write(buildPingRequestLegacy(stamp)); err != nil {
				return err
			}
		}
		if serverVersion == 0 || serverVersion >= protobufUDPVersion {
			if _, err := conn.Write(buildPingPacketProtobuf(stamp, true)); err != nil {
				return err
			}
		}
		return nil
	}

	if err := buildSendPacket(); err != nil {
		return nil, err
	}

	// sendErr gets the error of a resent packet; the read then ends at once.
	sendErr := make(chan error, 1)
	if interval > 0 {
		end := make(chan struct{})
		defer close(end)
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					if err := buildSendPacket(); err != nil {
						sendErr <- err
						_ = conn.SetReadDeadline(time.Now())
						return
					}
				case <-end:
					return
				}
			}
		}()
	}

	buffer := make([]byte, udpReadBufferSize)
	for {
		n, err := conn.Read(buffer)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			select {
			case err = <-sendErr:
			default:
			}
			return nil, err
		}
		stamp, resp, ok := parsePingReply(buffer[:n])
		if !ok {
			continue
		}
		var sendTime time.Time
		func() {
			idsLock.Lock()
			defer idsLock.Unlock()
			sendTime, ok = ids[stamp]
		}()
		if !ok {
			continue
		}
		resp.Address = conn.RemoteAddr().(*net.UDPAddr)
		resp.Ping = time.Since(sendTime)
		return resp, nil
	}
}

// buildPingRequestLegacy frames a legacy ping that asks for the server's
// details: four zero bytes, where the server puts its version, and the
// timestamp the server sends back unchanged.
func buildPingRequestLegacy(stamp uint64) []byte {
	packet := make([]byte, 12)
	binary.LittleEndian.PutUint64(packet[4:], stamp)
	return packet
}

// parsePingReply reads a server's reply to a ping that asked for its
// details, in either format (UDPDecoder::decodePing with an unknown
// version): a MumbleUDP Ping behind header byte 1, or the 24 bytes of the
// legacy reply.
func parsePingReply(packet []byte) (stamp uint64, resp *PingResponse, ok bool) {
	if len(packet) > 1 && packet[0] == udpProtobufPing {
		var msg MumbleUDP.Ping
		if proto.Unmarshal(packet[1:], &msg) != nil {
			return 0, nil, false
		}
		v2 := msg.GetServerVersionV2()
		return msg.GetTimestamp(), &PingResponse{
			Version:        Version{V2: v2, Version: legacyVersion(v2)},
			ConnectedUsers: int(msg.GetUserCount()),
			MaximumUsers:   int(msg.GetMaxUserCount()),
			MaximumBitrate: int(msg.GetMaxBandwidthPerUser()),
		}, true
	}
	if len(packet) != 24 {
		return 0, nil, false
	}
	return binary.LittleEndian.Uint64(packet[4:]), &PingResponse{
		Version:        Version{Version: binary.BigEndian.Uint32(packet[0:])},
		ConnectedUsers: int(binary.BigEndian.Uint32(packet[12:])),
		MaximumUsers:   int(binary.BigEndian.Uint32(packet[16:])),
		MaximumBitrate: int(binary.BigEndian.Uint32(packet[20:])),
	}, true
}
