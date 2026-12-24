package bus

import (
	"maps"
	"sync"
)

// ConnectionState is the bus's view of the connection lifecycle.
type ConnectionState int

const (
	// StateDisconnected means there is no connection (also the initial
	// state before the first Connected event).
	StateDisconnected ConnectionState = iota
	// StateConnected means a server connection is established and synced.
	StateConnected
)

// State is an immutable snapshot of the bus-maintained world state. The
// channel/user tree is derivable: ChannelInfo.ParentID and UserInfo.Channel
// form the tree; users per channel are the UserInfo entries with that
// channel ID.
type State struct {
	Connection ConnectionState
	// Conn numbers the connection (see ConnRef), Server names its server;
	// zero while there is none.
	Conn        uint64
	Server      Server
	SelfSession uint32
	// LastError is the text of the most recent ConnectError ("" once a
	// subsequent Connected event arrives).
	LastError string
	Channels  map[uint32]ChannelInfo
	Users     map[uint32]UserInfo
	// MaxMessageLength and MaxImageMessageLength are the server's limits
	// for text (also channel descriptions) and for text with images, in
	// bytes; 0 while the server has not announced them.
	MaxMessageLength      int
	MaxImageMessageLength int
	// ChannelListeners is whether the server lets users listen in on
	// channels (see Connected).
	ChannelListeners bool
}

// PasswordMissing reports whether the local user may not enter channel id
// for want of its password or of the one of a channel above, which closes
// this one too.
func (st State) PasswordMissing(id uint32) bool {
	for range st.Channels { // no longer way up than there are channels
		ch, ok := st.Channels[id]
		if !ok {
			return false
		}
		if ch.PasswordNeeded {
			return true
		}
		if id == 0 {
			return false
		}
		id = ch.ParentID
	}
	return false
}

// store is the single-writer state store. The bus pump goroutine (fed by
// gumble events) is the only writer; readers take a snapshot, ideally from
// main-loop handlers.
type store struct {
	mu    sync.RWMutex
	state State
}

func newStore() *store {
	return &store{state: State{
		Channels: make(map[uint32]ChannelInfo),
		Users:    make(map[uint32]UserInfo),
	}}
}

// apply folds one event into the state. Connected carries the full initial
// channel/user tree because the fork suppresses channel/user events until the
// initial sync completes - the bridge seeds the tree from the client's maps
// when OnConnect fires. Disconnected drops the tree: the server state is gone.
// Unknown/derived-only events (VoiceActivity, LatencyStats, TextMessage,
// PermissionDenied) carry no world-state and are ignored.
func (s *store) apply(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch e := ev.(type) {
	case Connected:
		s.state.Connection = StateConnected
		s.state.Conn, s.state.Server = e.Conn, e.Server
		s.state.SelfSession = e.SelfSession
		s.state.ChannelListeners = e.ChannelListeners
		s.state.LastError = ""
		s.state.Channels = make(map[uint32]ChannelInfo, len(e.Channels))
		for _, ch := range e.Channels {
			if len(ch.Links) > 0 {
				ch.Links = append([]uint32(nil), ch.Links...)
			}
			s.state.Channels[ch.ID] = ch
		}
		s.state.Users = make(map[uint32]UserInfo, len(e.Users))
		for _, u := range e.Users {
			s.state.Users[u.Session] = u
		}
	case Disconnected:
		s.state.Connection = StateDisconnected
		s.state.Conn, s.state.Server = 0, Server{}
		s.state.Channels = make(map[uint32]ChannelInfo)
		s.state.Users = make(map[uint32]UserInfo)
		s.state.MaxMessageLength, s.state.MaxImageMessageLength = 0, 0
		s.state.ChannelListeners = false
	case ServerConfigUpdated:
		if e.MaxMessageLength != nil {
			s.state.MaxMessageLength = *e.MaxMessageLength
		}
		if e.MaxImageMessageLength != nil {
			s.state.MaxImageMessageLength = *e.MaxImageMessageLength
		}
	case ConnectError:
		s.state.Connection = StateDisconnected
		s.state.Conn, s.state.Server = 0, Server{}
		s.state.LastError = e.Text
	case ChannelAdded:
		s.putChannel(e.Channel)
	case ChannelRemoved:
		delete(s.state.Channels, e.ID)
	case ChannelUpdated:
		s.putChannel(e.Channel)
	case UserAdded:
		s.state.Users[e.User.Session] = e.User
	case UserRemoved:
		delete(s.state.Users, e.Session)
	case UserUpdated:
		s.state.Users[e.User.Session] = e.User
	}
}

func (s *store) putChannel(ch ChannelInfo) {
	if len(ch.Links) > 0 {
		ch.Links = append([]uint32(nil), ch.Links...)
	}
	s.state.Channels[ch.ID] = ch
}

// snapshot returns a deep copy; the caller may retain and mutate it freely.
func (s *store) snapshot() State {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := State{
		Connection:  s.state.Connection,
		Conn:        s.state.Conn,
		Server:      s.state.Server,
		SelfSession: s.state.SelfSession,
		LastError:   s.state.LastError,
		Channels:    make(map[uint32]ChannelInfo, len(s.state.Channels)),
		Users:       make(map[uint32]UserInfo, len(s.state.Users)),

		MaxMessageLength:      s.state.MaxMessageLength,
		MaxImageMessageLength: s.state.MaxImageMessageLength,
		ChannelListeners:      s.state.ChannelListeners,
	}
	for id, ch := range s.state.Channels {
		if len(ch.Links) > 0 {
			ch.Links = append([]uint32(nil), ch.Links...)
		}
		snap.Channels[id] = ch
	}
	maps.Copy(snap.Users, s.state.Users)
	return snap
}
