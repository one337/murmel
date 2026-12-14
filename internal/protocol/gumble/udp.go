// Native UDP voice transport. Every datagram payload is
// OCB2-AES128-encrypted by crypt.CryptState (keys from P7's CryptSetup
// handling) and decrypts to a standalone packet, byte-identical to the
// UDPTunnel body framed for TCP. Its format follows the server's version
// (protobufUDP): with servers since Mumble 1.5 a header byte names the
// MumbleUDP message that follows — audio = 0, ping = 1; with older servers
// the header byte carries the message type in its top three bits — ping =
// 1 (header byte 0x20) or Opus voice = 4 (0x80) (MumbleProtocol.h
// UDPMessageType, LegacyUDPMessageType; pinned by the framing golden tests).
//
// Lifecycle: UDP is the primary voice path. Once a full CryptSetup installs
// key material, the transport probes with encrypted pings; the first
// successfully decrypted datagram activates it and outgoing voice routes
// here instead of the TCP tunnel. If no decryptable packet arrives within
// udpHandshakeWindow of start — or within udpGoodWindow while active (the
// official client disconnects there; we degrade instead) — voice falls back
// to the TCP UDPTunnel, in both directions: the server is told
// (requestTunnel). The pings go on, and once udpReturnPings of them in a row
// came back, outgoing voice takes UDP again; the server follows with the
// first voice packet it gets there. Persistent decrypt failures trigger the
// CryptSetup resync exchange implemented in cryptsetup.go.
package gumble

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/one337/murmel/internal/protocol/crypt"
	"github.com/one337/murmel/internal/protocol/gumble/varint"
)

// Legacy UDP message types (header byte >> 5).
const (
	udpMessageTypePing = 1
	udpMessageTypeOpus = 4
)

// Transport timing, mirroring the official client (ServerHandler.cpp): a
// ~1 s encrypted ping cadence, and trouble after 5 s without a decryptable
// packet. The 3 s handshake window keeps the worst-case fallback inside the
// plan's 5 s bound.
const (
	udpPingInterval    = 1 * time.Second
	udpHandshakeWindow = 3 * time.Second
	udpGoodWindow      = 5 * time.Second
	udpResyncInterval  = 5 * time.Second
)

// udpReturnPings is how many pings in a row must come back, about one a
// second, before voice returns from the TCP tunnel to UDP.
const udpReturnPings = 3

// udpReadBufferSize exceeds Murmur's maximum UDP packet (1024 bytes) plus
// the 4-byte OCB2 header with headroom.
const udpReadBufferSize = 2048

// UDPVoiceStats is a snapshot of the native UDP voice transport counters.
// All fields are zero when UDP voice is disabled; FallbackAt stays zero
// until a fallback to the TCP tunnel happened.
type UDPVoiceStats struct {
	PingsSent        uint32
	PingsReceived    uint32
	VoiceSent        uint32
	VoiceReceived    uint32
	DecryptFailed    uint32
	ResyncsRequested uint32
	Fallbacks        uint32
	FallbackAt       time.Time
	Crypt            crypt.Stats
}

// udpTransport owns the UDP socket of one Client. The socket is a net.Conn
// (a connected UDP socket) so tests can inject mock or blackhole
// transports; packet semantics are preserved because every Write is one
// datagram.
type udpTransport struct {
	client *Client
	conn   net.Conn

	// timing knobs, set from the package defaults
	pingEvery       time.Duration
	handshakeWindow time.Duration
	goodWindow      time.Duration
	resyncEvery     time.Duration

	readDeadline time.Duration

	mu     sync.Mutex
	active bool
	// fellBack: voice goes over TCP while the pings go on. returned counts
	// the pings in a row that came back since, answered is whether the
	// last one sent did.
	fellBack   bool
	returned   int
	answered   bool
	lastGood   time.Time
	lastResync time.Time
	startedAt  time.Time
	stats      UDPVoiceStats
	startOnce  sync.Once
	closed     chan struct{}
	closeOnce  sync.Once
	reading    sync.WaitGroup // the read loop, so close can wait for it
}

func newUDPTransport(client *Client, conn net.Conn) *udpTransport {
	return &udpTransport{
		client:          client,
		conn:            conn,
		pingEvery:       udpPingInterval,
		handshakeWindow: udpHandshakeWindow,
		goodWindow:      udpGoodWindow,
		resyncEvery:     udpResyncInterval,
		readDeadline:    udpPingInterval,
		closed:          make(chan struct{}),
	}
}

// cryptReady starts handshake probing. Called from the TCP read loop (via
// handleCryptSetup) once key material is installed; a re-key does not
// restart anything — the running transport simply encrypts with the new
// state.
func (t *udpTransport) cryptReady() {
	t.startOnce.Do(func() {
		t.locked(func() { t.startedAt = time.Now() })
		go t.pingLoop()
		t.reading.Add(1)
		go func() {
			defer t.reading.Done()
			t.readLoop()
		}()
	})
}

// locked runs f while holding t.mu.
func (t *udpTransport) locked(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f()
}

func (t *udpTransport) isActive() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.active
}

func (t *udpTransport) statsSnapshot() UDPVoiceStats {
	var s UDPVoiceStats
	t.locked(func() { s = t.stats })
	s.Crypt = t.client.cryptStats()
	return s
}

// sendVoicePacket encrypts and sends one framed voice packet over UDP. It
// reports false when the transport did not take the packet — inactive,
// fallen back, or the write just failed — in which case the caller
// must send the packet through the TCP tunnel instead; voice is never
// dropped by transport switching.
func (t *udpTransport) sendVoicePacket(packet []byte) bool {
	var usable bool
	t.locked(func() { usable = t.active && !t.fellBack })
	if !usable {
		return false
	}

	datagram, err := t.client.cryptEncrypt(packet)
	if err != nil {
		return false
	}
	if _, err := t.conn.Write(datagram); err != nil {
		t.fallback()
		return false
	}

	t.locked(func() { t.stats.VoiceSent++ })
	return true
}

func (t *udpTransport) sendPing() {
	t.locked(func() {
		if !t.answered {
			t.returned = 0
		}
		t.answered = false
	})
	datagram, err := t.client.cryptEncrypt(t.client.pingPacket(uint64(time.Now().UnixNano())))
	if err != nil {
		return
	}
	if _, err := t.conn.Write(datagram); err != nil {
		t.fallback()
		return
	}
	t.locked(func() { t.stats.PingsSent++ })
}

func (t *udpTransport) pingLoop() {
	t.sendPing() // first probe leaves before the first tick
	ticker := time.NewTicker(t.pingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-t.closed:
			return
		case <-ticker.C:
			t.sendPing()
		}
	}
}

func (t *udpTransport) readLoop() {
	buffer := make([]byte, udpReadBufferSize)
	for {
		select {
		case <-t.closed:
			return
		default:
		}

		_ = t.conn.SetReadDeadline(time.Now().Add(t.readDeadline))
		n, err := t.conn.Read(buffer)
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				t.checkWindows()
				continue
			}
			if errors.Is(err, net.ErrClosed) {
				t.giveUp()
				return
			}
			// The network reported an error, a closed port for example:
			// voice must continue over TCP. The socket stays usable; the
			// pause keeps a lasting error from spinning here.
			t.fallback()
			select {
			case <-t.closed:
				return
			case <-time.After(t.pingEvery):
			}
			continue
		}
		if n > 0 && !t.receiveDatagram(buffer[:n]) {
			t.client.Config.Listeners.onVoiceFallback(&VoiceFallbackEvent{Client: t.client})
			return
		}
		t.checkWindows()
	}
}

// checkWindows enforces the handshake and liveness bounds. It runs on the
// read loop goroutine only.
func (t *udpTransport) checkWindows() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fellBack {
		return
	}
	now := time.Now()
	if t.active {
		if now.Sub(t.lastGood) > t.goodWindow {
			t.fallbackLocked(now)
		}
		return
	}
	if now.Sub(t.startedAt) > t.handshakeWindow {
		t.fallbackLocked(now)
	}
}

func (t *udpTransport) fallbackLocked(now time.Time) {
	t.fellBack, t.active = true, false
	t.returned, t.answered = 0, false
	t.stats.Fallbacks++
	t.stats.FallbackAt = now
	// Not here: t.mu is held, and a write waits while the TCP connection
	// is held up, too.
	go t.client.requestTunnel()
}

// requestTunnel makes the server send voice through the TCP connection. It
// chooses the way for each client on its own: UDP, until a packet comes
// from that client through the UDPTunnel (Server.cpp, aiUdpFlag; the same
// in 1.4 to 1.6). Without one, somebody who only listens would hear
// nothing after UDP failed. A ping is enough, and unlike voice nobody else
// on the server gets to see or hear it.
func (c *Client) requestTunnel() {
	_ = c.Conn.WritePacket(1, c.pingPacket(uint64(time.Now().UnixNano()))) // fails only on a closed connection
}

func (t *udpTransport) fallback() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fellBack {
		return
	}
	t.fallbackLocked(time.Now())
}

// giveUp falls back for good: no more pings.
func (t *udpTransport) giveUp() {
	select {
	case <-t.closed: // the connection ended
		return
	default:
	}
	t.fallback()
	t.locked(t.shutdown)
}

// close releases the socket and returns once the read loop has ended, so
// no datagram is handed to the client after it.
func (t *udpTransport) close() {
	t.locked(t.shutdown)
	t.reading.Wait()
}

// shutdown releases the socket and signals both loops to exit. Called with
// t.mu held (both loops tolerate that: they never take t.mu while blocked
// in Read/Write, and Close only needs to wake them).
func (t *udpTransport) shutdown() {
	t.closeOnce.Do(func() {
		close(t.closed)
		_ = t.conn.Close()
	})
}

func (t *udpTransport) handleDatagram(datagram []byte) {
	plain, err := t.client.cryptDecrypt(datagram)
	if err != nil {
		t.locked(func() { t.stats.DecryptFailed++ })
		if t.client.cryptResyncNeeded() {
			t.requestResync()
		}
		return
	}
	if len(plain) == 0 {
		return
	}

	voice, ping := datagramKind(plain, t.client.protobufUDP())
	t.locked(func() {
		t.lastGood = time.Now()
		if ping {
			t.stats.PingsReceived++
			t.answered = true
			if t.fellBack {
				t.returned++
				t.fellBack = t.returned < udpReturnPings
			}
		}
		t.active = !t.fellBack
		if voice {
			t.stats.VoiceReceived++
		}
	})

	if voice {
		// Same standalone bytes as a UDPTunnel body (framing contract).
		_ = t.client.handleVoicePacket(plain)
	}
}

// requestResync asks the server for a nonce resync after persistent decrypt
// failures. Rate-limited to one request per resyncEvery, on top of the
// failure-count limit inside crypt.CryptState (official client: at most one
// request per 5 s).
func (t *udpTransport) requestResync() {
	due := false
	t.locked(func() {
		now := time.Now()
		if now.Sub(t.lastResync) < t.resyncEvery {
			return
		}
		due = true
		t.lastResync = now
		t.stats.ResyncsRequested++
	})
	if !due {
		return
	}

	t.client.requestCryptResync()
}

// buildPingPacket frames a connectivity ping: header byte (ping << 5)
// followed by the varint timestamp, as UDPPingEncoder::encodePingPacket_legacy
// and the official client's ServerHandler do.
func buildPingPacket(timestamp uint64) []byte {
	packet := make([]byte, 0, 1+varint.MaxVarintLen)
	packet = append(packet, udpMessageTypePing<<5)
	var v [varint.MaxVarintLen]byte
	n := varint.Encode(v[:], int64(timestamp))
	return append(packet, v[:n]...)
}
