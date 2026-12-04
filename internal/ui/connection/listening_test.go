package connection

import (
	"slices"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// The server tells that one listens to a channel: the window's bus learns
// it with the user. Asked to stop, the client tells the server, and the
// bus learns that one no longer listens.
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

	s.b.Emit(bus.ListeningStopRequested{ChannelID: 0})
	waitUntil(t, "the server to be asked to stop", func() bool { return slices.Equal(c.stoppedListening(), []uint32{0}) })
	waitUntil(t, "the bus to learn that one stopped", func() bool { got, n := last(); return n == 2 && len(got) == 0 })
}
