package gumble

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"google.golang.org/protobuf/proto"
)

// userChangeRecorder records the type of every user change event.
type userChangeRecorder struct {
	eventRecorder
	mu    sync.Mutex
	types []UserChangeType
}

func (r *userChangeRecorder) OnUserChange(e *UserChangeEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.types = append(r.types, e.Type)
}

func (r *userChangeRecorder) last(t *testing.T) UserChangeType {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.types) == 0 {
		t.Fatal("no user change event")
	}
	return r.types[len(r.types)-1]
}

func listeningIDs(u *User) []uint32 {
	var ids []uint32
	for _, c := range u.ListeningChannels() {
		ids = append(ids, c.ID)
	}
	return ids
}

// A UserState adds and removes the channels a user listens to; an unknown
// channel is skipped while the rest of the message applies, and only a
// real change is reported as UserChangeListening. A removed channel is no
// longer listened to.
func TestUserStateListening(t *testing.T) {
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
	runHandler(t, "user", c.handleUserState, marshal(t, &MumbleProto.UserState{Session: proto.Uint32(1), ChannelId: proto.Uint32(0), Name: proto.String("bob")}))
	atomic.StoreUint32(&c.state, uint32(StateSynced))

	for _, step := range []struct {
		name    string
		msg     *MumbleProto.UserState
		want    []uint32
		changed bool
	}{
		{"start listening", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningChannelAdd: []uint32{1}}, []uint32{1}, true},
		{"the same again", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningChannelAdd: []uint32{1}}, []uint32{1}, false},
		{"an unknown channel and a known one", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningChannelAdd: []uint32{99, 2}, Name: proto.String("bobby")}, []uint32{1, 2}, true},
		{"stop listening", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningChannelRemove: []uint32{1}}, []uint32{2}, true},
		{"stop where not listening", &MumbleProto.UserState{Session: proto.Uint32(1), ListeningChannelRemove: []uint32{1}, Recording: proto.Bool(true)}, []uint32{2}, false},
	} {
		runHandler(t, step.name, c.handleUserState, marshal(t, step.msg))
		lockFree(t, c)
		u := c.Users[1]
		if got := listeningIDs(u); !slices.Equal(got, step.want) {
			t.Errorf("%s: listening to %v, want %v", step.name, got, step.want)
		}
		if got := rec.last(t).Has(UserChangeListening); got != step.changed {
			t.Errorf("%s: UserChangeListening %v, want %v", step.name, got, step.changed)
		}
	}
	if u := c.Users[1]; u.Name != "bobby" || !u.Recording {
		t.Errorf("the rest of the messages did not apply: name %q, recording %v", u.Name, u.Recording)
	}

	runHandler(t, "remove channel 2", c.handleChannelRemove, marshal(t, &MumbleProto.ChannelRemove{ChannelId: proto.Uint32(2)}))
	lockFree(t, c)
	if got := listeningIDs(c.Users[1]); len(got) != 0 {
		t.Errorf("after the channel went: listening to %v, want none", got)
	}
}

// ListeningChannels is ordered by channel ID and a copy.
func TestListeningChannelsOrder(t *testing.T) {
	u := &User{listening: map[uint32]*Channel{}}
	for _, id := range []uint32{7, 3, 5} {
		u.listening[id] = &Channel{ID: id}
	}
	got := listeningIDs(u)
	if !slices.Equal(got, []uint32{3, 5, 7}) {
		t.Fatalf("ListeningChannels %v, want [3 5 7]", got)
	}
	u.ListeningChannels()[0] = nil
	if got := listeningIDs(u); !slices.Equal(got, []uint32{3, 5, 7}) {
		t.Errorf("changing the result changed the user: %v", got)
	}
}
