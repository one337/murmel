package connection

import (
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// The server tells that one listens to a channel: the window's bus learns
// it with the user. Asked to stop, the client tells the server about the
// channels it knows, and the bus learns that one no longer listens.
func TestGTKListeningReachesTheBusAndStops(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	var mu sync.Mutex
	var seen [][]uint32
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.UserUpdated) {
		if ev.User.Session == murmurSession && ev.Changed.Has(bus.UserChangeListening) {
			mu.Lock()
			seen = append(seen, ev.User.Listening)
			mu.Unlock()
		}
	}))
	last := func() (got []uint32, n int) {
		mu.Lock()
		defer mu.Unlock()
		if len(seen) == 0 {
			return nil, 0
		}
		return seen[len(seen)-1], len(seen)
	}

	c := s.connect(t, m)
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ListeningChannelAdd: []uint32{0}})
	waitUntil(t, "the bus to learn that one listens", func() bool { got, n := last(); return n == 1 && slices.Equal(got, []uint32{0}) })
	// The bus learns it from the connection before the controller has
	// taken the connection over; a request before that has no client.
	s.waitConnected(t)

	// A channel the client does not know (gone meanwhile) is left out.
	s.b.Emit(bus.ListeningStopRequested{Channels: []bus.ChannelRef{s.channel(99), s.channel(0)}})
	waitUntil(t, "the server to be asked to stop", func() bool { return slices.Equal(c.stoppedListening(), []uint32{0}) })
	waitUntil(t, "the bus to learn that one stopped", func() bool { got, n := last(); return n == 2 && len(got) == 0 })
}

// Asked to listen in on a channel, the client tells the server, and the
// bus learns that one listens.
func TestGTKListeningStarts(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	var mu sync.Mutex
	var listening []uint32
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.UserUpdated) {
		if ev.User.Session == murmurSession && ev.Changed.Has(bus.UserChangeListening) {
			mu.Lock()
			listening = ev.User.Listening
			mu.Unlock()
		}
	}))
	c := s.connect(t, m)
	waitUntil(t, "the server sync", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.synced })
	s.waitConnected(t)
	s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(0)})
	waitUntil(t, "the server to be asked to listen", func() bool { return slices.Equal(c.startedListening(), []uint32{0}) })
	waitUntil(t, "the bus to learn that one listens", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Equal(listening, []uint32{0})
	})
	if got := c.stoppedListening(); len(got) != 0 {
		t.Errorf("stopped listening to %v", got)
	}
}

// The window learns whether the server lets users listen in: since
// Mumble 1.4.0.
func TestGTKConnectedTellsIfListeningIsSupported(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		version uint32
		want    bool
	}{
		{1<<16 | 3<<8 | 255, false},
		{1<<16 | 4<<8, true},
	} {
		s := newSession(t)
		m := startMurmur(t)
		m.then(connMode{version: c.version})
		got := make(chan bool, 1)
		t.Cleanup(bus.Subscribe(s.b, func(ev bus.Connected) {
			select {
			case got <- ev.ChannelListeners:
			default:
			}
		}))
		s.connect(t, m)
		select {
		case v := <-got:
			if v != c.want {
				t.Errorf("version %#x: ChannelListeners %v, want %v", c.version, v, c.want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("version %#x: not connected", c.version)
		}
	}
}
