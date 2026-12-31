package connection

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
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// The tests in this file run the real window and controller against Mumble
// servers in the test process that behave like murmur: they announce the
// own user unmuted before ServerSync, then apply and confirm the client's
// UserState messages. The microphone is the synthetic one; continuous
// transmission sends it the moment voice is allowed.

const (
	murmurAuthenticate = 2
	murmurUDPTunnel    = 1
	murmurPing         = 3
	murmurUserState    = 9
	murmurBanList      = 10
	murmurSession      = 1
)

// murmur is one test server; each accepted connection is a murmurConn.
type murmur struct {
	t     *testing.T
	ln    net.Listener
	chain []*x509.Certificate
	conns chan *murmurConn

	mu     sync.Mutex
	script []connMode // how the next connections go; then normal
}

// connMode is how the test server treats one connection.
type connMode struct {
	// closeAtAccept closes the connection before the TLS handshake (a
	// server that is still starting); closeAfterAuth after the client's
	// Authenticate, before ServerSync.
	closeAtAccept, closeAfterAuth bool
	// silent accepts the connection and never answers; late answers
	// after this delay.
	silent bool
	late   time.Duration
	// reject refuses the login with this type.
	reject *MumbleProto.Reject_RejectType
	// version is the server version announced (0: Mumble 1.5.0).
	version uint32
	// locked is a channel "Locked" below the root whose password (the
	// access token lockToken) is needed to listen in, as with the official
	// client's password rules: without it the server says the channel
	// restricts entering and the client may not, and refuses listening in.
	locked    uint32
	lockToken string
	// below is a channel "Below" in the locked one, closed with it; the
	// server does not say that it restricts entering itself.
	below uint32
	// noAnswer is a channel the server neither lets the user into nor
	// refuses.
	noAnswer uint32
	// startIn is the channel the server puts the user in at the login.
	startIn uint32
	// full is a channel that takes no more users.
	full uint32
	// registered is the name the user is registered under; "" for a user
	// who is not and keeps the name of the login.
	registered string
}

func (m connMode) selfName() string {
	if m.registered != "" {
		return m.registered
	}
	return "Tester"
}

func (m connMode) userID() *uint32 {
	if m.registered != "" {
		return proto.Uint32(5)
	}
	return nil
}

var (
	modeNormal         = connMode{}
	modeCloseAtAccept  = connMode{closeAtAccept: true}
	modeCloseAfterAuth = connMode{closeAfterAuth: true}
	modeSilent         = connMode{silent: true}
	modeLate           = connMode{late: 400 * time.Millisecond}
)

func modeReject(r MumbleProto.Reject_RejectType) connMode { return connMode{reject: r.Enum()} }

// then sets how the next connections go, in order; later ones are normal.
func (m *murmur) then(modes ...connMode) {
	m.mu.Lock()
	m.script = append(m.script, modes...)
	m.mu.Unlock()
}

// first changes how the next connection goes.
func (m *murmur) first(change func(mode *connMode)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(&m.script[0])
}

func (m *murmur) nextMode() connMode {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.script) == 0 {
		return modeNormal
	}
	mode := m.script[0]
	m.script = m.script[1:]
	return mode
}

type murmurConn struct {
	nc   net.Conn
	conn *gumble.Conn
	mode connMode

	mu       sync.Mutex
	password string // the password sent with it
	username string // the username sent with it
	synced   bool   // ServerSync sent
	selfMute bool   // the own user as the server sees it
	selfDeaf bool
	reported []*MumbleProto.UserState // the client's own UserState messages
	voice    int                      // voice packets received
	closed   bool
	tokens   []string   // the access tokens the client gave last
	login    []string   // those it logged in with
	tokenLog [][]string // every list of access tokens the client gave
	joined   uint32     // the channel the client last moved into
	refused  int        // how often it was refused joining the locked channel
	stopped  []uint32   // the channels the client stopped listening to
	started  []uint32   // the channels the client asked to listen in on
	volumes  []listenVolumeSent
	kinds    []uint16 // the messages since the login, without pings and voice

	bans []*MumbleProto.BanList_BanEntry // the server's ban list
}

// listenVolumeSent is a listening volume the client sent.
type listenVolumeSent struct {
	channel uint32
	volume  float32
}

func (c *murmurConn) state() (selfMute, selfDeaf bool, voice int, closed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.selfMute, c.selfDeaf, c.voice, c.closed
}

func startMurmur(t *testing.T) *murmur {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	})
	if err != nil {
		t.Fatal(err)
	}
	m := &murmur{t: t, ln: ln, chain: []*x509.Certificate{cert}, conns: make(chan *murmurConn, 64)}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			c := &murmurConn{nc: nc, conn: gumble.NewConn(nc), mode: m.nextMode()}
			t.Cleanup(func() { _ = nc.Close() })
			m.conns <- c
			switch {
			case c.mode.closeAtAccept:
				_ = nc.(*tls.Conn).NetConn().Close()
				c.mu.Lock()
				c.closed = true
				c.mu.Unlock()
			case c.mode.silent:
			default:
				go c.serve()
			}
		}
	}()
	return m
}

func (m *murmur) addr() string { return m.ln.Addr().String() }

// next waits for the next client connection.
func (m *murmur) next(t *testing.T) *murmurConn {
	t.Helper()
	select {
	case c := <-m.conns:
		return c
	case <-time.After(15 * time.Second):
		t.Fatal("the client did not connect")
		return nil
	}
}

// serve answers like murmur: the authentication with the channel, the own
// user (not muted) and ServerSync; then every UserState of the client is
// applied with murmur's rules (deafened implies muted, unmuted implies not
// deafened) and confirmed.
func (c *murmurConn) serve() {
	defer func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
	}()
	time.Sleep(c.mode.late)
	for {
		typ, body, err := c.conn.ReadPacket()
		if err != nil {
			return
		}
		if typ == murmurAuthenticate {
			var auth MumbleProto.Authenticate
			_ = proto.Unmarshal(body, &auth)
			c.mu.Lock()
			c.password = auth.GetPassword()
			c.username = auth.GetUsername()
			c.tokens = auth.GetTokens()
			c.login = c.tokens
			c.mu.Unlock()
			break
		}
	}
	switch {
	case c.mode.closeAfterAuth:
		_ = c.nc.Close()
		return
	case c.mode.reject != nil:
		_ = c.conn.WriteProto(&MumbleProto.Reject{Type: c.mode.reject, Reason: proto.String("refused by the test server")})
		_ = c.nc.Close()
		return
	}
	version := c.mode.version
	if version == 0 {
		version = 1<<16 | 5<<8
	}
	hello := []proto.Message{
		&MumbleProto.Version{VersionV1: proto.Uint32(version)},
		&MumbleProto.CodecVersion{Alpha: proto.Int32(0), Beta: proto.Int32(0), PreferAlpha: proto.Bool(true), Opus: proto.Bool(true)},
		&MumbleProto.ChannelState{ChannelId: proto.Uint32(0), Name: proto.String("Root")},
	}
	if l := c.mode.locked; l != 0 {
		hello = append(hello, &MumbleProto.ChannelState{
			ChannelId: proto.Uint32(l), Parent: proto.Uint32(0), Name: proto.String("Locked"),
			IsEnterRestricted: proto.Bool(true), CanEnter: proto.Bool(slices.Contains(c.login, c.mode.lockToken)),
		})
		if b := c.mode.below; b != 0 {
			hello = append(hello, &MumbleProto.ChannelState{
				ChannelId: proto.Uint32(b), Parent: proto.Uint32(l), Name: proto.String("Below"),
				IsEnterRestricted: proto.Bool(false), CanEnter: proto.Bool(false),
			})
		}
	}
	hello = append(hello,
		&MumbleProto.UserState{
			Session: proto.Uint32(murmurSession), Name: proto.String(c.mode.selfName()), ChannelId: proto.Uint32(c.mode.startIn), UserId: c.mode.userID(),
			SelfMute: proto.Bool(false), SelfDeaf: proto.Bool(false),
		},
		&MumbleProto.ServerSync{Session: proto.Uint32(murmurSession), MaxBandwidth: proto.Uint32(558000), WelcomeText: proto.String("")})
	for _, m := range hello {
		if err := c.conn.WriteProto(m); err != nil {
			return
		}
	}
	c.mu.Lock()
	c.synced = true
	c.mu.Unlock()
	for {
		typ, body, err := c.conn.ReadPacket()
		if err != nil {
			return
		}
		if typ != murmurUDPTunnel && typ != murmurPing {
			c.mu.Lock()
			c.kinds = append(c.kinds, typ)
			c.mu.Unlock()
		}
		switch typ {
		case murmurBanList:
			var list MumbleProto.BanList
			if proto.Unmarshal(body, &list) != nil {
				continue
			}
			c.mu.Lock()
			if !list.GetQuery() {
				c.bans = list.Bans
			}
			reply := &MumbleProto.BanList{Bans: c.bans}
			c.mu.Unlock()
			if list.GetQuery() {
				_ = c.conn.WriteProto(reply)
			}
		case murmurAuthenticate: // access tokens changed
			var auth MumbleProto.Authenticate
			if proto.Unmarshal(body, &auth) != nil {
				continue
			}
			c.mu.Lock()
			c.tokens = auth.GetTokens()
			c.tokenLog = append(c.tokenLog, c.tokens)
			can := c.mode.locked != 0 && slices.Contains(c.tokens, c.mode.lockToken)
			c.mu.Unlock()
			if c.mode.locked != 0 {
				if err := c.conn.WriteProto(&MumbleProto.ChannelState{ChannelId: proto.Uint32(c.mode.locked), CanEnter: proto.Bool(can)}); err != nil {
					return
				}
			}
		case murmurUDPTunnel:
			c.mu.Lock()
			c.voice++
			c.mu.Unlock()
		case murmurUserState:
			var st MumbleProto.UserState
			if proto.Unmarshal(body, &st) != nil || (st.Session != nil && st.GetSession() != murmurSession) {
				continue
			}
			if len(st.ListeningChannelAdd) > 0 {
				c.mu.Lock()
				c.started = append(c.started, st.ListeningChannelAdd...)
				closed := func(id uint32) bool { return id != 0 && (id == c.mode.locked || id == c.mode.below) }
				refused := slices.ContainsFunc(st.ListeningChannelAdd, closed) && !slices.Contains(c.tokens, c.mode.lockToken)
				c.mu.Unlock()
				if refused {
					if err := c.conn.WriteProto(&MumbleProto.PermissionDenied{
						Type: MumbleProto.PermissionDenied_Permission.Enum(), Permission: proto.Uint32(uint32(gumble.PermissionListen)),
						ChannelId: proto.Uint32(st.ListeningChannelAdd[0]), Session: proto.Uint32(murmurSession),
					}); err != nil {
						return
					}
					continue
				}
				if err := c.conn.WriteProto(&MumbleProto.UserState{
					Session: proto.Uint32(murmurSession), ListeningChannelAdd: st.ListeningChannelAdd,
				}); err != nil {
					return
				}
			}
			// Servers since 1.5 keep the volume and report it back to the
			// user; older ones do not know the field.
			if len(st.ListeningVolumeAdjustment) > 0 {
				c.mu.Lock()
				for _, a := range st.ListeningVolumeAdjustment {
					c.volumes = append(c.volumes, listenVolumeSent{a.GetListeningChannel(), a.GetVolumeAdjustment()})
				}
				c.mu.Unlock()
				if version >= 1<<16|5<<8 {
					if err := c.conn.WriteProto(&MumbleProto.UserState{
						Session: proto.Uint32(murmurSession), ListeningVolumeAdjustment: st.ListeningVolumeAdjustment,
					}); err != nil {
						return
					}
				}
			}
			if len(st.ListeningChannelRemove) > 0 {
				c.mu.Lock()
				c.stopped = append(c.stopped, st.ListeningChannelRemove...)
				c.mu.Unlock()
				if err := c.conn.WriteProto(&MumbleProto.UserState{
					Session: proto.Uint32(murmurSession), ListeningChannelRemove: st.ListeningChannelRemove,
				}); err != nil {
					return
				}
			}
			// Joining: the locked channel needs its password.
			if st.ChannelId != nil && (c.mode.noAnswer == 0 || st.GetChannelId() != c.mode.noAnswer) {
				to := st.GetChannelId()
				c.mu.Lock()
				refused := c.mode.locked != 0 && to == c.mode.locked && !slices.Contains(c.tokens, c.mode.lockToken)
				if refused {
					c.refused++
				} else {
					c.joined = to
				}
				c.mu.Unlock()
				var answer proto.Message = &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ChannelId: proto.Uint32(to)}
				if refused {
					answer = &MumbleProto.PermissionDenied{
						Type: MumbleProto.PermissionDenied_Permission.Enum(), Permission: proto.Uint32(uint32(gumble.PermissionEnter)),
						ChannelId: proto.Uint32(to), Session: proto.Uint32(murmurSession),
					}
				} else if c.mode.full != 0 && to == c.mode.full {
					answer = &MumbleProto.PermissionDenied{Type: MumbleProto.PermissionDenied_ChannelFull.Enum()}
				}
				if err := c.conn.WriteProto(answer); err != nil {
					return
				}
			}
			if st.SelfMute == nil && st.SelfDeaf == nil {
				continue
			}
			echo := &MumbleProto.UserState{Session: proto.Uint32(murmurSession), Actor: proto.Uint32(murmurSession)}
			c.mu.Lock()
			// As sent, before murmur's rules change the message.
			c.reported = append(c.reported, proto.Clone(&st).(*MumbleProto.UserState))
			if st.SelfDeaf != nil {
				c.selfDeaf = st.GetSelfDeaf()
				echo.SelfDeaf = proto.Bool(c.selfDeaf)
				if c.selfDeaf {
					st.SelfMute = proto.Bool(true)
				}
			}
			if st.SelfMute != nil {
				c.selfMute = st.GetSelfMute()
				echo.SelfMute = proto.Bool(c.selfMute)
				if !c.selfMute {
					c.selfDeaf = false
					echo.SelfDeaf = proto.Bool(false)
				}
			}
			c.mu.Unlock()
			if err := c.conn.WriteProto(echo); err != nil {
				return
			}
		}
	}
}

// send writes m to the client once it is synced.
func (c *murmurConn) send(t *testing.T, m proto.Message) {
	t.Helper()
	waitUntil(t, "the server sync", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.synced })
	if err := c.conn.WriteProto(m); err != nil {
		t.Fatal(err)
	}
}

// refusedJoins is how often the client was refused joining the locked
// channel.
func (c *murmurConn) refusedJoins() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refused
}

// startedListening lists the channels the client asked to listen in on.
func (c *murmurConn) startedListening() []uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]uint32(nil), c.started...)
}

// listenVolumes lists the listening volumes the client sent.
func (c *murmurConn) listenVolumes() []listenVolumeSent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]listenVolumeSent(nil), c.volumes...)
}

// stoppedListening lists the channels the client stopped listening to.
func (c *murmurConn) stoppedListening() []uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]uint32(nil), c.stopped...)
}

// drop ends the connection from the server side, as a server restart or
// a network failure does.
func (c *murmurConn) drop() { _ = c.nc.Close() }

// session is a window and a controller as the application wires them.
type session struct {
	app  *ui.App
	b    *bus.Bus
	st   *settings.Memory
	ctrl *Controller
	mgr  *certs.Manager
}

func newSession(t *testing.T) *session {
	t.Helper()
	return newSessionStored(t, "")
}

// newSessionStored is newSession with the mute and deafen choice stored by
// an earlier run ("" = none).
func newSessionStored(t *testing.T, stored string) *session {
	t.Helper()
	return newSessionWith(t, stored, audiotest.Opener{})
}

// newSessionWith is newSessionStored whose connections open their sound
// devices through devices.
func newSessionWith(t *testing.T, stored string, devices device.Opener) *session {
	t.Helper()
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s := &session{b: bus.New(nil), st: settings.NewMemory(), mgr: mgr}
	s.st.SetTransmissionMode("continuous")
	s.st.SetAutoReconnect(true)
	if stored != "" {
		s.st.SetSelfMuteState(stored)
	}
	ctx, cancel := context.WithCancel(context.Background())
	onMain(func() {
		s.app = ui.NewApp(s.st, s.b, audiotest.Opener{})
		s.app.OnWindowCreated(func(win *ui.Window) {
			s.ctrl = NewController(ctx, win, s.b, s.st, mgr, &memStore{}, devices)
		})
		if err := s.app.Register(context.Background()); err != nil {
			t.Errorf("register: %v", err)
			return
		}
		s.app.Activate()
	})
	if s.ctrl == nil {
		t.Fatal("no window")
	}
	t.Cleanup(func() {
		onMain(func() {
			s.b.Emit(bus.DisconnectRequested{})
		})
		cancel()
		onMain(func() {
			if w := s.app.Window(); w != nil {
				w.Destroy()
			}
		})
		s.b.Close()
	})
	return s
}

// trust pins the server's certificate as an earlier connection would have.
func (s *session) trust(t *testing.T, m *murmur) {
	t.Helper()
	if _, err := s.mgr.VerifyServer(m.addr(), m.chain); err != nil {
		t.Fatal(err)
	}
}

func (s *session) connect(t *testing.T, m *murmur) *murmurConn {
	t.Helper()
	s.trust(t, m)
	onMain(func() { s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Tester"}) })
	return m.next(t)
}

// press clicks the status bar toggle with the given tooltip, the way the
// user does.
func (s *session) press(t *testing.T, tooltip string) {
	t.Helper()
	onMain(func() {
		btn := findToggle(&s.app.Window().Widget, tooltip)
		if btn == nil {
			t.Errorf("no %q button", tooltip)
			return
		}
		btn.Activate()
	})
}

// findToggle returns the first toggle button with the given tooltip below w.
func findToggle(w *gtk.Widget, tooltip string) *gtk.ToggleButton {
	for child := w.FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		base := gtk.BaseWidget(child)
		if b, ok := child.(*gtk.ToggleButton); ok && base.TooltipText() == tooltip && base.IsVisible() {
			return b
		}
		if b := findToggle(base, tooltip); b != nil {
			return b
		}
	}
	return nil
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// choice is the state the user chose before the connection changed.
type choice struct {
	name     string
	button   string // tooltip of the status bar button pressed ("" = none)
	muted    bool
	deafened bool
}

var choices = []choice{
	{"muted", "Mute microphone", true, false},
	{"deafened", "Deafen", true, true},
	{"open", "", false, false},
}

// choose presses the state's button on connection c and waits until the
// server has it.
func (s *session) choose(t *testing.T, c *murmurConn, st choice) {
	t.Helper()
	waitUntil(t, "the first connection to carry voice", func() bool { _, _, v, _ := c.state(); return v > 0 })
	if st.button == "" {
		return
	}
	s.press(t, st.button)
	waitUntil(t, "the server to see the chosen state", func() bool {
		m, d, _, _ := c.state()
		return m == st.muted && d == st.deafened
	})
}

// check verifies the state on a new connection: the server sees it, the
// own user in the window's state shows it, and voice flows only while
// open - a muted or deafened user sends not a single voice packet.
func (s *session) check(t *testing.T, c *murmurConn, st choice) {
	t.Helper()
	waitUntil(t, "the new connection to sync", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.synced
	})
	if !st.muted {
		waitUntil(t, "voice on the new connection", func() bool { _, _, v, _ := c.state(); return v > 0 })
		c.mu.Lock()
		n := len(c.reported)
		c.mu.Unlock()
		if n != 0 {
			t.Errorf("the open client reported its own state %d times", n)
		}
		return
	}
	waitUntil(t, "the server to see the state again", func() bool {
		m, d, _, _ := c.state()
		return m == st.muted && d == st.deafened
	})
	// The state goes with the login in one message, deafened always with
	// muted, as the official client sends it.
	c.mu.Lock()
	first := c.reported[0]
	c.mu.Unlock()
	if first.SelfMute == nil || first.SelfDeaf == nil || first.GetSelfMute() != st.muted || first.GetSelfDeaf() != st.deafened {
		t.Errorf("first own state sent: self_mute %v self_deaf %v (set: %v %v), want %v %v",
			first.GetSelfMute(), first.GetSelfDeaf(), first.SelfMute != nil, first.SelfDeaf != nil, st.muted, st.deafened)
	}
	waitUntil(t, "the window to show the own user's state", func() bool {
		u, ok := s.b.State().Users[murmurSession]
		return ok && s.b.State().SelfSession == murmurSession &&
			u.SelfMuted == st.muted && u.SelfDeafened == st.deafened
	})
	// An open client's first packet comes 22–34 ms after this point (also
	// in the CI container); continuous transmission would send ~12 packets.
	time.Sleep(250 * time.Millisecond)
	m, d, voice, closed := c.state()
	if closed {
		t.Fatal("the connection ended")
	}
	if voice != 0 {
		t.Errorf("%d voice packets reached the server", voice)
	}
	if m != st.muted || d != st.deafened {
		t.Errorf("server sees self_mute %v self_deaf %v, want %v %v", m, d, st.muted, st.deafened)
	}
}

// After the connection breaks, the automatic reconnect keeps the state.
func TestGTKSelfStateSurvivesReconnect(t *testing.T) {
	needGTK(t)
	for _, st := range choices {
		t.Run(st.name, func(t *testing.T) {
			s := newSession(t)
			m := startMurmur(t)
			c1 := s.connect(t, m)
			s.choose(t, c1, st)
			c1.drop()
			s.check(t, m.next(t), st)
		})
	}
}

// Leaving the server and connecting again keeps the state.
func TestGTKSelfStateSurvivesLeavingAndConnecting(t *testing.T) {
	needGTK(t)
	for _, st := range choices {
		t.Run(st.name, func(t *testing.T) {
			s := newSession(t)
			m := startMurmur(t)
			c1 := s.connect(t, m)
			s.choose(t, c1, st)
			onMain(func() { s.b.Emit(bus.DisconnectRequested{}) })
			waitUntil(t, "the server to see the client leave", func() bool { _, _, _, closed := c1.state(); return closed })
			s.check(t, s.connect(t, m), st)
		})
	}
}

// Switching to another server keeps the state.
func TestGTKSelfStateSurvivesServerSwitch(t *testing.T) {
	needGTK(t)
	for _, st := range choices {
		t.Run(st.name, func(t *testing.T) {
			s := newSession(t)
			c1 := s.connect(t, startMurmur(t))
			s.choose(t, c1, st)
			s.check(t, s.connect(t, startMurmur(t)), st)
		})
	}
}

// The choice stored by the last run goes with the login of the very first
// connection, made right after the start without touching a button.
func TestGTKSelfStateFromLastRun(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		stored string
		want   choice
	}{
		{"muted", choice{name: "muted", muted: true}},
		{"deafened", choice{name: "deafened", muted: true, deafened: true}},
		{"muted-deafened", choice{name: "muted-deafened", muted: true, deafened: true}},
		{"unmuted", choice{name: "open"}},
	} {
		t.Run(tc.stored, func(t *testing.T) {
			s := newSessionStored(t, tc.stored)
			s.check(t, s.connect(t, startMurmur(t)), tc.want)
		})
	}
}
