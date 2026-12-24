package gumble

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"google.golang.org/protobuf/proto"
)

// State is the current state of the client's connection to the server.
type State int

const (
	// StateDisconnected means the client is no longer connected to the server.
	StateDisconnected State = iota

	// StateConnected means the client is connected to the server and is
	// syncing initial information. This is an internal state that will
	// never be returned by Client.State().
	StateConnected

	// StateSynced means the client is connected to a server and has been sent
	// the server state.
	StateSynced
)

// ClientVersion is the protocol version that Client announces in the
// legacy format (version_v1), ClientVersionV2 the same version in the
// format of Mumble 1.5 (version_v2).
//
// Murmel patch: 1.5.0 instead of upstream's 1.3.0. Servers since 1.5 send
// voice and UDP pings in the protobuf format (MumbleUDP) to clients that
// announce 1.5 or newer; the client speaks it with them and keeps the
// legacy format with older servers.
const (
	ClientVersion   = 1<<16 | 5<<8 // 1.5.0
	ClientVersionV2 = 1<<48 | 5<<32
)

// Client is the type used to create a connection to a server.
type Client struct {
	// Serial numbers the connection; it is never given again.
	Serial uint64
	// The User associated with the client.
	Self *User
	// The client's configuration.
	Config *Config
	// The underlying Conn to the server.
	Conn *Conn

	// The users currently connected to the server.
	Users Users
	// The connected server's channels.
	Channels    Channels
	permissions map[uint32]*Permission
	tmpACL      *ACL

	// Ping stats
	tcpPacketsReceived atomic.Uint32
	tcpPingTimes       [12]float32
	tcpPingAvg         atomic.Uint32
	tcpPingVar         atomic.Uint32

	// A collection containing the server's context actions.
	ContextActions ContextActions

	// The audio encoder used when sending audio to the server.
	AudioEncoder AudioEncoder
	audioCodec   AudioCodec
	// audioQueue feeds the per-connection audio decode goroutine
	// (audioDispatchRoutine); audioDropped counts voice packets dropped
	// because the queue was full.
	audioQueue   chan *audioJob
	audioDropped atomic.Uint32
	// serverDataFault is set when a message or voice data from the server
	// could not be handled; the connection then ends with
	// DisconnectServerData (ErrServerData before the sync).
	serverDataFault atomic.Bool
	// To whom transmitted audio will be sent. The VoiceTarget must have already
	// been sent to the server for targeting to work correctly. Setting to nil
	// will disable voice targeting (i.e. switch back to regular speaking).
	VoiceTarget *VoiceTarget

	state uint32
	crypt lockedCrypt

	// udpVoice is the native UDP voice transport, created once by
	// DialWithDialer when Config.UDPVoice is set (nil otherwise - voice
	// always takes the TCP tunnel). It starts its handshake once key
	// material arrives via CryptSetup.
	udpVoice *udpTransport

	// volatile is held by the client when the internal data structures are being
	// modified.
	volatile rpwMutex

	// connect carries the outcome of the connection attempt to
	// DialWithDialer; finishConnect fills it once.
	connect         chan *RejectError
	connectOnce     sync.Once
	end             chan struct{}
	disconnectEvent DisconnectEvent

	// Murmel patch (P12): server diagnostics.
	serverVersion atomic.Value // ServerVersion
	maxBandwidth  atomic.Int64
	// audioBitrate drives the voice packet byte budget (SetAudioBitrate).
	audioBitrate atomic.Int64
	serverCrypt  struct{ good, late, lost atomic.Uint32 }
}

// Dial is an alias of DialWithDialer(new(net.Dialer), addr, config, nil).
func Dial(addr string, config *Config) (*Client, error) {
	return DialWithDialer(new(net.Dialer), addr, config, nil)
}

// DialWithDialer connects to the Mumble server at the given address.
//
// The function returns after the connection has been established, the initial
// server information has been synced, and the OnConnect handlers have been
// called.
//
// nil and an error is returned if server synchronization does not complete by
// min(time.Now() + dialer.Timeout, dialer.Deadline), or if the server rejects
// the client.
func DialWithDialer(dialer *net.Dialer, addr string, config *Config, tlsConfig *tls.Config) (*Client, error) {
	return DialContext(context.Background(), dialer, addr, config, tlsConfig)
}

// DialContext is DialWithDialer that gives up once ctx ends: while
// connecting, during the TLS handshake, right before authenticating and
// while waiting for the server to sync. A dial given up before it
// authenticated never logs in. ctx has no effect on the returned client.
//
// Murmel patch (see PATCHES.md).
func DialContext(ctx context.Context, dialer *net.Dialer, addr string, config *Config, tlsConfig *tls.Config) (*Client, error) {
	start := time.Now()

	conn, err := (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	client := newClient(conn, config)

	if config.UDPVoice {
		// To the address that answered, not to addr: a name can lead to
		// several, and the server need not be on all of them. A UDP
		// socket that cannot even be dialed is a permanent fallback:
		// voice keeps flowing through the TCP tunnel.
		if udpConn, err := net.DialTimeout("udp", conn.RemoteAddr().String(), 5*time.Second); err == nil {
			client.udpVoice = newUDPTransport(client, udpConn)
		}
	}

	go client.readRoutine()
	go client.audioDispatchRoutine()

	// Initial packets
	versionPacket := MumbleProto.Version{
		VersionV1: proto.Uint32(ClientVersion),
		VersionV2: proto.Uint64(ClientVersionV2),
		Release:   proto.String("Murmel"),
		Os:        proto.String(runtime.GOOS),
		OsVersion: proto.String(runtime.GOARCH),
	}
	authenticationPacket := MumbleProto.Authenticate{
		Username: &client.Config.Username,
		Password: &client.Config.Password,
		Opus:     proto.Bool(getAudioCodec(audioCodecIDOpus) != nil),
		Tokens:   client.Config.Tokens,
	}
	client.Conn.WriteProto(&versionPacket)
	client.Conn.WriteProto(&authenticationPacket)
	// Murmel patch: a client that joins muted or deafened says so before
	// the server's ServerSync, as the official client does.
	if config.SelfMuted || config.SelfDeafened {
		client.Conn.WriteProto(&MumbleProto.UserState{
			SelfMute: proto.Bool(config.SelfMuted),
			SelfDeaf: proto.Bool(config.SelfDeafened),
		})
	}

	go client.pingRoutine()

	var timeout <-chan time.Time
	{
		var deadline time.Time
		if !dialer.Deadline.IsZero() {
			deadline = dialer.Deadline
		}
		if dialer.Timeout > 0 {
			diff := start.Add(dialer.Timeout)
			if deadline.IsZero() || diff.Before(deadline) {
				deadline = diff
			}
		}
		if !deadline.IsZero() {
			timer := time.NewTimer(deadline.Sub(start))
			defer timer.Stop()
			timeout = timer.C
		}
	}

	return client.awaitSync(ctx, timeout)
}

// awaitSync waits for the outcome of the connection attempt: the server's
// ServerSync (the client is returned) or Reject, the end of ctx, the
// timeout, or the connection closing first.
func (c *Client) awaitSync(ctx context.Context, timeout <-chan time.Time) (*Client, error) {
	select {
	case <-ctx.Done():
		_ = c.Conn.Close()
		return nil, ctx.Err()
	case <-timeout:
		_ = c.Conn.Close()
		return nil, errors.New("gumble: synchronization timeout")
	case <-c.end:
		// Murmel patch: the server closed the connection before ServerSync
		// or Reject; without this case Dial blocked forever. The read
		// loop reports a rejection before it ends, so one that arrived
		// just before the close is ready here too and wins (P51).
		select {
		case reject := <-c.connect:
			if reject != nil {
				_ = c.Conn.Close()
				return nil, reject
			}
		default:
		}
		return nil, c.closedDuringSync()
	case reject := <-c.connect:
		if reject != nil {
			_ = c.Conn.Close()
			return nil, reject
		}
		// A sync on a connection that has already ended is reported as
		// closed, whichever of the two Dial saw first (P51).
		select {
		case <-c.end:
			return nil, c.closedDuringSync()
		default:
			return c, nil
		}
	}
}

// closedDuringSync is the error for a connection that ended before the
// server synced.
func (c *Client) closedDuringSync() error {
	if c.serverDataFault.Load() {
		return ErrServerData
	}
	return errors.New("gumble: connection closed by server during synchronization")
}

// newClient returns a client on an established connection that waits for
// the server to sync.
func newClient(conn net.Conn, config *Config) *Client {
	return &Client{
		Serial:         nextSerial(),
		Conn:           NewConn(conn),
		Config:         config,
		Users:          make(Users),
		Channels:       make(Channels),
		ContextActions: make(ContextActions),

		permissions: make(map[uint32]*Permission),

		state: uint32(StateConnected),

		audioQueue: make(chan *audioJob, audioDispatchQueueSize),

		connect: make(chan *RejectError, 1),
		end:     make(chan struct{}),
	}
}

// State returns the current state of the client.
func (c *Client) State() State {
	return State(atomic.LoadUint32(&c.state))
}

// AudioOutgoing creates a new channel that outgoing audio data can be written
// to. The channel must be closed after the audio stream is completed. Only
// a single channel should be open at any given time (i.e. close the channel
// before opening another).
func (c *Client) AudioOutgoing() chan<- AudioBuffer {
	return c.AudioOutgoingPositional(nil, nil, nil)
}

// writeAudioPacket routes one framed voice packet: over the encrypted UDP
// transport while it is active, otherwise (and after any fallback) through
// the TCP UDPTunnel. Both paths carry the same standalone packet bytes, in
// the format the server expects (voicePacket).
func (c *Client) writeAudioPacket(format, target byte, sequence int64, final bool, data []byte, X, Y, Z *float32) error {
	packet, err := c.voicePacket(format, target, sequence, final, data, X, Y, Z)
	if err != nil {
		return err
	}
	if t := c.udpVoice; t != nil && t.sendVoicePacket(packet) {
		return nil
	}
	return c.Conn.WritePacket(1, packet)
}

// VoiceTransport reports the transport outgoing voice packets currently
// take: "udp" once the encrypted UDP handshake succeeded, "tcp" before
// activation and after any fallback.
func (c *Client) VoiceTransport() string {
	if t := c.udpVoice; t != nil && t.isActive() {
		return "udp"
	}
	return "tcp"
}

// UDPVoiceStats returns a snapshot of the native UDP voice transport
// counters (zero-valued when UDP voice is not enabled).
func (c *Client) UDPVoiceStats() UDPVoiceStats {
	if c.udpVoice == nil {
		return UDPVoiceStats{}
	}
	return c.udpVoice.statsSnapshot()
}

// AudioOutgoingPositional is AudioOutgoing with positional coordinates: the
// X, Y and Z floats (little-endian, meters) are appended to every outgoing
// voice packet when X is non-nil. Coordinates are captured once per stream;
// nil X disables positional audio.
//
// A packet's number is the position of its audio in the stream, counted in
// frames of 10 ms whatever the packet holds, as the official client counts
// (AudioInput.cpp, iFrameCounter): its receivers place a packet by that
// number (AudioOutputSpeech.cpp, addFrameToBuffer).
func (c *Client) AudioOutgoingPositional(X, Y, Z *float32) chan<- AudioBuffer {
	ch := make(chan AudioBuffer)
	go func() {
		var seq int64
		previous := <-ch
		for p := range ch {
			previous.writeAudio(c, seq, false, X, Y, Z)
			seq = (seq + frameCount(previous)) % math.MaxInt32
			previous = p
		}
		if previous != nil {
			previous.writeAudio(c, seq, true, X, Y, Z)
		}
	}()
	return ch
}

// frameCount is the length of a in frames of 10 ms, rounded up.
func frameCount(a AudioBuffer) int64 {
	return int64((len(a) + AudioDefaultFrameSize - 1) / AudioDefaultFrameSize)
}

// pingRoutine sends ping packets to the server at regular intervals.
func (c *Client) pingRoutine() {
	ticker := time.NewTicker(time.Second * 5)
	defer ticker.Stop()

	var timestamp uint64
	var tcpPackets uint32
	var tcpPingAvg float32
	var tcpPingVar float32
	packet := MumbleProto.Ping{
		Timestamp:  &timestamp,
		TcpPackets: &tcpPackets,
		TcpPingAvg: &tcpPingAvg,
		TcpPingVar: &tcpPingVar,
	}

	t := time.Now()
	for {
		timestamp = uint64(t.UnixNano())
		tcpPackets = c.tcpPacketsReceived.Load()
		tcpPingAvg = math.Float32frombits(c.tcpPingAvg.Load())
		tcpPingVar = math.Float32frombits(c.tcpPingVar.Load())
		c.Conn.WriteProto(&packet)

		select {
		case <-c.end:
			return
		case t = <-ticker.C:
			// continue to top of loop
		}
	}
}

// readRoutine reads protocol buffer messages from the server.
func (c *Client) readRoutine() {
	c.disconnectEvent = DisconnectEvent{
		Client: c,
		Type:   DisconnectError,
	}

	for {
		pType, data, err := c.Conn.ReadPacket()
		if err != nil {
			break
		}
		if c.tmpACL != nil && pType != queryUsersType {
			c.flushPendingACL()
		}
		if int(pType) < len(handlers) && !c.handleMessage(pType, data) {
			break
		}
	}
	if c.serverDataFault.Load() {
		c.disconnectEvent.Type = DisconnectServerData
		_ = c.Conn.Close()
	}

	wasSynced := c.State() == StateSynced
	atomic.StoreUint32(&c.state, uint32(StateDisconnected))
	close(c.end)
	// The UDP read loop queues audio too: end it before closing the queue.
	if c.udpVoice != nil {
		c.udpVoice.close()
	}
	close(c.audioQueue) // drains and exits the audio dispatch goroutine
	if wasSynced {
		c.Config.Listeners.onDisconnect(&c.disconnectEvent)
	}
}

// RequestUserList requests that the server's registered user list be sent to
// the client.
func (c *Client) RequestUserList() {
	packet := MumbleProto.UserList{}
	c.Conn.WriteProto(&packet)
}

// RequestBanList requests that the server's ban list be sent to the client.
func (c *Client) RequestBanList() {
	packet := MumbleProto.BanList{
		Query: proto.Bool(true),
	}
	c.Conn.WriteProto(&packet)
}

// Disconnect disconnects the client from the server.
func (c *Client) Disconnect() error {
	if c.State() == StateDisconnected {
		return errors.New("gumble: client is already disconnected")
	}
	c.disconnectEvent.Type = DisconnectUser
	_ = c.Conn.Close()
	return nil
}

// Do executes f in a thread-safe manner. It ensures that Client and its
// associated data will not be changed during the lifetime of the function
// call.
func (c *Client) Do(f func()) {
	c.volatile.RLock()
	defer c.volatile.RUnlock()

	f()
}

// Send will send a Message to the server.
func (c *Client) Send(message Message) {
	message.writeMessage(c)
}

// ServerVersion is the version the server announced.
type ServerVersion struct {
	Version   uint32 // legacy encoding: major<<16 | minor<<8 | patch
	V2        uint64 // encoding of Mumble 1.5: major<<48 | minor<<32 | patch<<16; 0 if not sent
	Release   string
	OS        string
	OSVersion string
}

// Full returns the version in the encoding of Mumble 1.5: V2 if the
// server sent it, otherwise Version converted (0 before the server's
// Version message).
func (v ServerVersion) Full() uint64 {
	return fullVersion(v.V2, v.Version)
}

// String prefers the release string, followed by the server's OS.
func (v ServerVersion) String() string {
	ver := v.Release
	if ver == "" {
		major, minor, patch := versionComponents(v.Full())
		ver = fmt.Sprintf("%d.%d.%d", major, minor, patch)
	}
	if v.OS == "" {
		return ver
	}
	return fmt.Sprintf("%s (%s %s)", ver, v.OS, v.OSVersion)
}

// ServerVersion returns the server's announced version (zero before the
// server's Version message arrived).
func (c *Client) ServerVersion() ServerVersion {
	v, _ := c.serverVersion.Load().(ServerVersion)
	return v
}

// MaxBandwidth is the server's per-user bandwidth limit in bit/s from
// ServerSync (0 if the server sent none).
func (c *Client) MaxBandwidth() int { return int(c.maxBandwidth.Load()) }

// ServerCryptStats returns the server's counters for the UDP datagrams it
// received from this client, as reported in its ping replies: decrypted
// (good), out of order (late) and missing (lost).
func (c *Client) ServerCryptStats() (good, late, lost uint32) {
	return c.serverCrypt.good.Load(), c.serverCrypt.late.Load(), c.serverCrypt.lost.Load()
}

// TCPPing returns the average TCP control-channel round-trip time measured
// from the client's ping packets (0 before the first reply).
func (c *Client) TCPPing() time.Duration {
	ms := math.Float32frombits(c.tcpPingAvg.Load())
	return time.Duration(float64(ms) * float64(time.Millisecond))
}
