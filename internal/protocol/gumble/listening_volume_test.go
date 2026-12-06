package gumble

import (
	"math"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// SetListeningVolume sends a UserState for the user's own session with
// only the channel and its volume factor.
func TestSetListeningVolumeSendsUserState(t *testing.T) {
	client, packets := framingConn(t)
	self := &User{client: client, Session: 7}
	for _, factor := range []float32{0.5, 1, 1.75} {
		self.SetListeningVolume(&Channel{ID: 3}, factor)
		var p rawPacket
		select {
		case p = <-packets:
		case <-time.After(5 * time.Second):
			t.Fatalf("%v: nothing sent", factor)
		}
		if p.pType != msgUserState {
			t.Fatalf("%v: packet type %d, want UserState", factor, p.pType)
		}
		var st MumbleProto.UserState
		if err := proto.Unmarshal(p.body, &st); err != nil {
			t.Fatal(err)
		}
		want := &MumbleProto.UserState{Session: proto.Uint32(7), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{
			{ListeningChannel: proto.Uint32(3), VolumeAdjustment: proto.Float32(factor)},
		}}
		if !proto.Equal(&st, want) {
			t.Errorf("%v: sent %v, want %v", factor, &st, want)
		}
	}
}

// volumeOf is the listening volume of channel id as user u knows it.
func volumeOf(c *Client, u *User, id uint32) (float32, bool) {
	return u.ListeningVolume(c.Channels[id])
}

// A UserState carries the volume of channels the own user listens to: it
// is kept for the own user only, for known channels and valid factors,
// and a real change is reported as UserChangeListeningVolume. Stopping to
// listen and a removed channel drop it.
func TestUserStateListeningVolume(t *testing.T) {
	c := newHandlerTestClient(t)
	rec := &userChangeRecorder{}
	c.Config.Listeners.Attach(rec)
	for _, id := range []uint32{0, 1, 2} {
		ch := &MumbleProto.ChannelState{ChannelId: proto.Uint32(id)}
		if id != 0 {
			ch.Parent = proto.Uint32(0)
		}
		runHandler(t, "channel", c.handleChannelState, marshal(t, ch))
	}
	for _, s := range []uint32{1, 2} {
		runHandler(t, "user", c.handleUserState, marshal(t, &MumbleProto.UserState{Session: proto.Uint32(s), ChannelId: proto.Uint32(0), Name: proto.String("u"), ListeningChannelAdd: []uint32{1, 2}}))
	}
	c.Self = c.Users[1]
	atomic.StoreUint32(&c.state, uint32(StateSynced))
	vol := func(id uint32, v float32) *MumbleProto.UserState_VolumeAdjustment {
		return &MumbleProto.UserState_VolumeAdjustment{ListeningChannel: proto.Uint32(id), VolumeAdjustment: proto.Float32(v)}
	}

	if v, ok := volumeOf(c, c.Self, 1); ok || v != 1 {
		t.Errorf("before any report: %v, %v; want 1, false", v, ok)
	}
	for _, step := range []struct {
		name    string
		msg     *MumbleProto.UserState
		session uint32
		channel uint32
		want    float32
		known   bool
		changed bool
	}{
		{"own volume", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(1, 0.5)}}, 1, 1, 0.5, true, true},
		{"the same again", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(1, 0.5)}}, 1, 1, 0.5, true, false},
		{"above 200 %", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(2, 3.16)}}, 1, 2, 3.16, true, true},
		{"another user's", &MumbleProto.UserState{Session: proto.Uint32(2), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(1, 0.25)}}, 2, 1, 1, false, false},
		{"an unknown channel and a known one", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(99, 0.3), vol(1, 0.75)}}, 1, 1, 0.75, true, true},
		{"not a number", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(1, float32(math.NaN()))}}, 1, 1, 0.75, true, false},
		{"negative", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(1, -1)}}, 1, 1, 0.75, true, false},
		{"infinite", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{vol(1, float32(math.Inf(1)))}}, 1, 1, 0.75, true, false},
		{"without a factor", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningVolumeAdjustment: []*MumbleProto.UserState_VolumeAdjustment{{ListeningChannel: proto.Uint32(1)}}}, 1, 1, 0.75, true, false},
		{"stop listening", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningChannelRemove: []uint32{1}}, 1, 1, 1, false, false},
	} {
		runHandler(t, step.name, c.handleUserState, marshal(t, step.msg))
		lockFree(t, c)
		v, ok := volumeOf(c, c.Users[step.session], step.channel)
		if v != step.want || ok != step.known {
			t.Errorf("%s: volume %v (%v), want %v (%v)", step.name, v, ok, step.want, step.known)
		}
		if got := rec.last(t).Has(UserChangeListeningVolume); got != step.changed {
			t.Errorf("%s: UserChangeListeningVolume %v, want %v", step.name, got, step.changed)
		}
	}

	if _, ok := c.Self.listeningVolume[99]; ok {
		t.Error("the volume of an unknown channel was kept")
	}

	ch2 := c.Channels[2]
	runHandler(t, "remove channel 2", c.handleChannelRemove, marshal(t, &MumbleProto.ChannelRemove{ChannelId: proto.Uint32(2)}))
	lockFree(t, c)
	if v, ok := c.Self.ListeningVolume(ch2); ok || v != 1 {
		t.Errorf("after the channel went: %v, %v; want 1, false", v, ok)
	}
}

// The server applies the listening volume itself since Mumble 1.5.
func TestServerAppliesListeningVolume(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    ServerVersion
		want bool
	}{
		{"before the Version message", ServerVersion{}, false},
		{"1.4.287", server14, false},
		{"1.5.939", server15, true},
		{"1.6.870", server16, true},
	} {
		c := withServerVersion(&Client{}, tc.v)
		if got := c.ServerAppliesListeningVolume(); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
