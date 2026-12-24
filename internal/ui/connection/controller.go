package connection

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/engine"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/clock"
	"github.com/one337/murmel/internal/ui/identities"
	"github.com/one337/murmel/internal/ui/secrets"
)

// Controller manages the gumble connection lifecycle:
//   - shows the connect dialog and wires the per-connection gumble client
//   - handles the TOFU certificate trust dialog on first connect / cert change
//   - shows actionable error dialogs classified by errorClass
//   - auto-reconnects on drop (fixed schedule, settings-gated)
//   - translates bus.ChannelJoinRequested into client.Self.Move(channel)
//
// All GTK work is main-loop-only; dial work happens on a goroutine and
// marshals back through glib.IdleAdd.
type Controller struct {
	win       gtk.Widgetter
	appBus    *bus.Bus
	settings  settings.Settings
	certs     *certs.Manager
	passwords secrets.Passwords
	devices   device.Opener
	appCtx    context.Context

	// switchAlert asks before a search result ends the shown connection
	// (nil when not asking). Main loop only.
	switchAlert *adw.AlertDialog
	// notices tells about search results while the window stays behind;
	// switchOffer is the saved connection the switch offer names (nil
	// while none may be showing), searchWatch the connection whose outcome
	// is told (nil while none), noticeShown whether a notice may be
	// showing. Main loop only.
	notices     searchNotices
	switchOffer *settings.ServerEntry
	searchWatch *searchWatch
	noticeShown bool

	mu      sync.Mutex
	client  *gumble.Client
	connBus *bus.Bus
	stopFwd func()

	// chain is the running automatic reconnect (nil while none runs);
	// wait is its wait for the next attempt (nil while an attempt runs).
	chain    *reconnectPlan
	wait     *reconnectWait
	lastDial *dialParams // saved for auto-reconnect

	// pings are the places for pings of saved servers (see pingSlots).
	pingOnce sync.Once
	pings    pingSlots
	// quick is the start page's list of saved connections (nil until
	// AttachQuickConnections).
	quick *quickList
	// forgetting is the saved connections forgotten in the Server Manager
	// whose password and avatar wait for the end of their Undo toast (see
	// forgetLater); main loop only.
	forgetting []*forgotten
	// removals counts the passwords being removed in the background (see
	// remove); FinishForgetting waits for them.
	removals sync.WaitGroup
	// limit counts the connections to each server (see connLimit).
	limit connLimit
	// dialTimeout and reconnectDelays replace dialTimeout and the
	// reconnect schedule when set (tests).
	dialTimeout     time.Duration
	reconnectDelays []time.Duration

	// channelsMu lets one change of the kept channel passwords finish
	// before the next one reads them.
	channelsMu sync.Mutex
	// refusedPasswords are the kept channel passwords the server did not
	// accept (see noteRefused).
	refusedPasswords map[refusedPassword]bool

	lastJoin   joinAttempt // for the channel password prompt
	lastListen joinAttempt // the same for listening in

	// gen numbers the connection attempts (see attempt); it is read by
	// the dial goroutines, changed only on the main loop under mu.
	gen           atomic.Uint64
	attemptCancel context.CancelFunc // ends the current attempt
	shownGen      uint64             // attempt whose connection the UI shows (main loop)
	// endedEarly is the end of the running attempt's connection that came
	// before the connection was taken over (main loop only).
	endedEarly *earlyEnd

	certPromptOpen bool // the missing-certificate prompt is showing

	voiceEngine *engine.Engine
	// recordAllowed says whether the microphone may be used (a Snap needs
	// its audio-record plug); off the main loop. Tests replace it.
	recordAllowed func() bool
	// micAccessShown: this connection showed how to allow the microphone.
	micAccessShown bool
	voiceCancel    context.CancelFunc
	// info is what reportConnectionInfo told last (nil while there is no
	// connection); connLabel is the label it tells.
	info      *bus.ConnectionInfo
	connLabel string
	// selfMuted and selfDeafened are the status bar toggles, also while
	// not connected: they apply from the first moment of a connection.
	selfMuted, selfDeafened bool

	audio localAudio // remembered local volumes (main loop only)
	// listen is the volume of channels one listens in on (main loop only).
	listen listenVolumes
}

// dialTimeout is how long one connection attempt may take until the server
// has synchronized, as in the official client.
const dialTimeout = 30 * time.Second

// dialParams are the parameters for one dial attempt, saved so a reconnect
// can replay the same call without user interaction.
type dialParams struct {
	addr     string
	username string
	password string
	identity *certs.Identity
	// channelPath is the channel a mumble:// link points to (joined after
	// connecting; nil for a plain connect). Once such a connection dropped
	// it is the one the user was in.
	channelPath []string
	// rememberPassword saves password to the keyring (and the connection
	// to the saved list) once the server accepted it.
	rememberPassword bool
	// dropPassword is the account whose password is removed once
	// rememberPassword stored the new one (hasDropPassword): an edited
	// connection that changed its account.
	dropPassword    secrets.Key
	hasDropPassword bool
	// texture is the avatar image sent after connecting (nil = none).
	texture []byte
	// droppedPassword: this attempt left out the form's password after
	// the server refused a registered name with it (see onDialError).
	droppedPassword bool
	// tokens are the access tokens (channel passwords) of the connection:
	// those kept for the account and those given this session; a reconnect
	// sends them again.
	tokens []string
	// account is where the passwords of the account are kept, saved the
	// channel passwords read from there.
	account secrets.Key
	saved   []secrets.ChannelPassword
	// skipChannels: they are not read at the login; channelsRead: they
	// were, or could not be.
	skipChannels, channelsRead bool
	// refused: the user did not unlock the keyring for this connection, so
	// it does not look into it again (see connPasswords).
	refused bool
	// What changing the connection after a failure starts with
	// (changeConnection): the password when it is not the saved one (nil:
	// it is), the avatar when the user chose it in the form, and whether
	// they connected without saving.
	given        *givenPassword
	avatar       []byte
	avatarChosen bool
	unsaved      bool
}

// givenPassword is a password the user typed for a connection ("": they
// emptied the field), or one a link brought. It stays when the attempt goes
// on without it (see withoutPassword).
type givenPassword struct {
	text  string
	typed bool
}

// joinAttempt is the user's latest channel join (or listen) request.
type joinAttempt struct {
	id uint32
	at time.Time
	// token is the password given for it from the prompt ("" = none), to
	// keep once it is accepted (remember) with a note of the channel
	// keepFor ("" = the one of id); again: the prompt already said that a
	// password was not accepted; kept: asked for again with the passwords
	// kept for the account.
	token    string
	remember bool
	keepFor  string
	again    bool
	kept     bool
}

// avatarStore holds the user's own avatars next to the certificates.
func (c *Controller) avatarStore() *avatarpick.Store {
	return avatarpick.NewStore(filepath.Join(c.certs.DataDir(), "avatars"))
}

// NewController creates a Controller. win is the application window used as
// the parent for modal dialogs. ctx is the application lifetime; cancelling
// it tears the auto-reconnect loop down. pw keeps the saved passwords;
// devices opens the microphone and speakers of a connection.
func NewController(ctx context.Context, win gtk.Widgetter, appBus *bus.Bus, st settings.Settings, m *certs.Manager, pw secrets.Passwords, devices device.Opener) *Controller {
	c := &Controller{
		win:      win,
		appBus:   appBus,
		settings: st,
		certs:    m,
		devices:  devices,
		appCtx:   ctx,

		recordAllowed: device.CaptureAllowed,
	}
	c.passwords = connPasswords{pw, c}
	// The mute and deafen choice from the last run applies from the first
	// connection on, also one started right away (mumble:// link).
	last := settings.ParseSelfMute(st.SelfMuteState())
	c.selfMuted, c.selfDeafened = last.Muted, last.Deafened
	// Channel-join and user actions flow through the app bus.
	bus.SubscribeCtx(ctx, appBus, c.onJoinRequested)
	c.subscribeMicAccess()
	c.subscribeLocalAudio()
	c.subscribeListenVolume()
	bus.SubscribeCtx(ctx, appBus, c.onSelfMuteToggle)
	bus.SubscribeCtx(ctx, appBus, c.onSelfDeafenToggle)
	bus.SubscribeCtx(ctx, appBus, c.onUserMoveRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserMuteRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserUnsuppressRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserDeafenRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserPriorityRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserRegisterRequested)
	bus.SubscribeCtx(ctx, appBus, c.onListeningStartRequested)
	bus.SubscribeCtx(ctx, appBus, c.onListeningStopRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserStatsRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserKickRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserBanRequested)
	bus.SubscribeCtx(ctx, appBus, c.onChannelCreateRequested)
	bus.SubscribeCtx(ctx, appBus, c.onChannelDeleteRequested)
	bus.SubscribeCtx(ctx, appBus, c.onChannelEditRequested)
	bus.SubscribeCtx(ctx, appBus, c.onAccessTokenAdded)
	bus.SubscribeCtx(ctx, appBus, c.onOwnChannels)
	bus.SubscribeCtx(ctx, appBus, c.onPermissionDenied)
	bus.SubscribeCtx(ctx, appBus, c.onDisconnectRequested)
	bus.SubscribeCtx(ctx, appBus, c.searchConnectionEnded)
	bus.SubscribeCtx(ctx, appBus, c.onReconnectNowRequested)
	bus.SubscribeCtx(ctx, appBus, c.onChannelPermissionRequested)
	bus.SubscribeCtx(ctx, appBus, c.onChannelDescriptionRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserTextureRequested)
	bus.SubscribeCtx(ctx, appBus, c.onBanListRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserListRequested)
	bus.SubscribeCtx(ctx, appBus, c.onBanListWriteRequested)
	bus.SubscribeCtx(ctx, appBus, c.onUserUnregisterRequested)
	bus.SubscribeCtx(ctx, appBus, c.onACLRequested)
	bus.SubscribeCtx(ctx, appBus, c.onACLSaveRequested)
	c.reportLeftPasswords()

	// Audio settings apply live to the running voice engine.
	disconnect := st.ConnectChanged(c.onSettingChanged)
	context.AfterFunc(ctx, func() { glib.IdleAdd(func() bool { disconnect(); return false }) })
	return c
}

// OnConnectRequest is the handler installed on app.OnConnect. It is the
// entry point for both the empty-state "Connect…" button and mumble:// URL
// activations. Called on the main loop.
func (c *Controller) OnConnectRequest(req ui.ConnectRequest) {
	c.showConnectDialog(req)
}

// --- Connect dialog --------------------------------------------------------

// saveFromForm saves the form's connection without connecting: in the
// place of the edited one, or as a new one at the end; s shows it. The
// password goes to the keyring at once. report shows a problem, with a way
// to try again when retry is not nil; saved runs once it is stored.
func (c *Controller) saveFromForm(f *connectForm, s *savedList, report func(text string, retry func()), saved func()) {
	e, ok := f.formEntry()
	if !ok {
		f.host.AddCSSClass("error")
		f.host.GrabFocus()
		return
	}
	d := edit{e: e, avatar: f.avatarRow.Data(), setAvatar: f.avatarChanged}
	if f.hasEditing {
		d.old, d.hasOld = accountOf(f.editing), true
	}
	switch {
	case !f.pwField.known():
		d.pw = pwMove // the stored one has not loaded yet: carry it over
	case f.password.Text() != "":
		d.pw, d.pwValue = pwSet, f.password.Text()
	default:
		d.pw = pwRemove
	}
	c.storeEdit(d, report, func(ok bool) {
		if !ok {
			return
		}
		f.avatarChanged = false
		if d.hasOld {
			s.replace(d.old, e)
		} else {
			s.add(e)
		}
		saved()
	})
}

// shownConnection is the server and account of the connection the user
// interface shows (ok false: none). Main loop only.
func (c *Controller) shownConnection() (host string, port int, username string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.lastDial
	if p == nil || c.shownGen == 0 || c.shownGen != c.gen.Load() {
		return "", 0, "", false
	}
	host, portStr, err := net.SplitHostPort(p.addr)
	if err != nil {
		return "", 0, "", false
	}
	port, _ = strconv.Atoi(portStr)
	return host, port, p.username, true
}

// shownName is what the shown connection to host, port and username is
// called: the label of its saved entry, else its address (with the port
// when it is not the default).
func (c *Controller) shownName(host string, port int, username string) string {
	if label := serverLabel(c.settings.Servers(), net.JoinHostPort(host, strconv.Itoa(port)), username); label != "" {
		return label
	}
	if port != ui.DefaultPort {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return host
}

// saveServerEntry stores the connection in the saved list (in place, or at
// the end when it is new).
func (c *Controller) saveServerEntry(e settings.ServerEntry) {
	c.setServers(upsertServer(c.settings.Servers(), e))
}

// saveServer stores the connection and its password in the keyring; an
// empty password removes a previously stored one.
func (c *Controller) saveServer(e settings.ServerEntry, password string) {
	c.saveServerEntry(e)
	key := secrets.Key{Host: e.Host, Port: e.Port, Username: e.Username}
	if password != "" {
		c.savePassword(key, password)
		return
	}
	// Removing is only tidying up here (no password given): the user
	// hears about a failed save only, and is not asked to unlock a keyring
	// that may hold nothing for this account, nor again after refusing.
	if c.keyringRefused() {
		return
	}
	c.remove(func() {
		pw, err := c.passwords.Lookup(key)
		if err == nil && pw != "" {
			err = c.passwords.Delete(key)
		}
		if err != nil {
			slog.Info("keyring: password not removed", "err", err)
		}
	})
}

// savePassword stores password in the keyring in the background and
// reports a failure; one the keyring refused can be retried from there.
func (c *Controller) savePassword(key secrets.Key, password string) {
	go func() {
		err := c.passwords.Save(key, password)
		if err != nil {
			slog.Info("keyring: password not saved", "err", err)
		}
		text := passwordProblem(err, false)
		if text == "" {
			return
		}
		ev := bus.PasswordProblem{Text: text}
		if saveRetryable(err) {
			ev.Retry = func() { c.savePassword(key, password) }
		}
		c.appBus.Emit(ev)
	}()
}

// pickCertificateFile imports a certificate file over parent (see
// identities.Import): a new identity is added to the form, one already
// stored is selected there.
func (c *Controller) pickCertificateFile(parent *adw.Dialog, onImported func(meta certs.IdentityMeta, existing bool)) {
	identities.Import(parent, c.certs, onImported)
}

// --- Dial ------------------------------------------------------------------

func (c *Controller) startDial(p *dialParams) {
	if entry, _, ok := c.entryFor(p); ok {
		p.account = accountOf(entry)
	}
	a := c.switchAttempt(p)
	go c.dial(p, a)
}

// switchAttempt ends whatever runs (a reconnect wait, a dial with its
// prompts, a connection) and announces the new attempt: Disconnected for
// a connection the user interface shows, then ConnectionStarting - in
// this order, so clearing away the old server cannot wipe out the start
// of the new one.
func (c *Controller) switchAttempt(p *dialParams) attempt {
	c.mu.Lock()
	c.stopWaitLocked()
	chained := c.chain != nil
	c.chain = nil
	a, shown := c.beginAttemptLocked()
	if c.client != nil {
		shown = true
		c.disconnectLocked()
	}
	c.lastDial = p
	c.limit.add(p.addr, time.Now())
	c.mu.Unlock()

	if shown {
		slog.Info("leaving the server for another connection")
		c.appBus.Emit(bus.Disconnected{Reason: bus.DisconnectUser})
	}
	if chained {
		c.appBus.Emit(bus.ReconnectEnded{})
	}
	c.appBus.Emit(bus.ConnectionStarting{Reconnect: false})
	if c.searchWatch != nil && c.watched(p.addr, p.username) == nil {
		// Another connection than the search started: its notice is over.
		c.searchWatch = nil
		c.withdrawSearchNotice()
	}
	return a
}

func (c *Controller) dial(p *dialParams, a attempt) {
	c.mu.Lock()
	read := !p.channelsRead && !p.skipChannels && !p.refused
	p.channelsRead = true
	c.mu.Unlock()
	if read {
		c.readChannels(p)
	}
	cfg := gumble.NewConfig()
	cfg.Username = p.username
	cfg.Password = p.password
	c.mu.Lock()
	cfg.Tokens = gumble.AccessTokens(slices.Clone(p.tokens))
	c.mu.Unlock()
	cfg.UDPVoice = true
	// The own mute and deafen state goes with the login, so the server
	// never lists the user as speaking or hearing against their choice.
	c.mu.Lock()
	sent := selfState{muted: c.selfMuted, deafened: c.selfDeafened}
	c.mu.Unlock()
	// Deafened implies muted, as the official client sends it.
	cfg.SelfMuted, cfg.SelfDeafened = sent.muted || sent.deafened, sent.deafened

	// The per-connection bus and its forwarding into the app bus must exist
	// before dialing: gumble emits OnConnect (with the full channel/user
	// snapshot) from inside DialWithDialer once ServerSync arrives.
	connBus := bus.NewForConfig(cfg)
	stopFwd := forwardBus(connBus, c.appBus, c.passFor(a), func(ev bus.Disconnected) {
		// Runs inside connBus's Disconnected handler; tearing the
		// forwarders down synchronously from there would deadlock on the
		// subscription's own lock, so defer to the next main-loop turn.
		glib.IdleAdd(func() bool {
			c.onConnectionDropped(a, connBus, ev.Reason)
			return false
		})
	})

	// TOFU callback runs in this goroutine (the dial goroutine); it marshals
	// the trust dialog onto the main loop and blocks waiting for the response.
	verifyFn := c.makeVerifyCallback(a)
	tlsCfg := c.certs.TLSConfig(p.identity, p.addr, verifyFn)

	slog.Info("dialing", "addr", p.addr,
		"password", p.password != "", "certificate", p.identity != nil)
	// A superseded attempt gives up before it logs in: logging in later
	// would make the server drop the newer session of the same account.
	client, err := gumble.DialContext(a.ctx, &net.Dialer{Timeout: c.connectTimeout()}, p.addr, cfg, tlsCfg)
	if err != nil {
		slog.Info("dial error", "err", err)
		stopFwd()
		connBus.Close()
		glib.IdleAdd(func() bool {
			c.onDialError(err, p, a)
			return false
		})
		return
	}
	self := "?"
	client.Do(func() {
		if client.Self != nil {
			self = fmt.Sprintf("session=%d channel=%d mute=%v suppressed=%v selfmute=%v",
				client.Self.Session, channelID(client.Self.Channel), client.Self.Muted,
				client.Self.Suppressed, client.Self.SelfMuted)
		}
	})
	slog.Info("connected", "addr", p.addr, "server", client.ServerVersion().String(),
		"max_bandwidth", client.MaxBandwidth(), "self", self)

	glib.IdleAdd(func() bool {
		c.onDialSuccess(a, client, connBus, stopFwd, p.addr, sent)
		return false
	})
}

// selfState is the user's own mute and deafen choice.
type selfState struct{ muted, deafened bool }

// earlyEnd is a connection end that reached the main loop before the
// connection of its attempt was taken over.
type earlyEnd struct {
	gen    uint64
	reason bus.DisconnectReason
}

func (c *Controller) onDialSuccess(a attempt, client *gumble.Client, connBus *bus.Bus, stopFwd func(), addr string, sent selfState) {
	if !c.current(a) {
		// Superseded while dialing: leave again without a trace - no
		// password or saved connection is stored, no voice starts.
		slog.Info("superseded connection closed", "addr", addr)
		stopFwd()
		connBus.Close()
		_ = client.Disconnect()
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	c.client = client
	c.connBus = connBus
	c.stopFwd = stopFwd
	resumed := c.chain != nil
	c.chain = nil

	if p := c.lastDial; p != nil && p.rememberPassword {
		p.rememberPassword = false // once; reconnects reuse the dial params
		accepted := *p
		// Not under c.mu: saving changes settings, and the settings change
		// handler (onSettingChanged) takes c.mu itself.
		glib.IdleAdd(func() bool {
			c.rememberAccepted(&accepted)
			return false
		})
	}

	// The server ended the connection while the dial was returning: handle
	// the end now that the connection is taken over.
	if e := c.endedEarly; e != nil && e.gen == a.gen {
		c.endedEarly = nil
		slog.Info("connection ended while connecting", "addr", addr)
		glib.IdleAdd(func() bool {
			c.onConnectionDropped(a, connBus, e.reason)
			return false
		})
		return
	}
	if p := c.lastDial; p != nil {
		c.searchConnected(p.addr, p.username)
	}

	// Join the channel a mumble:// link pointed to; read the session for
	// the voice engine. gumble's read loop is already running (withClient).
	var selfSession uint32
	var texture []byte
	if c.lastDial != nil {
		texture = c.lastDial.texture
	}
	client.Do(func() {
		if client.Self == nil {
			return
		}
		selfSession = client.Self.Session
		// Changed while connecting: the server has the state sent with
		// the login.
		if (selfState{muted: c.selfMuted, deafened: c.selfDeafened}) != sent {
			if c.selfDeafened {
				client.Self.SetSelfDeafened(true)
			} else {
				client.Self.SetSelfMuted(c.selfMuted)
				client.Self.SetSelfDeafened(false)
			}
		}
		if len(texture) > 0 {
			client.Self.SetTexture(texture)
		}
		if p := c.lastDial; p != nil && p.identity != nil {
			name := selfRegisteredName(client.Self)
			c.rememberRegisteredName(p, name)
			if name != "" && name != p.username && !resumed {
				connBus.Emit(bus.RegisteredNameUsed{Name: name, Username: p.username})
			}
		}
		if p := c.lastDial; p != nil && len(p.channelPath) > 0 {
			if ch := client.Channels.Find(p.channelPath...); ch != nil {
				// Following the link is the user's own request to join, so a
				// refusal asks for the channel password; an automatic
				// reconnect is not, and asks nothing.
				if !resumed {
					c.lastJoin = joinAttempt{id: ch.ID, at: time.Now()}
				}
				client.Self.Move(ch)
			} else {
				slog.Info("link channel not found", "depth", len(p.channelPath))
				if !resumed {
					// The way of the server's own messages, so behind its
					// welcome.
					connBus.Emit(bus.LinkChannelMissing{Path: p.channelPath})
				}
			}
		}
	})

	// Start voice engine on a per-connection context.
	var voiceCtx context.Context
	voiceCtx, c.voiceCancel = context.WithCancel(c.appCtx)
	voice := device.WithStreamNames(c.devices,
		// TRANSLATORS: Name of Murmel's microphone stream in the system's
		// volume controls.
		i18n.Tr("Microphone"),
		// TRANSLATORS: Name of Murmel's stream with the others' voices in
		// the system's volume controls.
		i18n.Tr("Voice"))
	opts := engine.Options{
		CaptureDevice:              c.settings.AudioInputDevice(),
		PlaybackDevice:             c.settings.AudioOutputDevice(),
		Threshold:                  c.settings.VADThreshold(),
		JitterFrames:               c.settings.JitterTargetFrames(),
		PacketFrames:               c.settings.AudioPacketFrames(),
		Bitrate:                    c.settings.AudioQuality() * 1000,
		NoiseSuppression:           c.settings.NoiseSuppression(),
		EchoCancellation:           c.settings.EchoCancellation(),
		Mode:                       transmitMode(c.settings.TransmissionMode()),
		SelfMuted:                  c.selfMuted || c.selfDeafened,
		ListenerAttenuation:        listenerAttenuation(c.settings.ListenerAttenuation()),
		ListenerAttenuationPercent: c.settings.ListenerAttenuationPercent(),
		Open:                       func(r device.Request) (engine.IO, error) { return voice.Open(r) },
		Devices:                    c.devices.Devices,
	}
	c.micAccessShown = false
	if p := c.lastDial; p != nil {
		c.connLabel = serverLabel(c.settings.Servers(), p.addr, p.username)
	}
	go c.reportConnectionInfo(voiceCtx, client, addr)
	if eng, err := engine.New(client, c.appBus, selfSession, opts); err != nil {
		slog.Info("voice engine init error", "err", err)
	} else {
		c.voiceEngine = eng
		eng.Start(voiceCtx)
	}
	c.startLocalAudio(addr)
}

func (c *Controller) onDialError(err error, p *dialParams, a attempt) {
	if !c.current(a) {
		slog.Info("superseded attempt failed", "err", err)
		return
	}
	c.mu.Lock()
	plan := c.chain
	c.mu.Unlock()
	if plan != nil && c.continueReconnect(err, p, plan) {
		return
	}
	c.mu.Lock()
	c.chain = nil
	c.mu.Unlock()
	if plan != nil {
		c.appBus.Emit(bus.ReconnectEnded{})
	}

	class := classifyDialError(err)
	if class == classNone {
		return // TOFU declined - silent, the dialog explained it
	}

	// Emit a ConnectError so the status bar and window state machine update.
	ev, isReject := bus.TranslateReject(err)
	if isReject {
		c.appBus.Emit(ev)
	} else {
		c.appBus.Emit(bus.ConnectError{Text: err.Error()})
	}

	// A missing or wrong password is asked for instead of reported. A
	// registered name the server does not recognize (another certificate,
	// no certificate, or the wrong account password) gets its own choice:
	// a password alone cannot help when the certificate is the problem.
	if isReject && p != nil {
		// Mumble 1.6 checks a password sent by a name registered with a
		// certificate as that account's password, so the server password
		// from the form makes the login fail although registered users do
		// not need it. Try once more without it. This is a server bug
		// (mumble-voip/mumble#7495); only 1.6 servers without its fix
		// need the second attempt.
		if needsDroppedPassword(ev, p) {
			// The second connection counts toward the server's limit;
			// without room for it the user gets the error instead.
			c.mu.Lock()
			now := time.Now()
			room := !c.limit.notBefore(p.addr, now).After(now)
			c.mu.Unlock()
			if room {
				slog.Info("registered name refused with password: retrying without it")
				c.startDial(withoutPassword(p))
				return
			}
		}
		switch {
		case ev.Reason == bus.RejectServerPassword,
			ev.Reason == bus.RejectUserCredentials && strings.EqualFold(p.username, "SuperUser"):
			c.promptPassword(p, a, ev.Reason == bus.RejectUserCredentials)
			return
		case ev.Reason == bus.RejectUserCredentials:
			c.promptRegisteredName(p, a)
			return
		}
	}
	if p != nil {
		_, body := errorText(class, err)
		c.searchFailed(p.addr, p.username, body)
	}
	c.showErrorDialog(class, err)
}

// needsDroppedPassword reports whether the server refused a name registered
// with a certificate because of the password sent along: Mumble 1.6 checks
// a password sent by such a name as that account's password, so the server
// password from the form makes the login fail although registered users do
// not need it. This is a server bug (mumble-voip/mumble#7495); only 1.6
// servers without its fix need the second attempt without the password.
func needsDroppedPassword(ev bus.ConnectError, p *dialParams) bool {
	return ev.Reason == bus.RejectUserCredentials && p.identity != nil && p.password != "" && !p.droppedPassword
}

// withoutPassword returns p for the second attempt without the password.
func withoutPassword(p *dialParams) *dialParams {
	retry := *p
	retry.password = ""
	retry.droppedPassword = true
	retry.rememberPassword = false
	return &retry
}

// continueReconnect decides how a failed attempt of the running reconnect
// plan goes on: the attempt without the refused password, or another
// attempt after the schedule's wait for an error that may pass. It reports false
// when the reconnect ends here and the error is handled like that of a
// first connection. Main loop only.
func (c *Controller) continueReconnect(err error, p *dialParams, plan *reconnectPlan) bool {
	now := time.Now()
	if ev, isReject := bus.TranslateReject(err); isReject && p != nil && needsDroppedPassword(ev, p) {
		slog.Info("registered name refused with password: reconnecting without it")
		retry := withoutPassword(p)
		c.mu.Lock()
		c.lastDial = retry
		when := plan.soon(now)
		c.mu.Unlock()
		c.scheduleReconnect(retry, when)
		return true
	}
	if !retryable(err) {
		slog.Info("reconnect given up", "err", err)
		return false
	}
	c.mu.Lock()
	when := plan.afterFailure(now)
	c.mu.Unlock()
	c.scheduleReconnect(p, when)
	return true
}

// promptRegisteredName explains that the name is registered on the server
// with another certificate (or a password) and offers the ways out:
// change the name or certificate, or log in with the account's password.
func (c *Controller) promptRegisteredName(p *dialParams, a attempt) {
	body := fmt.Sprintf(i18n.Tr("The name %s is registered on this server, and the server does not recognize you as its owner. Connect with the certificate the name was registered with, choose another name, or enter the account's password if it has one."), p.username)
	if p.identity != nil {
		body = fmt.Sprintf(i18n.Tr("The name %s is registered on this server with a different certificate than %s. Connect with the certificate the name was registered with, choose another name, or enter the account's password if it has one."), p.username, p.identity.Meta.Name)
	}
	prompt := newPasswordPrompt(i18n.Tr("Name Already Registered"), body,
		response{"password", i18n.Tr("_Log In with Password")},
		response{"change", i18n.Tr("Change _Name or Certificate…")})
	alert, entry := prompt.alert, prompt.entry
	entry.SetTitle(i18n.Tr("Account password"))
	alert.ConnectResponse(func(r string) {
		switch r {
		case "password":
			retry := *p
			retry.password = entry.Text()
			retry.given = &givenPassword{text: retry.password, typed: retry.rememberPassword}
			c.startDial(&retry)
		case "change":
			c.changeConnection(p)
		}
	})
	closeWhenSuperseded(a, &alert.Dialog)
	alert.Present(c.win)
	c.searchAsks(p.addr, p.username)
}

// promptPassword asks for the password the server wants - the user's
// password (e.g. SuperUser, or an account registered with a password
// instead of a certificate) or the server password - and retries. With
// "Remember password" the password goes to the keyring once the server
// accepts it.
func (c *Controller) promptPassword(p *dialParams, a attempt, userPassword bool) {
	heading := i18n.Tr("Password Required")
	body := i18n.Tr("This server is protected by a password.")
	if userPassword {
		body = fmt.Sprintf(i18n.Tr("The server needs the password for the user %s."), p.username)
	}
	if p.password != "" {
		heading = i18n.Tr("Wrong Password")
		body = i18n.Tr("The server did not accept the password. Please try again.")
	}

	prompt := newPasswordPrompt(heading, body, response{"connect", i18n.Tr("C_onnect")})
	alert, entry := prompt.alert, prompt.entry
	remember, _ := c.rememberFor(p)
	if p.rememberPassword { // chosen at the prompt before
		setRemember(remember, true)
	}
	prompt.group.Add(remember)
	alert.ConnectResponse(func(response string) {
		if response != "connect" {
			return
		}
		retry := *p
		retry.password = entry.Text()
		retry.rememberPassword = remember.Active()
		retry.given = &givenPassword{text: retry.password, typed: retry.rememberPassword}
		c.startDial(&retry)
	})
	closeWhenSuperseded(a, &alert.Dialog)
	alert.Present(c.win)
	entry.GrabFocus()
	c.searchAsks(p.addr, p.username)
}

// rememberFor is the "Remember Password" switch of a password prompt for
// p's connection; saved says whether that is a saved connection.
func (c *Controller) rememberFor(p *dialParams) (row *adw.SwitchRow, saved bool) {
	if p != nil {
		_, saved, _ = c.entryFor(p)
	}
	return rememberRow(c.passwords.State(), saved), saved
}

// setRemember turns a "Remember Password" switch on or off; it stays off
// where nothing can be remembered.
func setRemember(row *adw.SwitchRow, on bool) { row.SetActive(on && row.Sensitive()) }

// rememberRow is the password prompt's "Remember Password" switch: on for
// a saved connection; off for another one, which it would save as well; off
// and disabled when there is no keyring to remember the password in (and no
// password file).
func rememberRow(s secrets.State, saved bool) *adw.SwitchRow {
	remember := adw.NewSwitchRow()
	remember.SetTitle(i18n.Tr("Remember Password"))
	switch s {
	case secrets.NoKeyring:
		remember.SetSubtitle(i18n.Tr("No keyring found, see Preferences"))
		remember.SetSensitive(false)
		return remember
	case secrets.InFile:
		remember.SetSubtitle(i18n.Tr("Stored in an unencrypted file"))
		if !saved {
			remember.SetSubtitle(i18n.Tr("Also saves the connection, the password in an unencrypted file"))
		}
	default:
		remember.SetSubtitle(i18n.Tr("Stored in your keyring"))
		if !saved {
			remember.SetSubtitle(i18n.Tr("Also saves the connection, the password in your keyring"))
		}
	}
	remember.SetActive(saved)
	return remember
}

// rememberAccepted stores the password of a successful dial in the keyring
// and the connection in the saved list; an existing entry stays as it is.
func (c *Controller) rememberAccepted(p *dialParams) {
	entry, ok := p.newEntry()
	if !ok {
		return
	}
	for _, e := range c.settings.Servers() {
		if !sameAccount(e, entry.Host, entry.Port, entry.Username) {
			continue
		}
		entry = e
	}
	c.saveServer(entry, p.password)
	slog.Info("password remembered", "addr", net.JoinHostPort(entry.Host, strconv.Itoa(entry.Port)))
	if p.hasDropPassword && p.dropPassword != accountOf(entry) {
		old := p.dropPassword
		c.remove(func() {
			if err := c.passwords.Delete(old); err != nil {
				slog.Info("keyring: old password not removed", "err", err)
			}
		})
	}
}

// connectionInfoInterval is how often the status indicator is refreshed.
const connectionInfoInterval = 5 * time.Second

// reportConnectionInfo emits bus.ConnectionInfo now and periodically until
// ctx (the connection's lifetime) ends. Runs on its own goroutine.
func (c *Controller) reportConnectionInfo(ctx context.Context, client *gumble.Client, addr string) {
	tick := time.NewTicker(connectionInfoInterval)
	defer tick.Stop()
	var settle voiceSettle
	for {
		info := bus.ConnectionInfo{
			Address:       addr,
			ServerVersion: client.ServerVersion().String(),
			Transport:     client.VoiceTransport(),
			Ping:          client.TCPPing(),
			MaxBandwidth:  client.MaxBandwidth(),
		}
		info.VoiceDelayed = settle.see(info.Transport != "udp", time.Now())
		client.Do(func() {
			if self := client.Self; self != nil {
				info.Username = self.Name
				info.Channel = channelName(self.Channel)
			}
		})
		c.mu.Lock()
		if ctx.Err() != nil {
			c.mu.Unlock()
			return
		}
		info.Label = c.connLabel
		c.info = &info
		c.appBus.Emit(info) // under c.mu: never after a newer label
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// updateConnLabel tells a changed label of the running connection's saved
// entry at once. Main loop only.
func (c *Controller) updateConnLabel() {
	servers := c.settings.Servers()
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.lastDial
	if c.client == nil || p == nil {
		return
	}
	label := serverLabel(servers, p.addr, p.username)
	if label == c.connLabel {
		return
	}
	c.connLabel = label
	if c.info != nil {
		info := *c.info
		info.Label = label
		c.info = &info
		c.appBus.Emit(info)
	}
}

// onSettingChanged forwards audio settings to the live voice engine and
// ends a running reconnect when automatic reconnects are turned off.
// Main loop (GSettings change signal).
func (c *Controller) onSettingChanged(key string) {
	if key == "auto-reconnect" && !c.settings.AutoReconnect() {
		c.stopReconnect()
		return
	}
	if key == "start-page-connections" && c.quick != nil {
		c.quick.rebuild()
		return
	}
	c.mu.Lock()
	eng := c.voiceEngine
	c.mu.Unlock()
	if eng == nil {
		return
	}
	switch key {
	case "vad-threshold":
		eng.SetThreshold(c.settings.VADThreshold())
	case "jitter-target-frames":
		eng.SetJitterFrames(c.settings.JitterTargetFrames())
	case "audio-packet-frames":
		eng.SetPacketFrames(c.settings.AudioPacketFrames())
	case "noise-suppression":
		eng.SetNoiseSuppression(c.settings.NoiseSuppression())
	case "echo-cancellation":
		eng.SetEchoCancellation(c.settings.EchoCancellation())
	case "transmission-mode":
		eng.SetTransmitMode(transmitMode(c.settings.TransmissionMode()))
	case "audio-quality":
		eng.SetBitrate(c.settings.AudioQuality() * 1000)
	case "listener-attenuation", "listener-attenuation-percent":
		eng.SetListenerAttenuation(listenerAttenuation(c.settings.ListenerAttenuation()),
			c.settings.ListenerAttenuationPercent())
	case "audio-input-device", "audio-output-device":
		capture, playback := c.settings.AudioInputDevice(), c.settings.AudioOutputDevice()
		// Reopening the stream blocks briefly; keep it off the main loop.
		go eng.SetDevices(capture, playback)
	}
}

// onConnectionDropped is called on the main loop after the gumble connection
// is lost (not by the user). It starts the auto-reconnect loop if the setting
// is enabled, unless an operator kicked or banned the user (the server meant
// them to leave) or data from the server could not be handled (it would
// most likely fail the same way again).
func (c *Controller) onConnectionDropped(a attempt, connBus *bus.Bus, reason bus.DisconnectReason) {
	c.mu.Lock()
	if c.connBus != connBus {
		// Either the attempt's connection is not taken over yet (onDialSuccess
		// handles the end then), or a newer connection (or an explicit
		// disconnect) already replaced it and nothing is left to tear down.
		if c.current(a) {
			c.endedEarly = &earlyEnd{gen: a.gen, reason: reason}
		}
		c.mu.Unlock()
		return
	}
	p := c.lastDial
	enabled := c.settings.AutoReconnect()
	if p != nil && p.channelPath != nil && c.client != nil {
		c.client.Do(func() { p.channelPath = ownChannel(c.client) })
	}
	c.disconnectLocked()
	c.mu.Unlock()

	if !enabled || p == nil || reason == bus.DisconnectKicked || reason == bus.DisconnectBanned ||
		reason == bus.DisconnectServerData {
		return
	}
	c.mu.Lock()
	plan := &reconnectPlan{addr: p.addr, limit: &c.limit,
		sched: retrySchedule{delays: c.reconnectDelays}}
	c.chain = plan
	when := plan.afterFailure(time.Now())
	c.mu.Unlock()
	c.scheduleReconnect(p, when)
}

// ownChannel is the path of the channel the user is in, empty for the root
// channel.
func ownChannel(client *gumble.Client) []string {
	path := []string{}
	if client.Self == nil {
		return path
	}
	for ch := client.Self.Channel; ch != nil && ch.Parent != nil && len(path) < len(client.Channels); ch = ch.Parent {
		path = append(path, ch.Name)
	}
	slices.Reverse(path)
	return path
}

// reconnectWait is the wait of a running reconnect for its next attempt.
type reconnectWait struct {
	ctx    context.Context
	cancel context.CancelFunc
	p      *dialParams // the next attempt's parameters
	when   time.Time   // when the next attempt starts
}

// stopWaitLocked ends the wait for the next reconnect attempt, if one
// runs. c.mu must be held.
func (c *Controller) stopWaitLocked() {
	if c.wait != nil {
		c.wait.cancel()
		c.wait = nil
	}
}

// scheduleReconnect lets the next attempt of the running reconnect start
// with p at when. Main loop only.
func (c *Controller) scheduleReconnect(p *dialParams, when time.Time) {
	c.mu.Lock()
	c.stopWaitLocked()
	ctx, cancel := context.WithCancel(c.appCtx)
	w := &reconnectWait{ctx: ctx, cancel: cancel, p: p, when: when}
	c.wait = w
	plan := c.chain
	c.mu.Unlock()

	delay := time.Until(when)
	slog.Info("reconnect scheduled", "delay", delay.Round(time.Millisecond))
	c.appBus.Emit(bus.Reconnecting{Server: p.addr, Label: serverLabel(c.settings.Servers(), p.addr, p.username), Next: when})

	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		glib.IdleAdd(func() bool {
			c.reconnectAttempt(w, plan)
			return false
		})
	}()
}

// reconnectAttempt starts the attempt w waits for, unless the wait or the
// reconnect ended meanwhile. Main loop only.
func (c *Controller) reconnectAttempt(w *reconnectWait, plan *reconnectPlan) {
	c.mu.Lock()
	if c.wait != w || c.chain != plan {
		c.mu.Unlock()
		return
	}
	c.stopWaitLocked()
	a, _ := c.beginAttemptLocked()
	plan.opened(time.Now())
	c.mu.Unlock()
	c.appBus.Emit(bus.ConnectionStarting{Reconnect: true})
	go c.dial(w.p, a)
}

// NetworkMonitor reports changes of the network (gio.NetworkMonitor).
type NetworkMonitor interface {
	ConnectNetworkChanged(f func(networkAvailable bool)) coreglib.SignalHandle
	HandlerDisconnect(handle coreglib.SignalHandle)
}

// WatchNetwork lets a waiting reconnect try at once when the network is
// available again, within the server's connection limit. Without it the
// reconnect waits for its schedule. Main loop only.
func (c *Controller) WatchNetwork(m NetworkMonitor) {
	h := m.ConnectNetworkChanged(c.onNetworkChanged)
	context.AfterFunc(c.appCtx, func() {
		glib.IdleAdd(func() { m.HandlerDisconnect(h) })
	})
}

// onNetworkChanged moves the waiting reconnect attempt to now (or the
// earliest time the connection limit allows) when the network is
// available. Main loop only.
func (c *Controller) onNetworkChanged(available bool) {
	if !available {
		return
	}
	c.mu.Lock()
	w, plan := c.wait, c.chain
	if w == nil || plan == nil {
		c.mu.Unlock()
		return // no reconnect waits
	}
	when, sooner := plan.networkBack(time.Now(), w.when)
	c.mu.Unlock()
	if !sooner {
		return
	}
	slog.Info("reconnect: network available, trying sooner")
	c.scheduleReconnect(w.p, when)
}

// onReconnectNowRequested starts the waiting reconnect attempt at once,
// even when the server's connection limit would make an automatic attempt
// wait. It counts like any attempt: toward the limit, and as a step of the
// schedule.
func (c *Controller) onReconnectNowRequested(bus.ReconnectNowRequested) {
	c.mu.Lock()
	w, plan := c.wait, c.chain
	c.mu.Unlock()
	if w == nil || plan == nil {
		return // no reconnect waits
	}
	slog.Info("reconnect: trying now on request")
	c.reconnectAttempt(w, plan)
}

// stopReconnect ends a running automatic reconnect, its wait and an
// attempt still dialing. Main loop only.
func (c *Controller) stopReconnect() {
	c.mu.Lock()
	if c.chain == nil {
		c.mu.Unlock()
		return
	}
	c.chain = nil
	c.stopWaitLocked()
	shown := c.endAttemptLocked()
	if shown {
		c.disconnectLocked()
	}
	c.mu.Unlock()
	slog.Info("reconnect stopped")
	if shown {
		c.appBus.Emit(bus.Disconnected{Reason: bus.DisconnectUser})
	}
	c.appBus.Emit(bus.ReconnectEnded{})
}

// connectTimeout bounds connecting, the TLS handshake and the server's
// synchronization of one attempt.
func (c *Controller) connectTimeout() time.Duration {
	if c.dialTimeout > 0 {
		return c.dialTimeout
	}
	return dialTimeout
}

// disconnectLocked tears down the live connection. c.mu must be held.
func (c *Controller) disconnectLocked() {
	if c.voiceCancel != nil {
		c.voiceCancel()
		c.voiceCancel = nil
	}
	if c.voiceEngine != nil {
		c.voiceEngine.Stop()
		c.voiceEngine = nil
	}
	if c.stopFwd != nil {
		c.stopFwd()
		c.stopFwd = nil
	}
	if c.connBus != nil {
		c.connBus.Close()
		c.connBus = nil
	}
	if c.client != nil {
		_ = c.client.Disconnect()
		c.client = nil
	}
	c.info, c.connLabel = nil, ""
}

// withClient runs f with the live client while gumble holds its state
// lock. gumble's read loop mutates Users, Channels and Self on its own
// goroutine; reading them unsynchronised from the main loop is a data race,
// and a concurrent map read and write aborts the process. gumble fires its
// listeners only after releasing the lock, so this cannot deadlock with
// the bus. Reports false when there is no connection.
func (c *Controller) withClient(f func(*gumble.Client)) bool {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client == nil {
		return false
	}
	client.Do(func() { f(client) })
	return true
}

// --- Channel join ----------------------------------------------------------

func (c *Controller) onJoinRequested(ev bus.ChannelJoinRequested) {
	c.mu.Lock()
	c.lastJoin = joinAttempt{id: ev.ChannelID, at: time.Now()}
	c.mu.Unlock()
	c.withClient(func(client *gumble.Client) {
		if client.Self == nil {
			return
		}
		if ch := client.Channels[ev.ChannelID]; ch != nil {
			client.Self.Move(ch)
		}
	})
}

// --- User actions ----------------------------------------------------------

func (c *Controller) onSelfMuteToggle(ev bus.SelfMuteToggle) {
	c.setSelfMuted(ev.Muted, c.selfDeafened)
	c.withClient(func(client *gumble.Client) {
		if client.Self == nil {
			return
		}
		client.Self.SetSelfMuted(ev.Muted)
	})
}

func (c *Controller) onSelfDeafenToggle(ev bus.SelfDeafenToggle) {
	c.setSelfMuted(c.selfMuted, ev.Deafened)
	c.withClient(func(client *gumble.Client) {
		if client.Self == nil {
			return
		}
		client.Self.SetSelfDeafened(ev.Deafened)
	})
}

// setSelfMuted records the status bar toggles and holds the voice back at
// once while either is on, before the server confirms it.
func (c *Controller) setSelfMuted(muted, deafened bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.selfMuted, c.selfDeafened = muted, deafened
	if c.voiceEngine != nil {
		c.voiceEngine.SetSelfMuted(muted || deafened)
	}
}

func (c *Controller) onUserMoveRequested(ev bus.UserMoveRequested) {
	c.withClient(func(client *gumble.Client) {
		if client.Self == nil {
			return
		}
		target := client.Users[ev.Session]
		if target == nil || target.Channel == nil {
			return
		}
		to := client.Self.Channel
		if ev.ToChannel {
			to = client.Channels[ev.ChannelID]
		}
		if to == nil || to == target.Channel {
			return
		}
		target.Move(to)
	})
}

func (c *Controller) onUserMuteRequested(ev bus.UserMuteRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil {
			u.SetMuted(ev.Muted)
		}
	})
}

func (c *Controller) onUserUnsuppressRequested(ev bus.UserUnsuppressRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil {
			u.SetSuppressed(false)
		}
	})
}

func (c *Controller) onUserDeafenRequested(ev bus.UserDeafenRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil {
			u.SetDeafened(ev.Deafened)
		}
	})
}

func (c *Controller) onUserPriorityRequested(ev bus.UserPriorityRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil {
			u.SetPrioritySpeaker(ev.Priority)
		}
	})
}

func (c *Controller) onListeningStartRequested(ev bus.ListeningStartRequested) {
	c.mu.Lock()
	c.lastListen = joinAttempt{id: ev.ChannelID, at: time.Now()}
	c.mu.Unlock()
	c.withClient(func(client *gumble.Client) {
		if ch := client.Channels[ev.ChannelID]; ch != nil && client.Self != nil {
			client.Self.Listen(ch)
		}
	})
}

func (c *Controller) onListeningStopRequested(ev bus.ListeningStopRequested) {
	c.withClient(func(client *gumble.Client) {
		if client.Self == nil {
			return
		}
		var chs []*gumble.Channel
		for _, id := range ev.ChannelIDs {
			if ch := client.Channels[id]; ch != nil {
				chs = append(chs, ch)
			}
		}
		client.Self.StopListening(chs...)
	})
}

func (c *Controller) onUserRegisterRequested(ev bus.UserRegisterRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil {
			u.Register()
		}
	})
}

func (c *Controller) onUserStatsRequested(ev bus.UserStatsRequested) {
	c.withClient(func(client *gumble.Client) {
		u := client.Users[ev.Session]
		if u == nil {
			return
		}
		u.RequestStats()
	})
}

// --- Admin actions ---------------------------------------------------------

func (c *Controller) onUserKickRequested(ev bus.UserKickRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil {
			u.Kick(ev.Reason)
		}
	})
}

func (c *Controller) onUserBanRequested(ev bus.UserBanRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil {
			u.Ban(ev.Reason)
		}
	})
}

func (c *Controller) onChannelCreateRequested(ev bus.ChannelCreateRequested) {
	c.withClient(func(client *gumble.Client) {
		parent := client.Channels[ev.ParentID]
		if parent == nil {
			return
		}
		parent.Add(ev.Name, ev.Temporary)
	})
}

func (c *Controller) onChannelDeleteRequested(ev bus.ChannelDeleteRequested) {
	c.withClient(func(client *gumble.Client) {
		if ch := client.Channels[ev.ChannelID]; ch != nil {
			ch.Remove()
		}
	})
}

func (c *Controller) onChannelEditRequested(ev bus.ChannelEditRequested) {
	c.withClient(func(client *gumble.Client) {
		ch := client.Channels[ev.ChannelID]
		if ch == nil {
			return
		}
		if ev.Name != nil {
			ch.SetName(*ev.Name)
		}
		if ev.Description != nil {
			ch.SetDescription(*ev.Description)
		}
		if ev.Position != nil {
			ch.SetPosition(*ev.Position)
		}
		if ev.MaxUsers != nil {
			ch.SetMaxUsers(*ev.MaxUsers)
		}
	})
}

// joinPromptWindow is how long after a join request a refusal to enter
// counts as the answer to it (and asks for the channel password).
const joinPromptWindow = 10 * time.Second

// onPermissionDenied asks for a channel password when the server refused
// the user's own join request (password channels deny Enter to everyone
// without the password as an access token).
func (c *Controller) onPermissionDenied(ev bus.PermissionDenied) {
	if ev.Reason == bus.DenyMissingCertificate {
		c.promptMissingCertificate()
		return
	}
	if ev.Reason != bus.DenyPermission || ev.ChannelID == 0 {
		return
	}
	switch {
	case ev.Permission&int(gumble.PermissionEnter) != 0:
		c.passwordRefused(ev.ChannelID, false)
	case ev.Permission&int(gumble.PermissionListen) != 0:
		// Only where the password is what is missing: other refusals to
		// listen in show in the chat.
		if c.appBus.State().PasswordMissing(ev.ChannelID) {
			c.passwordRefused(ev.ChannelID, true)
		}
	}
}

// passwordRefused answers the server's refusal to let the user join
// channelID (or, with listen, listen in on it) if it is the answer to the
// user's own request: it asks for the channel password, unless one kept for
// the account that the server does not know yet may help. A password given
// at the prompt that the server refuses leaves the tokens of the
// connection, and the prompt asks once more, saying so; after a second one
// the chat says so, and nothing asks again. A refused one is never kept.
func (c *Controller) passwordRefused(channelID uint32, listen bool) {
	c.mu.Lock()
	last := c.lastRequest(listen)
	a := *last
	*last = joinAttempt{}
	c.mu.Unlock()
	if a.id != channelID || time.Since(a.at) >= joinPromptWindow {
		return
	}
	if a.token == "" {
		ask := func() { c.promptChannelPassword(channelID, listen, false, false) }
		if a.kept {
			ask()
		} else {
			c.tryKept(channelID, listen, ask)
		}
		return
	}
	c.dropToken(a.token)
	if a.again {
		c.appBus.Emit(bus.ChannelPasswordWrong{ChannelID: channelID, Listen: listen})
		return
	}
	c.mu.Lock()
	*last = joinAttempt{id: channelID, again: true}
	c.mu.Unlock()
	c.promptChannelPassword(channelID, listen, true, a.remember)
}

// promptMissingCertificate offers to create a certificate when the server
// refused something (e.g. self-registration) because the user has none;
// the new certificate is attached to the connection, which reconnects.
func (c *Controller) promptMissingCertificate() {
	c.mu.Lock()
	p := c.lastDial
	busy := c.certPromptOpen
	if p != nil && p.identity == nil && !busy {
		c.certPromptOpen = true
	}
	c.mu.Unlock()
	if p == nil || p.identity != nil || busy {
		return
	}
	done := func() {
		c.mu.Lock()
		c.certPromptOpen = false
		c.mu.Unlock()
	}
	alert := adw.NewAlertDialog(i18n.Tr("Certificate Required"),
		i18n.Tr("The server needs a certificate for this, for example to register your account. Create one now? Murmel then reconnects with it."))
	alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	alert.AddResponse("create", i18n.Tr("C_reate Certificate…"))
	alert.SetResponseAppearance("create", adw.ResponseSuggested)
	alert.SetDefaultResponse("create")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(r string) {
		done()
		if r != "create" {
			return
		}
		identities.ShowCreate(c.win, c.certs, p.username, func(meta certs.IdentityMeta) {
			c.useNewIdentity(p, meta)
		})
	})
	alert.Present(c.win)
}

// useNewIdentity makes meta the identity of p's connection (default for
// new connections, attached to the saved connection) and reconnects.
func (c *Controller) useNewIdentity(p *dialParams, meta certs.IdentityMeta) {
	ident, err := c.certs.Load(meta.ID)
	if err != nil {
		slog.Info("new identity not loadable", "err", err)
		return
	}
	c.settings.SetLastIdentity(meta.ID)
	if host, portStr, err := net.SplitHostPort(p.addr); err == nil {
		port, _ := strconv.Atoi(portStr)
		servers := c.settings.Servers()
		for i, e := range servers {
			if sameAccount(e, host, port, p.username) {
				servers[i].IdentityID, servers[i].RegisteredName = meta.ID, ""
			}
		}
		c.setServers(servers)
	}
	c.mu.Lock()
	retry := *p
	c.mu.Unlock()
	retry.identity = ident
	retry.rememberPassword = false
	c.startDial(&retry)
}

// promptChannelPassword asks for the password of a channel to join (or,
// with listen, to listen in on). wrong: the server did not accept the one
// just given; chosen: whether that one was to be remembered.
func (c *Controller) promptChannelPassword(channelID uint32, listen, wrong, chosen bool) {
	name := ""
	if ch, ok := c.appBus.State().Channels[channelID]; ok {
		name = ch.Name
	}
	// The server does not say whether a password would let the user in.
	// TRANSLATORS: %s is a channel.
	body := fmt.Sprintf(i18n.Tr("You may not enter the channel %s. If it has a password, enter it here."), name)
	// TRANSLATORS: Button: join the channel with the password entered.
	button := i18n.Tr("_Join")
	if listen {
		// TRANSLATORS: %s is a channel.
		body = fmt.Sprintf(i18n.Tr("You may not listen in on the channel %s. If it has a password, enter it here."), name)
		// TRANSLATORS: Button: listen in on the channel with the password entered.
		button = i18n.Tr("_Listen")
	}
	field := i18n.Tr("Password")
	c.mu.Lock()
	p := c.lastDial
	c.mu.Unlock()
	remember, saved := c.rememberFor(p)
	refused := c.refusedName(channelID)
	if refused != "" {
		c.noteRefused(refused)
		// TRANSLATORS: %s is a channel.
		body = fmt.Sprintf(i18n.Tr("The server no longer accepts the saved password for %s."), refused)
		field = i18n.Tr("New password")
		if saved && remember.Sensitive() {
			remember.SetSubtitle(i18n.Tr("Replaces the saved password"))
		}
	}
	prompt := newPasswordPrompt(i18n.Tr("Channel Password"), body, response{"ok", button})
	alert, entry := prompt.alert, prompt.entry
	prompt.group.Add(remember)
	if wrong {
		// TRANSLATORS: Title of the password field after the server did not
		// accept the password.
		field = i18n.Tr("Not accepted")
		entry.AddCSSClass("error")
		setRemember(remember, chosen)
	}
	entry.SetTitle(field)
	alert.ConnectResponse(func(response string) {
		if response == "ok" {
			c.appBus.Emit(bus.AccessTokenAdded{
				Token: entry.Text(), ChannelID: channelID, Listen: listen, Remember: remember.Active(), KeepFor: refused,
			})
		}
	})
	alert.Present(c.win)
	entry.GrabFocus()
}

// onAccessTokenAdded hands the server the token (with all earlier ones of
// this connection; reconnects send them again) and retries the join or
// listening in.
func (c *Controller) onAccessTokenAdded(ev bus.AccessTokenAdded) {
	c.mu.Lock()
	var tokens []string
	if p := c.lastDial; p != nil {
		p.addToken(ev.Token)
		tokens = slices.Clone(p.tokens)
	} else {
		tokens = []string{ev.Token}
	}
	if ev.ChannelID != 0 {
		last := c.lastRequest(ev.Listen)
		again := last.id == ev.ChannelID && last.again
		*last = joinAttempt{
			id: ev.ChannelID, at: time.Now(), token: ev.Token, again: again, remember: ev.Remember, keepFor: ev.KeepFor,
		}
	}
	c.mu.Unlock()
	c.sendTokens(tokens, ev.ChannelID, ev.Listen)
}

// dropToken takes token out of the connection's access tokens and tells
// the server. One kept for the account stays: other channels may need it.
func (c *Controller) dropToken(token string) {
	c.mu.Lock()
	var tokens []string
	if p := c.lastDial; p != nil {
		if p.keeps(token) {
			c.mu.Unlock()
			return
		}
		p.tokens = slices.DeleteFunc(p.tokens, func(t string) bool { return strings.EqualFold(t, token) })
		tokens = slices.Clone(p.tokens)
	}
	c.mu.Unlock()
	c.sendTokens(tokens, 0, false)
}

// onDisconnectRequested leaves the server on the user's request: no
// reconnect, and the UI returns to its start state via Disconnected
// (the connection's own bus is already detached, so it is emitted here).
func (c *Controller) onDisconnectRequested(bus.DisconnectRequested) {
	c.mu.Lock()
	c.stopWaitLocked()
	chained := c.chain != nil
	// A dial still running is superseded: it neither connects later nor
	// leaves a prompt open.
	connected := c.endAttemptLocked() || c.client != nil
	c.disconnectLocked()
	c.chain = nil
	c.lastDial = nil
	c.mu.Unlock()
	c.searchWatch, c.switchOffer = nil, nil
	c.withdrawSearchNotice()
	if connected {
		slog.Info("disconnected by the user")
		c.appBus.Emit(bus.Disconnected{Reason: bus.DisconnectUser})
	}
	if chained {
		c.appBus.Emit(bus.ReconnectEnded{})
	}
}

func (c *Controller) onChannelPermissionRequested(ev bus.ChannelPermissionRequested) {
	c.withClient(func(client *gumble.Client) {
		if ch := client.Channels[ev.ChannelID]; ch != nil && ch.Permission() == nil {
			ch.RequestPermission()
		}
	})
}

func (c *Controller) onChannelDescriptionRequested(ev bus.ChannelDescriptionRequested) {
	c.withClient(func(client *gumble.Client) {
		if ch := client.Channels[ev.ChannelID]; ch != nil && ch.Description == "" && len(ch.DescriptionHash) > 0 {
			ch.RequestDescription()
		}
	})
}

func (c *Controller) onUserTextureRequested(ev bus.UserTextureRequested) {
	c.withClient(func(client *gumble.Client) {
		if u := client.Users[ev.Session]; u != nil && len(u.Texture) == 0 && len(u.TextureHash) > 0 {
			u.RequestTexture()
		}
	})
}

func (c *Controller) onBanListRequested(_ bus.BanListRequested) {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client != nil {
		client.RequestBanList()
	}
}

func (c *Controller) onUserListRequested(_ bus.UserListRequested) {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client != nil {
		client.RequestUserList()
	}
}

func (c *Controller) onBanListWriteRequested(ev bus.BanListWriteRequested) {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client == nil {
		return
	}
	var list gumble.BanList
	for _, e := range ev.Entries {
		list.Add(e.Address, e.Mask, e.Reason, e.Duration)
	}
	client.Send(list)
}

func (c *Controller) onUserUnregisterRequested(ev bus.UserUnregisterRequested) {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client == nil {
		return
	}
	u := &gumble.RegisteredUser{UserID: ev.UserID}
	u.Deregister()
	client.Send(gumble.RegisteredUsers{u})
}

func (c *Controller) onACLRequested(ev bus.ACLRequested) {
	c.withClient(func(client *gumble.Client) {
		if ch := client.Channels[ev.ChannelID]; ch != nil {
			ch.RequestACL()
		}
	})
}

func (c *Controller) onACLSaveRequested(ev bus.ACLSaveRequested) {
	c.withClient(func(client *gumble.Client) {
		ch := client.Channels[ev.ChannelID]
		if ch == nil {
			return
		}
		acl := &gumble.ACL{
			Channel:  ch,
			Inherits: ev.Inherits,
		}
		for _, gi := range ev.Groups {
			g := &gumble.ACLGroup{
				Name:         gi.Name,
				InheritUsers: gi.InheritUsers,
				Inheritable:  gi.Inheritable,
				UsersAdd:     make(map[uint32]*gumble.ACLUser, len(gi.UsersAdd)),
				UsersRemove:  make(map[uint32]*gumble.ACLUser, len(gi.UsersRemove)),
			}
			for _, u := range gi.UsersAdd {
				g.UsersAdd[u.UserID] = &gumble.ACLUser{UserID: u.UserID, Name: u.Name}
			}
			for _, u := range gi.UsersRemove {
				g.UsersRemove[u.UserID] = &gumble.ACLUser{UserID: u.UserID, Name: u.Name}
			}
			acl.Groups = append(acl.Groups, g)
		}
		for _, ri := range ev.Rules {
			r := &gumble.ACLRule{
				AppliesCurrent:  ri.AppliesCurrent,
				AppliesChildren: ri.AppliesChildren,
				Granted:         gumble.Permission(ri.Granted),
				Denied:          gumble.Permission(ri.Denied),
			}
			if ri.GroupName != "" {
				r.Group = &gumble.ACLGroup{Name: ri.GroupName}
			} else if ri.UserID != 0 {
				r.User = &gumble.ACLUser{UserID: ri.UserID, Name: ri.UserName}
			}
			acl.Rules = append(acl.Rules, r)
		}
		client.Send(acl)
	})
}

// --- chat.Sender -----------------------------------------------------------

// SendText implements chat.Sender. Called on the main loop.
func (c *Controller) SendText(channelID, session uint32, message string) error {
	connected := c.withClient(func(client *gumble.Client) {
		if session != 0 {
			if u := client.Users[session]; u != nil {
				u.Send(message)
			}
			return
		}
		if ch := client.Channels[channelID]; ch != nil {
			ch.Send(message, false)
		}
	})
	if !connected {
		return fmt.Errorf("not connected")
	}
	return nil
}

// --- TOFU dialogs ----------------------------------------------------------

// makeVerifyCallback returns a certs.VerifyCallback that blocks the dial
// goroutine while showing a GTK4 trust dialog on the main loop.
func (c *Controller) makeVerifyCallback(a attempt) certs.VerifyCallback {
	return func(result certs.VerifyResult, stored, presented certs.ServerEntry) error {
		switch result {
		case certs.VerifyMatch:
			return nil // already pinned - proceed silently
		case certs.VerifyNew:
			trusted := c.blockForTOFUDialog(a, nil, presented)
			if !trusted {
				return errDeclinedTOFU
			}
			return nil
		case certs.VerifyChanged:
			trusted := c.blockForTOFUDialog(a, &stored, presented)
			if !trusted {
				return errDeclinedTOFU
			}
			return nil
		}
		return errDeclinedTOFU
	}
}

// blockForTOFUDialog shows a TOFU dialog on the main loop and blocks the
// caller (which runs on a goroutine) until the user responds. stored is the
// previously trusted certificate when it changed, nil for a new server. A
// superseded attempt counts as declined (nothing is pinned) and closes
// the dialog.
func (c *Controller) blockForTOFUDialog(a attempt, stored *certs.ServerEntry, presented certs.ServerEntry) bool {
	ch := make(chan bool, 1)
	glib.IdleAdd(func() bool {
		c.showTOFUDialog(a, stored, presented, ch)
		return false
	})
	select {
	case trusted := <-ch:
		return trusted && c.current(a)
	case <-a.ctx.Done():
		return false
	}
}

func (c *Controller) showTOFUDialog(a attempt, stored *certs.ServerEntry, presented certs.ServerEntry, ch chan<- bool) {
	if !c.current(a) {
		ch <- false
		return
	}
	changed := stored != nil
	var heading, body string
	if changed {
		heading = i18n.Tr("Server Certificate Changed")
		body = fmt.Sprintf(
			i18n.Tr("The server's certificate has changed.\n\nPreviously trusted fingerprint (since %s):\n%s\n\nNew fingerprint:\n%s\n\nOnly continue if you trust this certificate."),
			clock.Date(stored.FirstSeen), fingerprintLines(stored.Fingerprint), fingerprintLines(presented.Fingerprint))
	} else {
		heading = i18n.Tr("New Server Certificate")
		body = fmt.Sprintf(
			i18n.Tr("This server's certificate has not been seen before.\n\nFingerprint:\n%s\n\nTrust and connect?"),
			fingerprintLines(presented.Fingerprint))
	}

	alert := adw.NewAlertDialog(heading, body)
	alert.AddResponse("abort", i18n.Tr("_Cancel"))
	alert.AddResponse("trust", i18n.Tr("_Trust and Connect"))
	alert.SetCloseResponse("abort")
	if changed {
		// Enter must not accept a changed certificate.
		alert.SetDefaultResponse("abort")
		alert.SetResponseAppearance("trust", adw.ResponseDestructive)
	} else {
		alert.SetDefaultResponse("trust")
		alert.SetResponseAppearance("trust", adw.ResponseSuggested)
	}
	alert.ConnectResponse(func(resp string) {
		select {
		case ch <- (resp == "trust"):
		default:
		}
	})
	closeWhenSuperseded(a, &alert.Dialog)
	alert.Present(c.win)
	c.mu.Lock()
	p := c.lastDial
	c.mu.Unlock()
	if p != nil {
		c.searchAsks(p.addr, p.username)
	}
}

// channelID is the server's number for ch, 0 (the root) when unknown.
func channelID(ch *gumble.Channel) uint32 {
	if ch == nil {
		return 0
	}
	return ch.ID
}

func channelName(ch *gumble.Channel) string {
	if ch == nil {
		return ""
	}
	return ch.Name
}

// --- Error dialogs ---------------------------------------------------------

func (c *Controller) showErrorDialog(class errorClass, err error) {
	heading, body := errorText(class, err)
	alert := adw.NewAlertDialog(heading, body)
	alert.AddResponse("ok", i18n.Tr("_OK"))
	alert.SetDefaultResponse("ok")
	alert.SetCloseResponse("ok")
	alert.Present(c.win)
}

// errorText is the heading and body of the error dialog for class.
func errorText(class errorClass, err error) (heading, body string) {
	switch class {
	case classWrongPassword:
		heading = i18n.Tr("Authentication Failed")
		body = i18n.Tr("The server rejected the password or credentials.")
	case classBanned:
		heading = i18n.Tr("Banned")
		body = i18n.Tr("You are banned from this server.")
	case classServerFull:
		heading = i18n.Tr("Server Full")
		body = i18n.Tr("The server has reached its maximum number of users.")
	case classNoNewConnections:
		heading = i18n.Tr("No New Connections")
		body = i18n.Tr("The server is not accepting new connections right now.")
		if ev, ok := bus.TranslateReject(err); ok && ev.Text != "" {
			// TRANSLATORS: %s is the reason the server gave, in its own
			// words.
			body += "\n" + fmt.Sprintf(i18n.Tr("Reason: %s"), ev.Text)
		}
	case classTLSFailure:
		heading = i18n.Tr("TLS Handshake Failed")
		body = fmt.Sprintf(i18n.Tr("Could not establish a secure connection:\n%s"), err.Error())
	case classServerData:
		heading = i18n.Tr("Connection Failed")
		body = serverDataText()
	case classUnreachable:
		heading = i18n.Tr("Server Unreachable")
		body = fmt.Sprintf(i18n.Tr("The server could not be reached:\n%s"), unreachableDetail(err))
	default:
		heading = i18n.Tr("Connection Failed")
		body = err.Error()
	}
	return heading, body
}

// --- Helpers ---------------------------------------------------------------

// serverDataText explains a connection that ended because data from the
// server could not be handled.
func serverDataText() string {
	return i18n.Tr("The connection was closed because of an error in the data from the server.")
}

// fingerprintLines breaks a colon-separated fingerprint ("aa:bb:…") into
// lines of 8 bytes, so the 32 bytes of a SHA-256 fingerprint read as four
// even lines in the narrow trust dialog.
func fingerprintLines(fp string) string {
	const perLine = 8
	parts := strings.Split(fp, ":")
	var lines []string
	for len(parts) > perLine {
		lines = append(lines, strings.Join(parts[:perLine], ":"))
		parts = parts[perLine:]
	}
	lines = append(lines, strings.Join(parts, ":"))
	return strings.Join(lines, "\n")
}

// transmitMode maps the transmission-mode setting to the engine's mode.
func transmitMode(v string) engine.TransmitMode {
	switch v {
	case "push-to-talk":
		return engine.TransmitPushToTalk
	case "continuous":
		return engine.TransmitContinuous
	}
	return engine.TransmitVoiceActivation
}

// listenerAttenuation maps the listener-attenuation setting to the engine.
func listenerAttenuation(v string) engine.Attenuation {
	switch v {
	case "talk":
		return engine.AttenuateTalk
	case "always":
		return engine.AttenuateAlways
	}
	return engine.AttenuateOff
}
