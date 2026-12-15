package engine

import (
	"math"

	"github.com/one337/murmel/internal/protocol/gumble"
)

// Attenuation is when voice heard only through listening to a channel is
// played quieter, as in the official client since Mumble 1.6.
type Attenuation int32

const (
	// AttenuateOff plays it at its own volume.
	AttenuateOff Attenuation = iota
	// AttenuateTalk plays it quieter while someone the user hears
	// directly speaks (see mixer.channelTalk).
	AttenuateTalk
	// AttenuateAlways plays it quieter all the time.
	AttenuateAlways
)

// SetListenerAttenuation sets when voice heard only through listening is
// played quieter, and by how many percent (clamped to 0–100).
func (e *Engine) SetListenerAttenuation(mode Attenuation, percent int) {
	factor := 1 - float64(max(0, min(100, percent)))/100
	e.attFactor.Store(math.Float64bits(factor))
	e.attMode.Store(int32(mode))
}

// listenedFactor is the factor for voice heard only through listening in
// the frame being mixed.
func (e *Engine) listenedFactor() float64 {
	switch Attenuation(e.attMode.Load()) {
	case AttenuateAlways:
	case AttenuateTalk:
		if !e.mix.channelTalk() {
			return 1
		}
	default:
		return 1
	}
	return math.Float64frombits(e.attFactor.Load())
}

// ownChannel is the set of the other users in self's channel.
func ownChannel(self *gumble.User) map[uint32]bool {
	if self == nil || self.Channel == nil {
		return nil
	}
	set := make(map[uint32]bool, len(self.Channel.Users))
	for session, u := range self.Channel.Users {
		if u != self {
			set[session] = true
		}
	}
	return set
}

// inChannel reports whether session is in the own channel.
func (e *Engine) inChannel(session uint32) bool {
	if set := e.peers.Load(); set != nil {
		return (*set)[session]
	}
	return false
}

// setPeers records the other users in self's channel; it runs where
// gumble's state may be read (client.Do, gumble listeners).
func (e *Engine) setPeers(self *gumble.User) {
	set := ownChannel(self)
	e.peers.Store(&set)
}
