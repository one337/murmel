// Tests for the native UDP voice transport (udp.go). TestUDPCryptResync
// and TestUDPFallback keep the production timing constants (1 s ping
// cadence, 3 s handshake window, 5 s good window), so they check recovery
// after a resync and fallback within 5 s of a blackholed socket.
package gumble

import (
	"bytes"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/one337/murmel/internal/protocol/crypt"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleUDP"
	"github.com/one337/murmel/internal/protocol/gumble/varint"
	"google.golang.org/protobuf/proto"
)

// fakeMurmurUDP is a loopback stand-in for Murmur's UDP endpoint. It owns
// the server-side CryptState (encrypts with server_nonce, decrypts with
// client_nonce — the mirror of cryptSetupMaterial's client installation)
// and, while replyPings is set, echoes every decryptable ping so the
// client transport activates. Decrypted Opus datagrams are published on
// voice for byte-identity checks.
type fakeMurmurUDP struct {
	t    *testing.T
	conn net.PacketConn
	cs   *crypt.CryptState

	replyPings atomic.Bool
	// skipEvery, when set, leaves every ping whose number it divides
	// unanswered.
	skipEvery atomic.Int32
	voice     chan []byte

	// pings counts the client's pings by format.
	legacyPings, protobufPings atomic.Int32

	lastAddr  atomic.Value // net.Addr of the client's connected socket
	closeOnce sync.Once
}

// newFakeMurmurUDP binds the endpoint and installs the given key material
// (the same triple the client receives via CryptSetup).
func newFakeMurmurUDP(t *testing.T, key, clientNonce, serverNonce []byte) *fakeMurmurUDP {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake murmur udp: %v", err)
	}
	f := &fakeMurmurUDP{
		t:     t,
		conn:  conn,
		cs:    crypt.New(),
		voice: make(chan []byte, 16),
	}
	if !f.cs.SetKey(key, serverNonce, clientNonce) {
		t.Fatal("fake server SetKey failed")
	}
	t.Cleanup(func() { f.closeOnce.Do(func() { conn.Close() }) })
	go f.loop()
	return f
}

func (f *fakeMurmurUDP) addr() string { return f.conn.LocalAddr().String() }

func (f *fakeMurmurUDP) loop() {
	buffer := make([]byte, udpReadBufferSize)
	for {
		n, from, err := f.conn.ReadFrom(buffer)
		if err != nil {
			return
		}
		f.lastAddr.Store(from)
		plain, err := f.cs.Decrypt(buffer[:n])
		if err != nil {
			continue
		}
		if len(plain) == 0 {
			continue
		}
		switch plain[0] {
		case udpProtobufPing:
			n := f.protobufPings.Add(1)
			if every := f.skipEvery.Load(); f.replyPings.Load() && (every == 0 || n%every != 0) {
				reply, err := f.cs.Encrypt(plain)
				if err == nil {
					_, _ = f.conn.WriteTo(reply, from)
				}
			}
			continue
		case udpProtobufAudio:
			packet := make([]byte, len(plain))
			copy(packet, plain)
			select {
			case f.voice <- packet:
			default:
			}
			continue
		}
		switch (plain[0] >> 5) & 0x7 {
		case udpMessageTypePing:
			f.legacyPings.Add(1)
			if f.replyPings.Load() {
				reply, err := f.cs.Encrypt(plain)
				if err == nil {
					_, _ = f.conn.WriteTo(reply, from)
				}
			}
		case udpMessageTypeOpus:
			packet := make([]byte, len(plain))
			copy(packet, plain)
			select {
			case f.voice <- packet:
			default:
			}
		}
	}
}

// dialUDP returns a connected UDP socket to the fake server, the same
// shape DialWithDialer produces for the real transport.
func (f *fakeMurmurUDP) dialUDP(t *testing.T) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("udp", f.addr(), time.Second)
	if err != nil {
		t.Fatalf("dial fake murmur udp: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// sendRaw writes a datagram to the client without encrypting it
// (simulates corruption / a desynchronized server stream).
func (f *fakeMurmurUDP) sendRaw(t *testing.T, payload []byte) {
	t.Helper()
	if _, err := f.conn.WriteTo(payload, f.clientAddr(t)); err != nil {
		t.Fatalf("fake server raw write: %v", err)
	}
}

// sendEncrypted encrypts payload with the server state and sends it to
// the client's connected socket address.
func (f *fakeMurmurUDP) sendEncrypted(t *testing.T, payload []byte) {
	t.Helper()
	datagram, err := f.cs.Encrypt(payload)
	if err != nil {
		t.Fatalf("fake server encrypt: %v", err)
	}
	if _, err := f.conn.WriteTo(datagram, f.clientAddr(t)); err != nil {
		t.Fatalf("fake server write: %v", err)
	}
}

// clientAddr waits for the client's first datagram (the transport pings
// immediately after cryptReady, so this is prompt) and returns its source
// address.
func (f *fakeMurmurUDP) clientAddr(t *testing.T) net.Addr {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a := f.lastAddr.Load(); a != nil {
			return a.(net.Addr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for the client's first datagram")
	return nil
}

// udpVoiceClient is framingConn plus a UDP transport wired to a fake
// Murmur endpoint, with key material installed the way the server would
// (which also starts the transport: handleCryptSetup → cryptReady).
func udpVoiceClient(t *testing.T, replyPings bool) (*Client, <-chan rawPacket, *fakeMurmurUDP) {
	t.Helper()
	return udpVoiceClientAt(t, replyPings, ServerVersion{})
}

// udpVoiceClientAt is udpVoiceClient for a server that announced version
// (the zero value: no Version message yet).
func udpVoiceClientAt(t *testing.T, replyPings bool, version ServerVersion) (*Client, <-chan rawPacket, *fakeMurmurUDP) {
	t.Helper()
	client, packets := framingConn(t)
	client.serverVersion.Store(version)
	key, clientNonce, serverNonce, _ := cryptSetupMaterial(t)
	fake := newFakeMurmurUDP(t, key, clientNonce, serverNonce)
	fake.replyPings.Store(replyPings)
	client.udpVoice = newUDPTransport(client, fake.dialUDP(t))
	t.Cleanup(client.udpVoice.close)
	if err := deliverCryptSetup(t, client, &MumbleProto.CryptSetup{
		Key:         key,
		ClientNonce: clientNonce,
		ServerNonce: serverNonce,
	}); err != nil {
		t.Fatalf("initial CryptSetup: %v", err)
	}
	return client, packets, fake
}

// udpVoiceClientFast is udpVoiceClientAt with a ping every 40 ms, a
// handshake window of 400 ms and a good window of 200 ms, for tests that
// fall back.
func udpVoiceClientFast(t *testing.T, replyPings bool, version ServerVersion) (*Client, <-chan rawPacket, *fakeMurmurUDP) {
	t.Helper()
	client, packets := framingConn(t)
	client.serverVersion.Store(version)
	key, clientNonce, serverNonce, _ := cryptSetupMaterial(t)
	fake := newFakeMurmurUDP(t, key, clientNonce, serverNonce)
	fake.replyPings.Store(replyPings)
	tr := newUDPTransport(client, fake.dialUDP(t))
	tr.pingEvery, tr.readDeadline = 40*time.Millisecond, 20*time.Millisecond
	tr.handshakeWindow, tr.goodWindow = 400*time.Millisecond, 200*time.Millisecond
	client.udpVoice = tr
	t.Cleanup(tr.close)
	if err := deliverCryptSetup(t, client, &MumbleProto.CryptSetup{
		Key:         key,
		ClientNonce: clientNonce,
		ServerNonce: serverNonce,
	}); err != nil {
		t.Fatalf("initial CryptSetup: %v", err)
	}
	return client, packets, fake
}

// readTunnelPing reads the packet by which the client has the server send
// voice through the TCP connection: a UDPTunnel with a ping, which no one
// else on the server notices.
func readTunnelPing(t *testing.T, client *Client, wire <-chan rawPacket) {
	t.Helper()
	typ, body := readPacket(t, wire)
	voice, ping := datagramKind(body, client.protobufUDP())
	// The server ignores a UDPTunnel of less than two bytes (Server.cpp).
	if typ != 1 || voice || !ping || len(body) < 2 {
		t.Fatalf("after the fallback packet %d % x, want a UDPTunnel with a ping", typ, body)
	}
}

func waitTransport(t *testing.T, client *Client, want string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if client.VoiceTransport() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("voice transport still %q after %v, want %q", client.VoiceTransport(), within, want)
}

// waitPingsReceived blocks until the transport counted want pings.
func waitPingsReceived(t *testing.T, client *Client, want uint32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if client.UDPVoiceStats().PingsReceived == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("PingsReceived = %d, want %d", client.UDPVoiceStats().PingsReceived, want)
}

// TestUDPPingPacketCodec pins the connectivity ping format both ways:
// header byte 0x20 (type 1 << 5) plus the varint timestamp, exact
// roundtrip for timestamps across the varint ranges, and rejection of
// everything that is not a well-formed ping (wrong type, truncated
// varint, trailing bytes).
func TestUDPPingPacketCodec(t *testing.T) {
	if got := buildPingPacket(0); !bytes.Equal(got, []byte{0x20, 0x00}) {
		t.Fatalf("buildPingPacket(0) = % x, want 20 00", got)
	}

	for _, ts := range []uint64{0, 1, 0x7F, 0x80, 0x3FFF, 0x4000, 1 << 32, 1 << 47, 1 << 55} {
		packet := buildPingPacket(ts)
		if packet[0] != 0x20 {
			t.Fatalf("timestamp %d: header byte = %#x, want 0x20", ts, packet[0])
		}
		got, ok := parsePingPacket(packet)
		if !ok {
			t.Fatalf("timestamp %d: parse rejected its own encoding % x", ts, packet)
		}
		if uint64(got) != ts {
			t.Fatalf("timestamp %d: roundtrip = %d", ts, got)
		}
	}

	for name, packet := range map[string][]byte{
		"empty":          {},
		"header only":    {0x20},
		"voice type":     {0x80, 0x2A},
		"truncated":      {0x20, 0x80},       // varint continuation cut off
		"trailing bytes": {0x20, 0x2A, 0x00}, // varint ends early
	} {
		if _, ok := parsePingPacket(packet); ok {
			t.Fatalf("%s: parse accepted malformed ping % x", name, packet)
		}
	}
}

// TestUDPCryptResync drives the corruption→resync→recovery cycle over a
// real loopback UDP pair with production timing: after activation, eight
// undecryptable datagrams (crypt.ResyncThreshold consecutive failures)
// make the transport request a nonce resync via an empty CryptSetup on
// the TCP control channel; the server's {server_nonce} answer realigns
// the decrypt stream and the very next server packet decrypts again —
// the plan's "stream recovers in ≤ 2 packets after resync".
func TestUDPCryptResync(t *testing.T) {
	client, wire, fake := udpVoiceClient(t, true)
	waitTransport(t, client, "udp", 2*time.Second)
	pingsAfterActivation := client.UDPVoiceStats().PingsReceived

	// The server goes silent (no more ping replies) and its stream turns
	// to garbage from the client's perspective: every datagram fails to
	// decrypt. ResyncThreshold failures arm the resync trigger.
	fake.replyPings.Store(false)
	garbage := bytes.Repeat([]byte{0xEE}, 32)
	for i := 0; i < crypt.ResyncThreshold; i++ {
		fake.sendRaw(t, garbage)
	}

	// The transport must ask for new key material: an entirely empty
	// CryptSetup on the control channel.
	pType, body := readPacket(t, wire)
	if pType != 15 {
		t.Fatalf("resync request message type = %d, want 15 (CryptSetup)", pType)
	}
	var request MumbleProto.CryptSetup
	if err := proto.Unmarshal(body, &request); err != nil {
		t.Fatalf("unmarshal resync request: %v", err)
	}
	if request.Key != nil || request.ClientNonce != nil || request.ServerNonce != nil {
		t.Fatalf("resync request not empty: %s", request.String())
	}

	// The server answers with its current encrypt IV.
	if err := deliverCryptSetup(t, client, &MumbleProto.CryptSetup{
		ServerNonce: fake.cs.EncryptIV(),
	}); err != nil {
		t.Fatalf("resync answer CryptSetup: %v", err)
	}

	// First server packet after the resync must decrypt (recovery within
	// one packet); a second one keeps the stream aligned.
	fake.sendEncrypted(t, buildPingPacket(uint64(time.Now().UnixNano())))
	waitPingsReceived(t, client, pingsAfterActivation+1)
	afterRecovery := client.UDPVoiceStats().PingsReceived

	s := client.UDPVoiceStats()
	if s.ResyncsRequested != 1 {
		t.Fatalf("ResyncsRequested = %d, want 1", s.ResyncsRequested)
	}
	if s.DecryptFailed < uint32(crypt.ResyncThreshold) {
		t.Fatalf("DecryptFailed = %d, want >= %d", s.DecryptFailed, crypt.ResyncThreshold)
	}
	if s.Fallbacks != 0 || client.VoiceTransport() != "udp" {
		t.Fatalf("transport fell back during resync: stats=%+v transport=%q", s, client.VoiceTransport())
	}

	fake.sendEncrypted(t, buildPingPacket(uint64(time.Now().UnixNano())))
	waitPingsReceived(t, client, afterRecovery+1)
}

// TestUDPFallback blackholes the UDP socket — a bound sink that reads and
// discards, the loopback equivalent of a firewall drop without ICMP — and
// asserts the production-timing contract: no decryptable datagram within
// the 3 s handshake window → fallback (well inside the plan's
// 5 s bound), after which voice packets take the TCP UDPTunnel with the
// exact golden framing bytes.
func TestUDPFallback(t *testing.T) {
	client, wire := framingConn(t)
	key, clientNonce, serverNonce, _ := cryptSetupMaterial(t)

	// The sink: bound (so no port-unreachable ICMP surfaces as a hard
	// read error) but it never answers a single datagram.
	sink, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen sink: %v", err)
	}
	t.Cleanup(func() { sink.Close() })
	go func() {
		buffer := make([]byte, udpReadBufferSize)
		for {
			if _, _, err := sink.ReadFrom(buffer); err != nil {
				return
			}
		}
	}()
	blackhole, err := net.DialTimeout("udp", sink.LocalAddr().String(), time.Second)
	if err != nil {
		t.Fatalf("dial sink: %v", err)
	}
	t.Cleanup(func() { blackhole.Close() })

	client.udpVoice = newUDPTransport(client, blackhole)
	t.Cleanup(client.udpVoice.close)
	if err := deliverCryptSetup(t, client, &MumbleProto.CryptSetup{
		Key:         key,
		ClientNonce: clientNonce,
		ServerNonce: serverNonce,
	}); err != nil {
		t.Fatalf("initial CryptSetup: %v", err)
	}

	started := time.Now()
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		if client.UDPVoiceStats().Fallbacks == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	elapsed := time.Since(started)
	s := client.UDPVoiceStats()
	if s.Fallbacks != 1 {
		t.Fatalf("no fallback after %v (stats=%+v)", elapsed, s)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("fallback took %v, want < 5 s (handshake window 3 s + 1 s read cadence)", elapsed)
	}
	if s.FallbackAt.IsZero() || client.VoiceTransport() != "tcp" {
		t.Fatalf("fallback state inconsistent: stats=%+v transport=%q", s, client.VoiceTransport())
	}
	readTunnelPing(t, client, wire)

	// Voice continues over the TCP tunnel with the golden framing bytes for
	// (Opus, target 0, seq 7, final, 3-byte payload): header 0x80,
	// varint 7, length 3|0x2000 → 0xA0 0x03, payload.
	frame := []byte{0xAA, 0xBB, 0xCC}
	if err := client.writeAudioPacket(4, 0, 7, true, frame, nil, nil, nil); err != nil {
		t.Fatalf("writeAudioPacket after fallback: %v", err)
	}
	pType, body := readPacket(t, wire)
	if pType != 1 {
		t.Fatalf("post-fallback voice message type = %d, want 1 (UDPTunnel)", pType)
	}
	golden := []byte{0x80, 0x07, 0xA0, 0x03, 0xAA, 0xBB, 0xCC}
	if !bytes.Equal(body, golden) {
		t.Fatalf("TCP tunnel body = % x, want golden % x", body, golden)
	}

	if got := client.UDPVoiceStats().Fallbacks; got != 1 {
		t.Fatalf("Fallbacks = %d after repeated use, want 1", got)
	}
}

// TestUDPVoiceDatagramMatchesTCPTunnel pins the framing contract on the wire:
// while UDP is active, the same writeAudioPacket input produces the exact
// same standalone packet bytes inside the encrypted datagram as the TCP
// UDPTunnel body carries after fallback — one framing function, two
// transports, byte-identical output.
func TestUDPVoiceDatagramMatchesTCPTunnel(t *testing.T) {
	client, wire, fake := udpVoiceClient(t, true)
	waitTransport(t, client, "udp", 2*time.Second)

	frame := []byte{0xAA, 0xBB, 0xCC}
	if err := client.writeAudioPacket(4, 0, 7, true, frame, nil, nil, nil); err != nil {
		t.Fatalf("writeAudioPacket over UDP: %v", err)
	}

	select {
	case plain := <-fake.voice:
		golden := []byte{0x80, 0x07, 0xA0, 0x03, 0xAA, 0xBB, 0xCC}
		if !bytes.Equal(plain, golden) {
			t.Fatalf("UDP datagram plaintext = % x, want golden % x", plain, golden)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the voice datagram on the fake server")
	}

	// Nothing leaked onto the TCP tunnel while UDP was healthy.
	select {
	case p := <-wire:
		t.Fatalf("packet %d unexpectedly took the TCP tunnel while UDP was active", p.pType)
	default:
	}

	if s := client.UDPVoiceStats(); s.VoiceSent != 1 {
		t.Fatalf("VoiceSent = %d, want 1", s.VoiceSent)
	}
}

// parsePingPacket decodes a ping packet produced by buildPingPacket (the
// server echoes the same format). ok is false unless the header byte names
// the ping type and the varint consumes the packet exactly.
func parsePingPacket(packet []byte) (timestamp int64, ok bool) {
	if len(packet) < 2 || (packet[0]>>5)&0x7 != udpMessageTypePing {
		return 0, false
	}
	value, n := varint.Decode(packet[1:])
	if n <= 0 || n != len(packet)-1 {
		return 0, false
	}
	return value, true
}

// TestConnectionEndWaitsForUDPReceive pins the order at the end of a
// connection: a voice datagram the UDP read loop is still handing to the
// client is queued normally, because the audio queue is closed only after
// the loop has ended. Holding the client's state lock keeps the loop inside
// the hand-over while the TCP connection ends.
func TestConnectionEndWaitsForUDPReceive(t *testing.T) {
	client, _, fake := udpVoiceClient(t, false)
	rec := &eventRecorder{}

	client.volatile.Lock()
	locked := true
	defer func() {
		if locked {
			client.volatile.Unlock()
		}
	}()
	client.Config.Listeners.Attach(rec)
	client.Users = Users{42: &User{Session: 42, client: client}}
	client.end = make(chan struct{})
	client.audioQueue = make(chan *audioJob, audioDispatchQueueSize)

	fake.sendEncrypted(t, buildUDPTunnelPacket(42, 0, []byte{0xAA, 0xBB}, nil))
	deadline := time.Now().Add(2 * time.Second)
	for client.UDPVoiceStats().VoiceReceived != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the read loop did not receive the voice datagram")
		}
		time.Sleep(time.Millisecond)
	}

	done := make(chan struct{})
	go func() {
		client.readRoutine()
		close(done)
	}()
	_ = client.Conn.Close()
	select {
	case <-client.end:
	case <-time.After(2 * time.Second):
		t.Fatal("the connection did not end")
	}
	select {
	case <-client.udpVoice.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the UDP transport was not closed")
	}
	// The read loop is still busy, so the connection end must not finish.
	select {
	case <-done:
		t.Fatal("the connection end finished before the UDP read loop")
	case <-time.After(50 * time.Millisecond):
	}
	client.volatile.Unlock()
	locked = false

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the connection end did not finish")
	}
	client.udpVoice.reading.Wait()

	if _, f := rec.seen(); f != 0 {
		t.Errorf("%d fallback events at the connection end, want 0", f)
	}
	if s := client.UDPVoiceStats(); s.Fallbacks != 0 {
		t.Errorf("Fallbacks = %d, want 0", s.Fallbacks)
	}
	jobs := 0
	for range client.audioQueue {
		jobs++
	}
	if jobs != 1 {
		t.Errorf("%d audio jobs queued, want 1", jobs)
	}
}

// With a server since Mumble 1.5 the transport speaks the MumbleUDP
// format: its pings activate it, voice goes out as MumbleUDP audio, voice
// from the server is read from it, and after a fallback the TCP tunnel
// carries the same bytes.
func TestUDPProtobufVoiceAndPing(t *testing.T) {
	client, wire, fake := udpVoiceClientAt(t, true, server16)
	client.Users = Users{42: {Session: 42, client: client}}
	client.audioCodec = getAudioCodec(audioCodecIDOpus)
	client.audioQueue = make(chan *audioJob, 4)
	waitTransport(t, client, "udp", 2*time.Second)
	if n := fake.legacyPings.Load(); n != 0 {
		t.Fatalf("%d legacy pings to a server since 1.5", n)
	}
	if fake.protobufPings.Load() == 0 {
		t.Fatal("no MumbleUDP ping")
	}

	frame := []byte{0xAA, 0xBB, 0xCC}
	want, err := buildVoicePacketProtobuf(0, 7, true, frame, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.writeAudioPacket(4, 0, 7, true, frame, nil, nil, nil); err != nil {
		t.Fatalf("writeAudioPacket over UDP: %v", err)
	}
	select {
	case plain := <-fake.voice:
		if !bytes.Equal(plain, want) {
			t.Fatalf("UDP datagram plaintext = % x, want % x", plain, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the voice datagram on the fake server")
	}

	fake.sendEncrypted(t, protobufVoice(t, &MumbleUDP.Audio{
		Header: &MumbleUDP.Audio_Context{Context: 3}, SenderSession: 42, OpusData: frame, VolumeAdjustment: 0.25,
	}))
	select {
	case job := <-client.audioQueue:
		if job.target != 3 || job.volume != 0.25 || !bytes.Equal(job.payload, frame) {
			t.Fatalf("job %+v", job)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the voice datagram from the server was not queued")
	}

	client.udpVoice.fallback()
	readTunnelPing(t, client, wire)
	if err := client.writeAudioPacket(4, 0, 7, true, frame, nil, nil, nil); err != nil {
		t.Fatalf("writeAudioPacket over TCP: %v", err)
	}
	if typ, body := readPacket(t, wire); typ != 1 || !bytes.Equal(body, want) {
		t.Fatalf("TCP packet %d % x, want UDPTunnel % x", typ, body, want)
	}
}

// Before the server's version is known and with servers before 1.5 the
// transport pings in the legacy format.
func TestUDPLegacyPingStays(t *testing.T) {
	for _, v := range []ServerVersion{{}, server14} {
		client, _, fake := udpVoiceClientAt(t, true, v)
		waitTransport(t, client, "udp", 2*time.Second)
		if fake.legacyPings.Load() == 0 || fake.protobufPings.Load() != 0 {
			t.Fatalf("%+v: %d legacy, %d MumbleUDP pings", v, fake.legacyPings.Load(), fake.protobufPings.Load())
		}
	}
}

// When UDP stops working, or only never reaches the client, the server has
// to be told: it goes on sending voice over UDP, and somebody who does not
// speak would hear nothing anymore.
func TestUDPFallbackTellsServer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version ServerVersion
		worked  bool // UDP worked before
	}{
		{"1.4, failed later", server14, true},
		{"1.6, failed later", server16, true},
		{"1.4, never worked", server14, false},
		{"1.6, never worked", server16, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, wire, fake := udpVoiceClientFast(t, tc.worked, tc.version)
			if tc.worked {
				waitTransport(t, client, "udp", 2*time.Second)
				select {
				case p := <-wire:
					t.Fatalf("packet %d % x over TCP while UDP works", p.pType, p.body)
				case <-time.After(300 * time.Millisecond):
				}
				fake.replyPings.Store(false)
			}
			readTunnelPing(t, client, wire)
			if got := client.VoiceTransport(); got != "tcp" {
				t.Errorf("transport %q, want tcp", got)
			}
		})
	}
}

// Once the server answers pings again, voice returns to UDP, as often as
// UDP comes and goes, and each time it goes the server is told.
func TestUDPReturnsFromTCP(t *testing.T) {
	for _, version := range []ServerVersion{server14, server16} {
		client, wire, fake := udpVoiceClientFast(t, true, version)
		waitTransport(t, client, "udp", 2*time.Second)
		for round := uint32(1); round <= 2; round++ {
			fake.replyPings.Store(false)
			waitTransport(t, client, "tcp", 2*time.Second)
			readTunnelPing(t, client, wire)
			frame := []byte{0xAA, byte(round)}
			if err := client.writeAudioPacket(4, 0, 7, true, frame, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			if typ, body := readPacket(t, wire); typ != 1 || !bytes.Contains(body, frame) {
				t.Fatalf("round %d: packet %d % x over TCP, want the voice", round, typ, body)
			}

			fake.replyPings.Store(true)
			waitTransport(t, client, "udp", 2*time.Second)
			if err := client.writeAudioPacket(4, 0, 9, true, frame, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case body := <-fake.voice:
				if !bytes.Contains(body, frame) {
					t.Fatalf("round %d: % x over UDP, want the voice", round, body)
				}
			case p := <-wire:
				t.Fatalf("round %d: packet %d % x over TCP after the return", round, p.pType, p.body)
			case <-time.After(2 * time.Second):
				t.Fatalf("round %d: no voice over UDP after the return", round)
			}
			if s := client.UDPVoiceStats(); s.Fallbacks != round {
				t.Fatalf("Fallbacks = %d, want %d", s.Fallbacks, round)
			}
		}
	}
}

// A connection that loses every third ping is not good enough to return
// to: the pings have to come back three times in a row.
func TestUDPReturnNeedsPingsInARow(t *testing.T) {
	client, wire, fake := udpVoiceClientFast(t, true, server16)
	waitTransport(t, client, "udp", 2*time.Second)
	fake.replyPings.Store(false)
	waitTransport(t, client, "tcp", 2*time.Second)
	readTunnelPing(t, client, wire)

	fake.skipEvery.Store(3)
	fake.replyPings.Store(true)
	before := client.UDPVoiceStats().PingsReceived
	for deadline := time.Now().Add(5 * time.Second); client.UDPVoiceStats().PingsReceived < before+12; {
		if time.Now().After(deadline) {
			t.Fatal("the pings do not go on")
		}
		if got := client.VoiceTransport(); got != "tcp" {
			t.Fatalf("back on %q although every third ping is lost", got)
		}
		time.Sleep(time.Millisecond)
	}
	fake.skipEvery.Store(0)
	waitTransport(t, client, "udp", 2*time.Second)
}

// A closed port reports an error on the socket instead of silence. Voice
// goes over TCP at once, and returns when the port is open again.
func TestUDPReturnsAfterSocketError(t *testing.T) {
	client, wire, fake := udpVoiceClientFast(t, true, server16)
	waitTransport(t, client, "udp", 2*time.Second)
	addr := fake.addr()
	fake.closeOnce.Do(func() { _ = fake.conn.Close() })
	waitTransport(t, client, "tcp", 2*time.Second)
	readTunnelPing(t, client, wire)

	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		t.Fatalf("open the port again: %v", err)
	}
	again := &fakeMurmurUDP{t: t, conn: conn, cs: fake.cs, voice: make(chan []byte, 16)}
	again.replyPings.Store(true)
	t.Cleanup(func() { _ = conn.Close() })
	go again.loop()
	waitTransport(t, client, "udp", 3*time.Second)
}

// After an error of a moment the pings count from the beginning each time:
// three have to come back, not one more than before.
func TestUDPReturnCountsAnew(t *testing.T) {
	client, wire, _ := udpVoiceClientFast(t, true, server16)
	waitTransport(t, client, "udp", 2*time.Second)
	for round := range 3 {
		client.udpVoice.fallback()
		before := client.UDPVoiceStats().PingsReceived
		readTunnelPing(t, client, wire)
		waitTransport(t, client, "udp", 2*time.Second)
		// One may have been counted between the fallback and the reading.
		if got := client.UDPVoiceStats().PingsReceived - before; got < udpReturnPings-1 {
			t.Errorf("round %d: back after %d pings, want %d", round, got, udpReturnPings)
		}
	}
}
