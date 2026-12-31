package connection

import (
	"errors"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/secrets"
)

// Channel passwords are access tokens: the server checks all it was given
// against every channel. Those kept for the account go with the login; one
// typed at the prompt is kept, with "Remember Password", once it let the
// user in.

// newEntry is a saved connection for p's account (ok false: p has no valid
// address).
func (p *dialParams) newEntry() (entry settings.ServerEntry, ok bool) {
	host, portStr, err := net.SplitHostPort(p.addr)
	if err != nil {
		return entry, false
	}
	port, _ := strconv.Atoi(portStr)
	entry = settings.ServerEntry{Name: savedName(p.username, host, port), Host: host, Port: port, Username: p.username}
	if p.identity != nil {
		entry.IdentityID = p.identity.Meta.ID
	}
	return entry, true
}

// entryFor is the saved connection of p's account, or a new one for it.
func (c *Controller) entryFor(p *dialParams) (entry settings.ServerEntry, saved, ok bool) {
	entry, ok = p.newEntry()
	if !ok {
		return entry, false, false
	}
	for _, e := range c.settings.Servers() {
		if sameAccount(e, entry.Host, entry.Port, entry.Username) {
			return e, true, true
		}
	}
	return entry, false, true
}

// A connection whose user did not unlock the keyring (dialParams.refused)
// does not look into it again: some keyrings would ask each time. Saving
// still asks, and once something could be saved, the keyring is open and the
// connection looks into it again.

// connPasswords is where the controller keeps passwords; it notes for the
// current connection whether the user unlocked the keyring.
type connPasswords struct {
	secrets.Passwords
	c *Controller
}

// Unlock implements secrets.Store.
func (s connPasswords) Unlock() error { return s.note(s.Passwords.Unlock(), false) }

// Lookup implements secrets.Store.
func (s connPasswords) Lookup(k secrets.Key) (string, error) {
	pw, err := s.Passwords.Lookup(k)
	return pw, s.note(err, false)
}

// Channels implements secrets.Store.
func (s connPasswords) Channels(k secrets.Key) ([]secrets.ChannelPassword, error) {
	list, err := s.Passwords.Channels(k)
	return list, s.note(err, false)
}

// Save implements secrets.Store.
func (s connPasswords) Save(k secrets.Key, password string) error {
	return s.note(s.Passwords.Save(k, password), true)
}

// SaveChannels implements secrets.Store.
func (s connPasswords) SaveChannels(k secrets.Key, list []secrets.ChannelPassword) error {
	return s.note(s.Passwords.SaveChannels(k, list), true)
}

// note notes what a call returned (saved: it saved something), and returns
// it.
func (s connPasswords) note(err error, saved bool) error {
	refused := secrets.KindOf(err) == secrets.Refused
	if refused || err == nil && saved {
		s.c.mu.Lock()
		if s.c.lastDial != nil {
			s.c.lastDial.refused = refused
		}
		s.c.mu.Unlock()
	}
	return err
}

// keyringRefused reports whether the user did not unlock the keyring for the
// current connection.
func (c *Controller) keyringRefused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastDial != nil && c.lastDial.refused
}

// keyringOpened notes that passwords could be read: the current connection
// looks into the keyring again.
func (c *Controller) keyringOpened() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastDial != nil {
		c.lastDial.refused = false
	}
}

// channelsKept tells the current connection, if it is the account key's,
// which channel passwords are kept now.
func (c *Controller) channelsKept(key secrets.Key, list []secrets.ChannelPassword) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p := c.lastDial; p != nil && p.account == key {
		p.saved = list
	}
}

// refusedPassword is a kept channel password the server did not let the user
// into channel with, since Murmel started.
type refusedPassword struct {
	account           secrets.Key
	channel, password string
}

// noteRefused notes that none of the passwords kept for the account lets the
// user into channel.
func (c *Controller) noteRefused(channel string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.lastDial
	if p == nil {
		return
	}
	if c.refusedPasswords == nil {
		c.refusedPasswords = map[refusedPassword]bool{}
	}
	for _, s := range p.saved { // the server was given all of them
		c.refusedPasswords[refusedPassword{p.account, channel, s.Password}] = true
	}
}

// refusedIn returns the channels p, kept for account, is noted for but no
// longer opens.
func (c *Controller) refusedIn(account secrets.Key, p secrets.ChannelPassword) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var in []string
	for _, ch := range append(slices.Clone(p.Channels), p.Note) {
		if c.refusedPasswords[refusedPassword{account, ch, p.Password}] && !slices.Contains(in, ch) {
			in = append(in, ch)
		}
	}
	return in
}

// readChannels reads the channel passwords kept for p's account into its
// tokens; more says whether there are any the server was not given yet.
// Not on the main loop: the keyring may ask to be unlocked.
func (c *Controller) readChannels(p *dialParams) (more bool) {
	list, err := c.passwords.Channels(p.account)
	if err != nil {
		if !errors.Is(err, secrets.ErrNoKeyring) {
			slog.Info("keyring: channel passwords not read", "err", err)
		}
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p.saved = list
	for _, s := range list {
		more = p.addToken(s.Password) || more
	}
	return more
}

// addToken adds token to p's access tokens; false when they have it (the
// server does not tell upper from lower case). With c.mu held.
func (p *dialParams) addToken(token string) bool {
	if slices.ContainsFunc(p.tokens, func(t string) bool { return strings.EqualFold(t, token) }) {
		return false
	}
	p.tokens = append(p.tokens, token)
	return true
}

// keeps reports whether token is one of the passwords kept for the account.
// With c.mu held.
func (p *dialParams) keeps(token string) bool {
	return slices.ContainsFunc(p.saved, func(s secrets.ChannelPassword) bool { return strings.EqualFold(s.Password, token) })
}

// tryKept looks for passwords kept for the account that the server was not
// given at the login (they were not read then, or saved since) and asks
// again to be let into channel with them; without any, and where the user
// did not unlock the keyring, it runs ask. ask does not run when the
// connection ended or the user asked for another channel meanwhile. Main
// loop only.
func (c *Controller) tryKept(channel bus.ChannelRef, listen bool, ask func()) {
	c.mu.Lock()
	p := c.lastDial
	refused := p != nil && p.refused
	c.mu.Unlock()
	if p == nil || refused {
		ask()
		return
	}
	go func() {
		more := c.readChannels(p)
		glib.IdleAdd(func() bool {
			c.mu.Lock()
			last := c.lastRequest(listen)
			current := c.lastDial == p && *last == (joinAttempt{}) && channel.Known(c.appBus.State())
			var tokens []string
			if current && more {
				*last = joinAttempt{to: channel, at: time.Now(), kept: true}
				tokens = slices.Clone(p.tokens)
			}
			c.mu.Unlock()
			switch {
			case !current:
			case more:
				c.sendTokens(channel, tokens, listen)
			default:
				ask()
			}
			return false
		})
	}()
}

// lastRequest is the user's latest request to join a channel, or to listen
// in on one. With c.mu held.
func (c *Controller) lastRequest(listen bool) *joinAttempt {
	if listen {
		return &c.lastListen
	}
	return &c.lastJoin
}

// sendTokens gives the server the access tokens and joins channel or, with
// listen, listens in on it.
func (c *Controller) sendTokens(channel bus.ChannelRef, tokens []string, listen bool) {
	c.request(channel, func(client *gumble.Client) {
		client.Send(gumble.AccessTokens(tokens))
		switch ch := client.Channels[channel.ChannelID]; {
		case client.Self == nil:
		case listen:
			client.Self.Listen(ch)
		default:
			client.Self.Move(ch)
		}
	})
}

// refusedName is the channel whose kept password no longer lets the user
// into channelID: the channel itself or the closest one above it that a
// password was kept for ("" when there is none). The server does not say
// which password it wants; a name that several channels have tells nothing.
func (c *Controller) refusedName(channelID uint32) string {
	st := c.appBus.State()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastDial == nil {
		return ""
	}
	for range st.Channels {
		ch, ok := st.Channels[channelID]
		if !ok || channelID == 0 {
			return ""
		}
		kept := slices.ContainsFunc(c.lastDial.saved, func(s secrets.ChannelPassword) bool { return s.NotedFor(ch.Name) })
		if kept && oneOfAKind(st, ch.Name) {
			return ch.Name
		}
		channelID = ch.ParentID
	}
	return ""
}

// oneOfAKind reports whether only one channel of the server has this name.
func oneOfAKind(st bus.State, name string) bool {
	n := 0
	for _, ch := range st.Channels {
		if ch.Name == name {
			n++
		}
	}
	return n == 1
}

// onOwnChannels keeps a password typed at the prompt once the server let
// the user into the channel with it, or listen in on it.
func (c *Controller) onOwnChannels(ev bus.UserUpdated) {
	joined, listens := ev.Changed.Has(bus.UserChangeChannel), ev.Changed.Has(bus.UserChangeListening)
	if !joined && !listens {
		return
	}
	st := c.appBus.State()
	if ev.User.Session != st.SelfSession {
		return
	}
	if joined {
		c.returned()
		c.linkFollowed(ev.User.Channel)
		c.passwordAccepted(st, false, func(id uint32) bool { return ev.User.Channel == id })
	}
	if listens {
		c.passwordAccepted(st, true, func(id uint32) bool { return slices.Contains(ev.User.Listening, id) })
	}
}

// linkFollowed tells that the user entered the channel of a link, if that
// is the answer to following it: they may also have been moved there after
// the server refused them.
func (c *Controller) linkFollowed(channelID uint32) {
	c.mu.Lock()
	to := c.linked
	c.linked = bus.ChannelRef{}
	followed := to.ChannelID == channelID && c.lastJoin.to == to && time.Since(c.lastJoin.at) < joinPromptWindow
	c.mu.Unlock()
	if followed && to != (bus.ChannelRef{}) {
		c.appBus.Emit(bus.LinkFollowed{ChannelRef: to})
	}
}

// passwordAccepted keeps the password of the latest request if it is to be
// remembered and in says that the user is now where they asked to be.
func (c *Controller) passwordAccepted(st bus.State, listen bool, in func(id uint32) bool) {
	c.mu.Lock()
	last, p := c.lastRequest(listen), c.lastDial
	a := *last
	if p == nil || a.token == "" || !a.remember || !a.to.Known(st) || !in(a.to.ChannelID) || time.Since(a.at) >= joinPromptWindow {
		c.mu.Unlock()
		return
	}
	last.remember = false
	c.mu.Unlock()
	entry, saved, ok := c.entryFor(p)
	if !ok {
		return
	}
	if !saved {
		c.saveServerEntry(entry)
	}
	name := a.keepFor
	if name == "" {
		name = st.Channels[a.to.ChannelID].Name
	}
	c.mu.Lock()
	maps.DeleteFunc(c.refusedPasswords, func(r refusedPassword, _ bool) bool {
		return r.account == accountOf(entry) && r.channel == name && strings.EqualFold(r.password, a.token)
	})
	c.mu.Unlock()
	c.keepChannelPassword(p, accountOf(entry), a.token, name, oneOfAKind(st, name))
}

// keepChannelPassword stores password for the account key with a note of
// the channel it is for; with replace in the place of another one noted
// for it. A failure is reported; one the keyring refused can be retried
// from there.
func (c *Controller) keepChannelPassword(p *dialParams, key secrets.Key, password, channel string, replace bool) {
	go func() {
		list, err := c.changeChannels(key, func(list []secrets.ChannelPassword) []secrets.ChannelPassword {
			return secrets.NoteChannel(list, password, channel, replace)
		})
		if err != nil {
			slog.Info("keyring: channel password not saved", "err", err)
			if text := passwordProblem(err, false); text != "" {
				ev := bus.PasswordProblem{Text: text}
				if saveRetryable(err) {
					ev.Retry = func() { c.keepChannelPassword(p, key, password, channel, replace) }
				}
				c.appBus.Emit(ev)
			}
			return
		}
		slog.Info("channel password remembered")
		c.mu.Lock()
		p.saved = list
		c.mu.Unlock()
	}()
}

// changeChannels changes the channel passwords kept for the account key
// and returns the new ones. They are only written after the old ones could
// be read, so none is lost while the keyring is locked. Not on the main
// loop.
func (c *Controller) changeChannels(key secrets.Key, change func([]secrets.ChannelPassword) []secrets.ChannelPassword) ([]secrets.ChannelPassword, error) {
	c.channelsMu.Lock()
	defer c.channelsMu.Unlock()
	if err := c.passwords.Unlock(); err != nil {
		return nil, err
	}
	list, err := c.passwords.Channels(key)
	if err != nil {
		return nil, err
	}
	list = change(list)
	return list, c.passwords.SaveChannels(key, list)
}
