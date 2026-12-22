package channeltree

import (
	"slices"

	"github.com/one337/murmel/internal/protocol/gumble"
)

// Context menu permissions, evaluated like the official client: channel
// actions against the local user's permissions in that channel; kick, ban
// and registering users against the root channel; server mute, deafen,
// priority speaker and move against the target user's channel. Unknown
// permissions (not yet answered by the server) count as not granted.

// superUserName is reserved by Mumble servers for the server
// administrator; nobody else can log in under it.
const superUserName = "SuperUser"

// channelPerm returns the local user's permissions in channel id and
// whether they are known. The SuperUser bypasses all ACLs, so the server
// never answers its permission queries for channels other than the root;
// like the official client, its root permissions apply everywhere.
func (m *treeModel) channelPerm(id uint32) (gumble.Permission, bool) {
	if n, ok := m.channels[id]; ok && n.info.Permissions != nil {
		return gumble.Permission(*n.info.Permissions), true
	}
	if m.isSuperUser() {
		return m.rootPerm(), true
	}
	return 0, false
}

func (m *treeModel) rootPerm() gumble.Permission {
	if n, ok := m.channels[0]; ok && n.info.Permissions != nil {
		return gumble.Permission(*n.info.Permissions)
	}
	return 0
}

// isSuperUser reports whether the local user is the server's SuperUser.
func (m *treeModel) isSuperUser() bool {
	self, ok := m.users[m.self]
	return ok && self.Name == superUserName && self.UserID == 0 &&
		m.rootPerm().Has(gumble.PermissionWrite)
}

func (m *treeModel) allowed(id uint32, perms ...gumble.Permission) bool {
	p, ok := m.channelPerm(id)
	if !ok {
		return false
	}
	return slices.ContainsFunc(perms, p.Has)
}

// channelMenuState is which channel menu entries are enabled, and which
// listen entry the menu shows.
type channelMenuState struct {
	join, createSub, edit, remove bool
	listenEntry                   listenEntry
	listen                        bool // the listen entry is enabled
}

// listenEntry is the channel menu's entry about listening in.
type listenEntry int

const (
	listenNone  listenEntry = iota
	listenStart             // "Listen"
	listenStop              // "Stop Listening"
)

func channelMenuPerms(m *treeModel, id uint32) channelMenuState {
	here := false
	if self, ok := m.users[m.self]; ok {
		here = self.Channel == id
	}
	write := m.allowed(id, gumble.PermissionWrite)
	st := channelMenuState{
		join:      !here && (m.allowed(id, gumble.PermissionEnter) || m.passwordMissing(id)),
		createSub: m.allowed(id, gumble.PermissionMakeChannel, gumble.PermissionMakeTemporaryChannel),
		edit:      write,
		remove:    write && id != 0, // the root channel cannot be removed
	}
	st.listenEntry, st.listen = listenMenu(m, id, here)
	return st
}

// listenMenu decides the channel menu's listen entry: stopping where one
// listens already (always possible); otherwise starting, on servers that
// support it and not in one's own channel. Unlike the other entries,
// starting stays enabled while the permissions are unknown: only a known
// lack of Listen greys it out, and a refusal from the server still shows
// in the chat. Where a password is missing (passwordMissing) starting
// stays enabled too.
func listenMenu(m *treeModel, id uint32, here bool) (listenEntry, bool) {
	switch {
	case m.hasSelf() && m.isListening(m.self, id):
		return listenStop, true
	case !m.listeners || here || !m.hasSelf():
		return listenNone, false
	}
	p, known := m.channelPerm(id)
	return listenStart, !known || p.Has(gumble.PermissionListen) || m.passwordMissing(id)
}

// passwordMissing reports whether the user may not enter the channel for
// want of its password or of the one of a channel above, which closes
// this one too: then the server grants nothing there, and joining or
// listening in asks for the password instead of being greyed out.
func (m *treeModel) passwordMissing(id uint32) bool {
	return m.passwordNeeded(id) || m.passwordNeededAbove(id)
}

// noEntry reports whether the server keeps the user out of the channel, by
// its own rules or by those of a channel above it that is closed too. The
// channel one is in is open, however one got there.
func (m *treeModel) noEntry(id uint32) bool {
	n, ok := m.channels[id]
	if !ok || m.hasSelf() && id == m.selfChannel() {
		return false
	}
	return n.info.PasswordNeeded || n.info.EnterDenied && m.passwordNeededAbove(id)
}

// passwordNeeded reports whether the user may not enter the channel for
// want of its own password.
func (m *treeModel) passwordNeeded(id uint32) bool {
	n, ok := m.channels[id]
	return ok && n.info.PasswordNeeded
}

// passwordNeededAbove reports whether the user may not enter one of the
// channels above this one for want of its password: that closes this one
// too, and the password opens it.
func (m *treeModel) passwordNeededAbove(id uint32) bool {
	for range m.channels { // no longer way up than there are channels
		n, ok := m.channels[id]
		if !ok || id == m.root {
			return false
		}
		id = n.info.ParentID
		if m.passwordNeeded(id) {
			return true
		}
	}
	return false
}

// userMenuState is which user menu entries are enabled.
type userMenuState struct {
	message, move, moveTo, mute, unsuppress, deafen, priority, kick, ban, register, stats bool
}

func userMenuPerms(m *treeModel, session uint32) userMenuState {
	u, ok := m.users[session]
	if !ok {
		return userMenuState{}
	}
	// Letting a suppressed user speak takes MuteDeafen in their channel,
	// also for oneself.
	unsuppress := u.Suppressed && m.allowed(u.Channel, gumble.PermissionMuteDeafen)
	if session == m.self {
		// Registering binds the account to the client certificate: not
		// possible without one, nor for the (already registered) SuperUser.
		return userMenuState{
			moveTo:     canDragUser(m, session),
			unsuppress: unsuppress,
			register: u.UserID == 0 && u.HasCertificate && !m.isSuperUser() &&
				m.allowed(0, gumble.PermissionRegisterSelf),
			stats: true,
		}
	}
	inMyChannel := false
	if self, ok := m.users[m.self]; ok {
		inMyChannel = self.Channel == u.Channel
	}
	muteDeafen := m.allowed(u.Channel, gumble.PermissionMuteDeafen)
	return userMenuState{
		message:    true,
		move:       !inMyChannel && m.allowed(u.Channel, gumble.PermissionMove),
		moveTo:     canDragUser(m, session),
		mute:       muteDeafen,
		unsuppress: unsuppress,
		deafen:     muteDeafen,
		priority:   muteDeafen,
		kick:       m.allowed(0, gumble.PermissionKick),
		ban:        m.allowed(0, gumble.PermissionBan),
		register:   u.UserID == 0 && u.HasCertificate && m.allowed(0, gumble.PermissionRegister),
		stats:      true,
	}
}

// permissionChannels lists the channels whose permissions a menu needs, so
// the tree can ask the server for the unknown ones.
func permissionChannels(m *treeModel, channel uint32, session uint32) []uint32 {
	ids := []uint32{0}
	if session != 0 {
		if u, ok := m.users[session]; ok {
			channel = u.Channel
		}
	}
	if channel != 0 {
		ids = append(ids, channel)
	}
	return ids
}

// Dragging users into channels follows the server's checks for a move
// (murmur's UserState handler):
//
//  1. moving someone else needs Move in that user's current channel;
//  2. in the target channel, Move for the one who moves, or Enter for the
//     one who is moved;
//  3. the target channel must not be full, unless the mover has Write
//     there.
//
// The Enter permission of another user is only known to the server, so a
// target without Move is a "maybe": the drop is allowed and the server
// decides (a refusal shows up in the chat). Dragging oneself joins the
// target channel, which needs no Move at all.

// dropVerdict is how a drop of a user on a channel will likely end.
type dropVerdict uint8

const (
	dropNo    dropVerdict = iota // the server will refuse, or nothing would change
	dropMaybe                    // depends on what the server knows
	dropYes                      // the local permissions allow it
)

// canDragUser reports whether session's drag handle is offered: always for
// oneself (to join a channel), for others with Move in their channel.
func canDragUser(m *treeModel, session uint32) bool {
	u, ok := m.users[session]
	if !ok {
		return false
	}
	return session == m.self || m.allowed(u.Channel, gumble.PermissionMove)
}

// dropTarget judges dropping session on channel.
func dropTarget(m *treeModel, session, channel uint32) dropVerdict {
	u, ok := m.users[session]
	n, ok2 := m.channels[channel]
	if !ok || !ok2 || u.Channel == channel || !canDragUser(m, session) {
		return dropNo
	}
	p, known := m.channelPerm(channel)
	if n.info.MaxUsers > 0 && len(n.users) >= int(n.info.MaxUsers) {
		if known && !p.Has(gumble.PermissionWrite) {
			return dropNo // full, and no Write to override the limit
		}
		if !known {
			return dropMaybe
		}
	}
	switch {
	case !known:
		return dropMaybe
	case p.Has(gumble.PermissionMove):
		return dropYes
	case session == m.self && p.Has(gumble.PermissionEnter):
		return dropYes
	default:
		// Someone else may still have Enter there; for oneself, a
		// password channel asks for the password after the refusal.
		return dropMaybe
	}
}
