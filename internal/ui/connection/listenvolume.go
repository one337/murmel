package connection

import (
	"maps"
	"math"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// The volume of channels one listens in on. Servers since Mumble 1.5
// apply it to the voice they forward, keep it (across connections for
// registered users) and report it back; the client sends changes with a
// growing delay, as the official client does (ListenerVolumeSlider.cpp).
// With older servers the client applies it itself to voice it receives
// only through listening, for this connection only. All of this runs on
// the main loop.

// Delays in milliseconds between sending changes of one channel's volume:
// the first goes at once, each further one waits longer (25 ms more,
// doubled) up to listenSendMaxDelayMs; listenSendCalmMs after the last
// sending the delay starts again at zero.
const (
	listenSendMaxDelayMs uint = 1000
	listenSendCalmMs     uint = 3000
)

// listenVolumes is the controller's per-connection view of the volume of
// channels one listens in on.
type listenVolumes struct {
	self      uint32
	onServer  bool               // the server applies and keeps the volume (since 1.5)
	listening map[uint32]bool    // the channels one listens in on
	server    map[uint32]float64 // as the server reported it, by channel
	local     map[uint32]float64 // set here for servers before 1.5, by channel
	channels  map[uint32]uint32  // every user's channel, by session
	senders   map[uint32]*listenSender
	shown     map[uint32]float64 // last ListeningVolumesChanged
	gains     map[uint32]float64 // last ListenVolumesChanged
}

// listenSender spaces out sending one channel's volume.
type listenSender struct {
	value   float64
	cached  bool              // value was sent or is about to be
	pending glib.SourceHandle // the next sending, 0 if none
	calm    glib.SourceHandle // resets delay, 0 if none
	delayMs uint
}

func (c *Controller) subscribeListenVolume() {
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev bus.Connected) {
		c.stopListenSenders()
		c.listen = listenVolumes{self: ev.SelfSession, onServer: ev.ListeningVolumeOnServer}
		for _, u := range ev.Users {
			c.listenUser(u)
		}
		c.emitListenVolumes()
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, func(bus.Disconnected) {
		c.stopListenSenders()
		c.listen = listenVolumes{}
		c.emitListenVolumes()
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev bus.UserAdded) {
		c.listenUser(ev.User)
		c.emitListenVolumes()
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev bus.UserUpdated) {
		c.listenUser(ev.User)
		c.emitListenVolumes()
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev bus.UserRemoved) {
		delete(c.listen.channels, ev.Session)
		c.emitListenVolumes()
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, c.onListeningVolumeRequested)
}

// listenUser takes in a user's channel and, for oneself, the channels one
// listens in on and their volume on the server; a local volume of a
// channel one no longer listens to is forgotten.
func (c *Controller) listenUser(u bus.UserInfo) {
	l := &c.listen
	if l.channels == nil {
		l.channels = map[uint32]uint32{}
	}
	l.channels[u.Session] = u.Channel
	if u.Session != l.self || l.self == 0 {
		return
	}
	l.listening = map[uint32]bool{}
	for _, id := range u.Listening {
		l.listening[id] = true
	}
	l.server = maps.Clone(u.ListeningVolumes)
	for id := range l.local {
		if !l.listening[id] {
			delete(l.local, id)
		}
	}
}

func (c *Controller) onListeningVolumeRequested(ev bus.ListeningVolumeRequested) {
	l := &c.listen
	v := ev.Volume
	if !c.request(ev, func(*gumble.Client) {}) || !l.listening[ev.ChannelID] || !(v >= 0) || math.IsInf(v, 0) {
		return
	}
	if l.onServer {
		c.sendListeningVolume(ev.ChannelRef, v)
		return
	}
	if l.local == nil {
		l.local = map[uint32]float64{}
	}
	if v == 1 {
		delete(l.local, ev.ChannelID)
	} else {
		l.local[ev.ChannelID] = v
	}
	c.emitListenVolumes()
}

// sendListeningVolume sends channel's volume to the server after the
// sender's current delay; the same value again within a burst of changes
// is not sent twice.
func (c *Controller) sendListeningVolume(channel bus.ChannelRef, v float64) {
	l := &c.listen
	if l.senders == nil {
		l.senders = map[uint32]*listenSender{}
	}
	s := l.senders[channel.ChannelID]
	if s == nil {
		s = &listenSender{}
		l.senders[channel.ChannelID] = s
	}
	if s.cached && s.value == v {
		return
	}
	s.value, s.cached = v, true
	removeSource(&s.calm)
	removeSource(&s.pending)
	s.pending = glib.TimeoutAdd(s.delayMs, func() bool {
		s.pending = 0
		s.calm = glib.TimeoutAdd(listenSendCalmMs, func() bool {
			s.calm, s.delayMs, s.cached = 0, 0, false
			return false
		})
		value := float32(s.value)
		c.request(channel, func(client *gumble.Client) {
			if client.Self != nil {
				client.Self.SetListeningVolume(client.Channels[channel.ChannelID], value)
			}
		})
		return false
	})
	s.delayMs = min(listenSendMaxDelayMs, (s.delayMs+25)*2)
}

func removeSource(h *glib.SourceHandle) {
	if *h != 0 {
		glib.SourceRemove(*h)
		*h = 0
	}
}

func (c *Controller) stopListenSenders() {
	for _, s := range c.listen.senders {
		removeSource(&s.pending)
		removeSource(&s.calm)
	}
}

// emitListenVolumes tells the UI the volume of each channel one listens
// in on that is not 100 %, and the voice engine the volume of voice heard
// only through listening, by speaker (servers before 1.5); each only when
// it changed.
func (c *Controller) emitListenVolumes() {
	l := &c.listen
	src := l.local
	if l.onServer {
		src = l.server
	}
	shown := map[uint32]float64{}
	for id, v := range src {
		if l.listening[id] && v != 1 {
			shown[id] = v
		}
	}
	gains := map[uint32]float64{}
	if !l.onServer {
		for session, ch := range l.channels {
			if v, ok := shown[ch]; ok {
				gains[session] = v
			}
		}
	}
	if !maps.Equal(shown, l.shown) {
		l.shown = shown
		c.appBus.Emit(bus.ListeningVolumesChanged{Volumes: maps.Clone(shown)})
	}
	if !maps.Equal(gains, l.gains) {
		l.gains = gains
		c.appBus.Emit(bus.ListenVolumesChanged{Volumes: maps.Clone(gains)})
	}
}
