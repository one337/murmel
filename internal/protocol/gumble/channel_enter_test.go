package gumble

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"google.golang.org/protobuf/proto"
)

// channelChangeRecorder records the type of every channel change event.
type channelChangeRecorder struct {
	eventRecorder
	mu    sync.Mutex
	types []ChannelChangeType
}

func (r *channelChangeRecorder) OnChannelChange(e *ChannelChangeEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.types = append(r.types, e.Type)
}

// A ChannelState sets whether the channel restricts entering and whether
// the client may enter it; only a real change is reported as
// ChannelChangeEnter, and a message without the fields keeps them.
func TestChannelStateEnter(t *testing.T) {
	c := newHandlerTestClient(t)
	rec := &channelChangeRecorder{}
	c.Config.Listeners.Attach(rec)
	runHandler(t, "root", c.handleChannelState, marshal(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(0)}))
	runHandler(t, "channel", c.handleChannelState, marshal(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), Parent: proto.Uint32(0)}))
	atomic.StoreUint32(&c.state, uint32(StateSynced))
	if ch := c.Channels[1]; ch.EnterRestricted || ch.EnterKnown {
		t.Fatalf("before the server said: restricted %v, known %v", ch.EnterRestricted, ch.EnterKnown)
	}

	for _, step := range []struct {
		name                   string
		msg                    *MumbleProto.ChannelState
		restricted, can, known bool
		changed                bool
	}{
		{"restricted, may not enter", &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), IsEnterRestricted: proto.Bool(true), CanEnter: proto.Bool(false)}, true, false, true, true},
		{"the same again", &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), IsEnterRestricted: proto.Bool(true), CanEnter: proto.Bool(false)}, true, false, true, false},
		{"other fields only", &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), Position: proto.Int32(3)}, true, false, true, false},
		{"a token lets the client in", &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), CanEnter: proto.Bool(true)}, true, true, true, true},
		{"the restriction removed", &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), IsEnterRestricted: proto.Bool(false)}, false, true, true, true},
	} {
		runHandler(t, step.name, c.handleChannelState, marshal(t, step.msg))
		lockFree(t, c)
		ch := c.Channels[1]
		if ch.EnterRestricted != step.restricted || ch.CanEnter != step.can || ch.EnterKnown != step.known {
			t.Errorf("%s: restricted %v, can enter %v, known %v", step.name, ch.EnterRestricted, ch.CanEnter, ch.EnterKnown)
		}
		rec.mu.Lock()
		got := len(rec.types) > 0 && rec.types[len(rec.types)-1].Has(ChannelChangeEnter)
		rec.types = nil
		rec.mu.Unlock()
		if got != step.changed {
			t.Errorf("%s: ChannelChangeEnter %v, want %v", step.name, got, step.changed)
		}
	}
}
