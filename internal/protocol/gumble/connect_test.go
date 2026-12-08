package gumble

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"google.golang.org/protobuf/proto"
)

// newHandlerTestClient builds a client as DialContext does, waiting for
// ServerSync, on a pipe whose far end discards everything the client
// writes.
func newHandlerTestClient(t testing.TB) *Client {
	near, far := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, far) }()
	t.Cleanup(func() {
		_ = near.Close()
		_ = far.Close()
	})
	return newClient(near, NewConfig())
}

func marshal(t *testing.T, m proto.Message) []byte {
	t.Helper()
	b, err := proto.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// runHandler calls a message handler and fails the test if it panics or
// does not return.
func runHandler(t *testing.T, name string, handle func([]byte) error, data []byte) {
	t.Helper()
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		_ = handle(data)
	}()
	select {
	case p := <-done:
		if p != nil {
			t.Fatalf("%s panicked: %v", name, p)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not return", name)
	}
}

func TestRepeatedServerSync(t *testing.T) {
	c := newHandlerTestClient(t)
	msg := marshal(t, &MumbleProto.ServerSync{Session: proto.Uint32(1)})
	runHandler(t, "first ServerSync", c.handleServerSync, msg)
	runHandler(t, "second ServerSync", c.handleServerSync, msg)
	if err, ok := <-c.connect; err != nil || ok {
		t.Fatalf("Dial got %v (open %v), want a closed channel", err, ok)
	}
}

func TestRejectWithoutWaitingDial(t *testing.T) {
	c := newHandlerTestClient(t)
	reject := marshal(t, &MumbleProto.Reject{
		Type:   MumbleProto.Reject_ServerFull.Enum(),
		Reason: proto.String("full"),
	})
	runHandler(t, "first Reject", c.handleReject, reject)
	runHandler(t, "second Reject", c.handleReject, reject)
	err := <-c.connect
	if err == nil || err.Reason != "full" {
		t.Fatalf("Dial got %v, want the rejection", err)
	}
}

func TestRejectBeforeServerSyncWins(t *testing.T) {
	c := newHandlerTestClient(t)
	runHandler(t, "Reject", c.handleReject, marshal(t, &MumbleProto.Reject{Reason: proto.String("no")}))
	runHandler(t, "ServerSync", c.handleServerSync, marshal(t, &MumbleProto.ServerSync{}))
	if err := <-c.connect; err == nil || err.Reason != "no" {
		t.Fatalf("Dial got %v, want the rejection", err)
	}
}

func TestContextActionAddAndRemove(t *testing.T) {
	c := newHandlerTestClient(t)
	modify := func(op MumbleProto.ContextActionModify_Operation) []byte {
		return marshal(t, &MumbleProto.ContextActionModify{
			Action:    proto.String("act"),
			Text:      proto.String("Act"),
			Operation: op.Enum(),
		})
	}
	runHandler(t, "ContextActionModify Add", c.handleContextActionModify, modify(MumbleProto.ContextActionModify_Add))
	if ca := c.ContextActions["act"]; ca == nil || ca.Label != "Act" {
		t.Fatalf("after Add got %+v, want the action labelled Act", ca)
	}
	runHandler(t, "ContextActionModify Remove", c.handleContextActionModify, modify(MumbleProto.ContextActionModify_Remove))
	if ca, ok := c.ContextActions["act"]; ok {
		t.Fatalf("after Remove got %+v, want no action", ca)
	}
}

// lockFree fails unless the client's state lock can be taken.
func lockFree(t *testing.T, c *Client) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.volatile.Lock()
		defer c.volatile.Unlock()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the client's state lock is still held")
	}
}

// A UserState naming a channel or an actor the client does not know is
// dropped: the handler returns, the lock is free, and nothing changed. A
// new user acting on themselves is not such a case.
func TestUserStateWithUnknownReferences(t *testing.T) {
	for _, tc := range []struct {
		name    string
		msg     *MumbleProto.UserState
		created bool
	}{
		{"move to an unknown channel", &MumbleProto.UserState{Session: proto.Uint32(1), ChannelId: proto.Uint32(99)}, false},
		{"new user in an unknown channel", &MumbleProto.UserState{Session: proto.Uint32(2), ChannelId: proto.Uint32(99)}, false},
		{"unknown actor", &MumbleProto.UserState{Session: proto.Uint32(2), Actor: proto.Uint32(77)}, false},
		{"new user acting on themselves", &MumbleProto.UserState{Session: proto.Uint32(2), Actor: proto.Uint32(2)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newHandlerTestClient(t)
			runHandler(t, "root", c.handleChannelState, marshal(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(0)}))
			runHandler(t, "lobby", c.handleChannelState, marshal(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(1), Parent: proto.Uint32(0)}))
			runHandler(t, "user", c.handleUserState, marshal(t, &MumbleProto.UserState{Session: proto.Uint32(1), ChannelId: proto.Uint32(1)}))
			runHandler(t, tc.name, c.handleUserState, marshal(t, tc.msg))
			lockFree(t, c)
			if u := c.Users[1]; u == nil || u.Channel != c.Channels[1] || c.Channels[1].Users[1] != u {
				t.Errorf("user 1 is no longer in channel 1: %+v", u)
			}
			want := 1
			if tc.created {
				want = 2
			}
			if len(c.Users) != want || len(c.Channels[0].Users) != want-1 {
				t.Errorf("%d users, %d in the root channel; want %d, %d", len(c.Users), len(c.Channels[0].Users), want, want-1)
			}
		})
	}
}

// Before the server described the root channel, a UserState for a new
// user is dropped instead of leaving a user without a channel.
func TestUserStateBeforeTheRootChannel(t *testing.T) {
	c := newHandlerTestClient(t)
	runHandler(t, "UserState", c.handleUserState, marshal(t, &MumbleProto.UserState{Session: proto.Uint32(1)}))
	lockFree(t, c)
	if len(c.Users) != 0 {
		t.Errorf("users %v created without a root channel", c.Users)
	}
}

// FuzzHandleMessages feeds a sequence of server messages to the message
// handlers; none may panic or block. Each message is a type byte, a length
// byte and that many bytes of body.
func FuzzHandleMessages(f *testing.F) {
	f.Add([]byte{5, 2, 8, 1})                   // ServerSync
	f.Add([]byte{9, 2, 8, 1, 5, 2, 8, 1, 4, 0}) // UserState, ServerSync, Reject
	f.Fuzz(func(t *testing.T, in []byte) {
		c := newHandlerTestClient(t)
		for len(in) >= 2 {
			typ, n := int(in[0])%len(handlers), min(int(in[1]), len(in)-2)
			body := in[2 : 2+n]
			in = in[2+n:]
			handle := func(b []byte) error { return handlers[typ](c, b) }
			runHandler(t, fmt.Sprintf("message type %d", typ), handle, body)
		}
	})
}

// awaitClosed runs awaitSync on c after its read loop has ended, as when
// the server closed the connection right after its last message.
func awaitClosed(t *testing.T, c *Client) (*Client, error) {
	t.Helper()
	close(c.end)
	type result struct {
		client *Client
		err    error
	}
	done := make(chan result, 1)
	go func() {
		client, err := c.awaitSync(context.Background(), nil)
		done <- result{client, err}
	}()
	select {
	case r := <-done:
		return r.client, r.err
	case <-time.After(2 * time.Second):
		t.Fatal("Dial did not return")
		return nil, nil
	}
}

// A server that rejects the client and closes the connection right away
// gets its rejection reported, never the closed connection. Both are
// ready when Dial looks; repeated, so a random choice between them fails.
func TestRejectThenCloseReportsTheRejection(t *testing.T) {
	reject := marshal(t, &MumbleProto.Reject{
		Type:   MumbleProto.Reject_InvalidUsername.Enum(),
		Reason: proto.String("bad name"),
	})
	for i := range 100 {
		c := newHandlerTestClient(t)
		runHandler(t, "Reject", c.handleReject, reject)
		client, err := awaitClosed(t, c)
		var re *RejectError
		if client != nil || !errors.As(err, &re) || re.Type != RejectUserName {
			t.Fatalf("attempt %d: Dial returned a client: %t, error %v; want the rejection", i+1, client != nil, err)
		}
	}
}

// A server that syncs and closes the connection right away: when Dial sees
// both, the connection is reported as closed, never returned as connected.
func TestServerSyncThenCloseIsReportedAsClosed(t *testing.T) {
	sync := marshal(t, &MumbleProto.ServerSync{Session: proto.Uint32(1)})
	for i := range 100 {
		c := newHandlerTestClient(t)
		runHandler(t, "ServerSync", c.handleServerSync, sync)
		client, err := awaitClosed(t, c)
		if client != nil || err == nil || !strings.Contains(err.Error(), "closed by server during synchronization") {
			t.Fatalf("attempt %d: Dial returned a client: %t, error %v; want the closed connection", i+1, client != nil, err)
		}
	}
}

// A handler that fails on a message coming right after the sync, while
// Dial still waits: the connection ended before Dial returned, so Dial
// reports the server's data as the reason (the application does not
// connect again, see classify.go), not a client whose connection is gone.
func TestHandlerPanicDuringSyncFailsTheDial(t *testing.T) {
	panicky(t, msgTextMessage)
	sync := marshal(t, &MumbleProto.ServerSync{Session: proto.Uint32(1)})
	text := marshal(t, &MumbleProto.TextMessage{Message: proto.String("hi")})
	for i := range 100 {
		c := newHandlerTestClient(t)
		runHandler(t, "ServerSync", c.handleServerSync, sync)
		if c.handleMessage(msgTextMessage, text) {
			t.Fatal("the failing handler was not noticed")
		}
		client, err := awaitClosed(t, c)
		if client != nil || !errors.Is(err, ErrServerData) {
			t.Fatalf("attempt %d: Dial returned a client: %t, error %v; want ErrServerData", i+1, client != nil, err)
		}
	}
}

// A server that closes the connection before syncing or rejecting is
// reported as such.
func TestCloseBeforeServerSyncIsReported(t *testing.T) {
	c := newHandlerTestClient(t)
	client, err := awaitClosed(t, c)
	if client != nil || err == nil || !strings.Contains(err.Error(), "closed by server during synchronization") {
		t.Fatalf("Dial returned a client: %t, error %v; want the closed connection", client != nil, err)
	}
}
