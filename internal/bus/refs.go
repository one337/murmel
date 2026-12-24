package bus

import "github.com/one337/murmel/internal/protocol/gumble"

// Servers number users and channels, but not for good: the session of a
// user who left goes to somebody else, as does the ID of a removed channel,
// and another server uses the same numbers for its own. Whatever is asked
// of the server therefore carries a reference that no other user, channel
// or connection ever matches, and is sent only while it still holds.

// ServerRequest is an event that asks something of the server. Embedding
// ConnRef, ChannelRef or UserRef makes an event one.
type ServerRequest interface {
	Event
	Addressee
}

// Addressee is a connection, channel or user as the one who asks knew it.
type Addressee interface {
	// In reports whether client is the connection meant and still has the
	// channel or user. Call it with client's state held (Client.Do).
	In(client *gumble.Client) bool
}

// ConnRef means a connection (State.Conn).
type ConnRef struct{ Conn uint64 }

// In implements Addressee.
func (r ConnRef) In(client *gumble.Client) bool { return r.Conn != 0 && client.Serial == r.Conn }

// ChannelRef means a channel in one connection.
type ChannelRef struct {
	ChannelID     uint32
	ChannelSerial uint64
}

// Ref means c.
func (c ChannelInfo) Ref() ChannelRef { return ChannelRef{ChannelID: c.ID, ChannelSerial: c.Serial} }

// In implements Addressee.
func (r ChannelRef) In(client *gumble.Client) bool {
	ch := client.Channels[r.ChannelID]
	return ch != nil && r.ChannelSerial != 0 && ch.Serial == r.ChannelSerial
}

// Known reports whether st still has the channel.
func (r ChannelRef) Known(st State) bool {
	ch, ok := st.Channels[r.ChannelID]
	return ok && ch.Ref() == r
}

// UserRef means a user during one stay on a server.
type UserRef struct {
	Session    uint32
	UserSerial uint64
}

// Ref means u.
func (u UserInfo) Ref() UserRef { return UserRef{Session: u.Session, UserSerial: u.Serial} }

// In implements Addressee.
func (r UserRef) In(client *gumble.Client) bool {
	u := client.Users[r.Session]
	return u != nil && r.UserSerial != 0 && u.Serial == r.UserSerial
}

// Known reports whether st still has the user.
func (r UserRef) Known(st State) bool {
	u, ok := st.Users[r.Session]
	return ok && u.Ref() == r
}

// In implements Addressee: the user, and the channel if one is named.
func (r UserMoveRequested) In(client *gumble.Client) bool {
	return r.UserRef.In(client) && (!r.ToChannel || r.ChannelRef.In(client))
}

// In implements Addressee: one of the channels at least.
func (r ListeningStopRequested) In(client *gumble.Client) bool {
	for _, ch := range r.Channels {
		if ch.In(client) {
			return true
		}
	}
	return false
}
