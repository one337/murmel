package connection

import (
	"maps"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// lastOf records the last event of type T on b and how many there were.
func lastOf[T bus.Event](t *testing.T, b *bus.Bus) func() (T, int) {
	var mu sync.Mutex
	var last T
	n := 0
	t.Cleanup(bus.Subscribe(b, func(ev T) {
		mu.Lock()
		last, n = ev, n+1
		mu.Unlock()
	}))
	return func() (T, int) {
		mu.Lock()
		defer mu.Unlock()
		return last, n
	}
}

// listenVolumeAdjustment is a UserState that reports channel's listening
// volume for the own user, as murmur sends it.
func listenVolumeAdjustment(channel uint32, v float32) *MumbleProto.UserState {
	return &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{
		{ListeningChannel: proto.Uint32(channel), VolumeAdjustment: proto.Float32(v)},
	}}
}

// With a server since Mumble 1.5 the volume the server reports reaches
// the window; a change goes to the server at once, further changes in a
// burst wait and only the last one is sent; the same value again is not
// sent. A channel one does not listen to is left alone. The voice engine
// gets no volumes of its own, also not for Bob in the channel: the server
// applies them.
func TestGTKListeningVolumeGoesToTheServer(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	shown := lastOf[bus.ListeningVolumesChanged](t, s.b)
	gains := lastOf[bus.ListenVolumesChanged](t, s.b)

	c := s.connect(t, m)
	c.send(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), Parent: proto.Uint32(0), Name: proto.String("Side")})
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(2), Name: proto.String("Bob"), ChannelId: proto.Uint32(0)})
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ListeningChannelAdd: []uint32{0}})
	c.send(t, listenVolumeAdjustment(0, 0.3))
	waitUntil(t, "the reported volume to reach the window", func() bool {
		ev, _ := shown()
		return maps.Equal(ev.Volumes, map[uint32]float64{0: float64(float32(0.3))})
	})

	s.b.Emit(bus.ListeningVolumeRequested{ChannelRef: s.channel(1), Volume: 0.5})
	s.b.Emit(bus.ListeningVolumeRequested{ChannelRef: s.channel(0), Volume: 0.5})
	waitUntil(t, "the first change to be sent", func() bool { return len(c.listenVolumes()) == 1 })
	start := time.Now()
	for _, v := range []float64{0.6, 0.7, 0.8} {
		s.b.Emit(bus.ListeningVolumeRequested{ChannelRef: s.channel(0), Volume: v})
	}
	waitUntil(t, "the last change of the burst to be sent", func() bool { return len(c.listenVolumes()) == 2 })
	if waited := time.Since(start); waited < 100*time.Millisecond {
		t.Errorf("the burst was sent after %v, want it held back", waited)
	}
	s.b.Emit(bus.ListeningVolumeRequested{ChannelRef: s.channel(0), Volume: 0.8})
	time.Sleep(1500 * time.Millisecond)
	got := c.listenVolumes()
	want := []listenVolumeSent{{0, 0.5}, {0, 0.8}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("sent %v, want %v", got, want)
	}
	waitUntil(t, "the window to show the server's value", func() bool {
		ev, _ := shown()
		return maps.Equal(ev.Volumes, map[uint32]float64{0: float64(float32(0.8))})
	})
	if _, n := gains(); n != 0 {
		t.Errorf("the voice engine got %d volume events, want none", n)
	}
}

// With a server before Mumble 1.5 the volume stays here: nothing goes to
// the server, the window shows it, and the voice engine plays the users in
// that channel at it, following them as they move. Stopping to listen
// forgets it.
func TestGTKListeningVolumeStaysLocalOnOlderServers(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	m := startMurmur(t)
	m.then(connMode{version: 1<<16 | 4<<8})
	shown := lastOf[bus.ListeningVolumesChanged](t, s.b)
	gains := lastOf[bus.ListenVolumesChanged](t, s.b)

	c := s.connect(t, m)
	c.send(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), Parent: proto.Uint32(0), Name: proto.String("Side")})
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(2), Name: proto.String("Bob"), ChannelId: proto.Uint32(1)})
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ListeningChannelAdd: []uint32{1}})
	waitUntil(t, "Bob to be known", func() bool {
		ok := false
		onMain(func() { _, ok = s.ctrl.listen.channels[2]; ok = ok && s.ctrl.listen.listening[1] })
		return ok
	})

	s.b.Emit(bus.ListeningVolumeRequested{ChannelRef: s.channel(1), Volume: 0.25})
	waitUntil(t, "the window to show the volume", func() bool {
		ev, _ := shown()
		return maps.Equal(ev.Volumes, map[uint32]float64{1: 0.25})
	})
	waitUntil(t, "the engine to play Bob at it", func() bool {
		ev, _ := gains()
		return maps.Equal(ev.Volumes, map[uint32]float64{2: 0.25})
	})

	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(2), ChannelId: proto.Uint32(0)})
	waitUntil(t, "Bob to leave the volume behind", func() bool {
		ev, n := gains()
		return n >= 2 && len(ev.Volumes) == 0
	})
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(2), ChannelId: proto.Uint32(1)})
	waitUntil(t, "Bob to be played at it again", func() bool {
		ev, _ := gains()
		return maps.Equal(ev.Volumes, map[uint32]float64{2: 0.25})
	})

	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ListeningChannelRemove: []uint32{1}})
	waitUntil(t, "the volume to be forgotten", func() bool {
		ev, n := shown()
		g, _ := gains()
		return n >= 2 && len(ev.Volumes) == 0 && len(g.Volumes) == 0
	})
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ListeningChannelAdd: []uint32{1}})
	time.Sleep(300 * time.Millisecond)
	if ev, _ := shown(); len(ev.Volumes) != 0 {
		t.Errorf("listening again shows %v, want 100 %%", ev.Volumes)
	}
	if got := c.listenVolumes(); len(got) != 0 {
		t.Errorf("sent %v to a 1.4 server, want nothing", got)
	}
}
