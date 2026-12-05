package gumble

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// Listen and StopListening send a UserState for the user's own session
// that only adds, respectively removes, the one channel.
func TestListenSendsUserState(t *testing.T) {
	client, packets := framingConn(t)
	self := &User{client: client, Session: 7}
	ch := &Channel{ID: 3}
	for _, tc := range []struct {
		name         string
		send         func()
		add, removed []uint32
	}{
		{"listen", func() { self.Listen(ch) }, []uint32{3}, nil},
		{"stop", func() { self.StopListening(ch) }, nil, []uint32{3}},
		{"stop several in one message", func() { self.StopListening(ch, &Channel{ID: 5}) }, nil, []uint32{3, 5}},
	} {
		tc.send()
		var p rawPacket
		select {
		case p = <-packets:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nothing sent", tc.name)
		}
		if p.pType != msgUserState {
			t.Fatalf("%s: packet type %d, want UserState", tc.name, p.pType)
		}
		var st MumbleProto.UserState
		if err := proto.Unmarshal(p.body, &st); err != nil {
			t.Fatal(err)
		}
		want := &MumbleProto.UserState{Session: proto.Uint32(7), ListeningChannelAdd: tc.add, ListeningChannelRemove: tc.removed}
		if !proto.Equal(&st, want) {
			t.Errorf("%s: sent %v, want %v", tc.name, &st, want)
		}
	}
}

// PermissionListen and PermissionResetUserContent are Mumble's bits
// (src/ACL.h).
func TestPermissionListenBit(t *testing.T) {
	if PermissionListen != 0x800 {
		t.Errorf("PermissionListen = %#x, want 0x800", int(PermissionListen))
	}
	if PermissionResetUserContent != 0x100000 {
		t.Errorf("PermissionResetUserContent = %#x, want 0x100000", int(PermissionResetUserContent))
	}
}

// Stopping no channel sends nothing.
func TestStopListeningNothing(t *testing.T) {
	client, packets := framingConn(t)
	self := &User{client: client, Session: 7}
	self.StopListening()
	self.Listen(&Channel{ID: 3})
	select {
	case p := <-packets:
		var st MumbleProto.UserState
		if err := proto.Unmarshal(p.body, &st); err != nil {
			t.Fatal(err)
		}
		if len(st.ListeningChannelRemove) != 0 || len(st.ListeningChannelAdd) != 1 {
			t.Errorf("first message %v, want only the Listen", &st)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing sent")
	}
}
