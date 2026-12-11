package bus

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// syncIdleAdd runs dispatch inline on the pump goroutine, so tests can
// synchronize by waiting for the handler of the event they emitted.
func syncIdleAdd(f func() bool) { f() }

func testBus(idleAdd func(f func() bool)) *Bus {
	return newBus(idleAdd, slog.Default())
}

// signal returns a bus plus a channel carrying every dispatched event of
// type T. Waiting on the channel synchronizes the test with the pump (FIFO:
// when event N is observed, all earlier events are already folded).
func signal[T Event](t *testing.T, b *Bus) (received chan T, unsubscribe func()) {
	t.Helper()
	ch := make(chan T, 1024)
	unsub := Subscribe(b, func(ev T) { ch <- ev })
	return ch, unsub
}

func waitEvent[T Event](t *testing.T, ch chan T, what string) T {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatalf("event %s not dispatched within timeout", what)
		return *new(T)
	}
}

// waitCond polls until cond holds; the pump consumes the event channel
// asynchronously, so assertions right after Emit must go through this.
func waitCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("condition not reached within timeout: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestStateFoldAndSnapshotDeepCopy(t *testing.T) {
	b := testBus(syncIdleAdd)
	defer b.Close()

	chConn, unsubConn := signal[Connected](t, b)
	defer unsubConn()
	chCh, unsubCh := signal[ChannelUpdated](t, b)
	defer unsubCh()
	chUsr, unsubUsr := signal[UserRemoved](t, b)
	defer unsubUsr()
	chDisc, unsubDisc := signal[Disconnected](t, b)
	defer unsubDisc()
	chErr, unsubErr := signal[ConnectError](t, b)
	defer unsubErr()

	br := 72000
	b.Emit(Connected{
		SelfSession: 7,
		Welcome:     "hi",
		MaxBitrate:  &br,
		Channels: []ChannelInfo{
			{ID: 1, Name: "root"},
			{ID: 2, ParentID: 1, Name: "lounge", Links: []uint32{3, 4}},
		},
		Users: []UserInfo{{Session: 7, Channel: 1, Name: "me", SelfMuted: true}},
	})
	waitEvent[Connected](t, chConn, "Connected")

	s1 := b.State()
	if s1.Connection != StateConnected || s1.SelfSession != 7 || s1.LastError != "" {
		t.Fatalf("state after connect = %+v", s1)
	}
	if len(s1.Channels) != 2 || len(s1.Users) != 1 {
		t.Fatalf("seeded tree missing: %d channels, %d users", len(s1.Channels), len(s1.Users))
	}
	lounge := s1.Channels[2]
	if lounge.ParentID != 1 || len(lounge.Links) != 2 || lounge.Links[0] != 3 || lounge.Links[1] != 4 {
		t.Fatalf("channel snapshot wrong: %+v", lounge)
	}
	if u := s1.Users[7]; u.Name != "me" || !u.SelfMuted || u.Channel != 1 {
		t.Fatalf("user snapshot wrong: %+v", u)
	}

	s1.Channels[2].Links[0] = 99
	delete(s1.Channels, 1)
	delete(s1.Users, 7)

	s2 := b.State()
	if s2.Channels[2].Links[0] != 3 || len(s2.Channels) != 2 {
		t.Fatalf("snapshot aliases store: %+v", s2.Channels[2])
	}
	if _, ok := s2.Users[7]; !ok {
		t.Fatal("deleting from snapshot must not touch the store")
	}

	b.Emit(UserRemoved{Session: 7})
	waitEvent[UserRemoved](t, chUsr, "UserRemoved")
	if _, ok := b.State().Users[7]; ok {
		t.Fatal("removed user still in state")
	}

	b.Emit(Disconnected{Reason: DisconnectKicked, Text: "bye"})
	waitEvent[Disconnected](t, chDisc, "Disconnected")
	s3 := b.State()
	if s3.Connection != StateDisconnected || len(s3.Channels) != 0 || len(s3.Users) != 0 {
		t.Fatalf("disconnect must clear the world state: %+v", s3)
	}

	b.Emit(ConnectError{Reason: RejectServerFull, Text: "full"})
	waitEvent[ConnectError](t, chErr, "ConnectError")
	if s4 := b.State(); s4.LastError != "full" {
		t.Fatalf("LastError = %q, want %q", s4.LastError, "full")
	}

	b.Emit(ChannelUpdated{Channel: ChannelInfo{ID: 9, Name: "x"}})
	waitEvent[ChannelUpdated](t, chCh, "ChannelUpdated")
	if s5 := b.State(); len(s5.Channels) != 1 {
		t.Fatalf("channel update after disconnect folded: %+v", s5.Channels)
	}
}

// TestEventCopyNoAliasWithStore pins the store's side of the copy contract:
// folding an event into the store never aliases the emitter's payload, and
// snapshots never alias the store. (Zero-copy handler delivery is intended;
// the bridge is what copies fork data, per the bridge tests.)
func TestEventCopyNoAliasWithStore(t *testing.T) {
	b := testBus(syncIdleAdd)
	defer b.Close()

	ch, unsub := signal[ChannelAdded](t, b)
	defer unsub()

	links := []uint32{5, 6}
	b.Emit(ChannelAdded{Channel: ChannelInfo{ID: 3, Name: "ch", Links: links}})
	waitEvent[ChannelAdded](t, ch, "ChannelAdded")

	links[0] = 99
	if st := b.State(); st.Channels[3].Links[0] != 5 {
		t.Fatalf("store aliases emitter payload: %+v", st.Channels[3])
	}
	st := b.State()
	st.Channels[3].Links[1] = 99
	if b.State().Channels[3].Links[1] != 6 {
		t.Fatal("snapshot aliases store Links slice")
	}
}

// While the pump is held up (the main loop is busy), Emit still returns at
// once and keeps every event: a burst of 10000 is dispatched in full and in
// emit order once the pump goes on.
func TestEmitNeverWaitsNorDrops(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var mu sync.Mutex
	var order []uint32
	idleAdd := func(f func() bool) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		f()
	}
	b := testBus(idleAdd)
	defer b.Close()
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	defer free() // before Close, also when the test fails early
	unsub := Subscribe(b, func(ev UserUpdated) {
		mu.Lock()
		order = append(order, ev.User.Session)
		mu.Unlock()
	})
	defer unsub()

	b.Emit(UserUpdated{User: UserInfo{Session: 0}})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("pump never reached idleAdd")
	}
	const n = 10000
	start := time.Now()
	for i := 1; i <= n; i++ {
		b.Emit(UserUpdated{User: UserInfo{Session: uint32(i)}})
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("%d Emit calls took %v with the pump held up: Emit waited", n, d)
	}
	b.mu.Lock()
	queued := len(b.queue)
	b.mu.Unlock()
	if queued != n {
		t.Fatalf("%d events queued while the pump is held up, want %d", queued, n)
	}
	free()
	b.Close()
	if len(order) != n+1 {
		t.Fatalf("dispatched %d events, want %d", len(order), n+1)
	}
	for i, s := range order {
		if s != uint32(i) {
			t.Fatalf("event %d dispatched as number %d: order lost", s, i)
		}
	}
}

// Events of several goroutines arrive complete and, per goroutine, in the
// order each emitted them, also while a handler takes a State() snapshot
// for every event as the UI does.
func TestEmitKeepsOrderPerGoroutine(t *testing.T) {
	b := testBus(func(f func() bool) { f() })
	const producers, each = 8, 2000
	var mu sync.Mutex
	next := make([]uint32, producers)
	var bad []string
	got := 0
	unsub := Subscribe(b, func(ev TextMessage) {
		_ = b.State()
		p, seq := ev.Sender, ev.UserSessions[0]
		mu.Lock()
		defer mu.Unlock()
		got++
		if seq != next[p] {
			bad = append(bad, fmt.Sprintf("producer %d: %d after %d", p, seq, next[p]))
		}
		next[p] = seq + 1
	})
	defer unsub()
	var wg sync.WaitGroup
	for p := range producers {
		wg.Go(func() {
			for i := range each {
				b.Emit(TextMessage{Sender: uint32(p), UserSessions: []uint32{uint32(i)}})
			}
		})
	}
	wg.Wait()
	b.Close()
	if got != producers*each || len(bad) > 0 {
		t.Fatalf("dispatched %d of %d; out of order: %v", got, producers*each, bad[:min(len(bad), 5)])
	}
}

// After a disconnect and Close the queue is empty and the pump goroutine
// has ended, even when Close comes while thousands of events wait.
func TestCloseLeavesNoQueueNorPump(t *testing.T) {
	pumps := func() int {
		buf := make([]byte, 1<<22)
		return strings.Count(string(buf[:runtime.Stack(buf, true)]), "bus.(*Bus).pump(")
	}
	for _, n := range []int{0, 5000} {
		before := pumps()
		b := testBus(func(f func() bool) { time.Sleep(time.Microsecond); f() })
		for i := range n {
			b.Emit(UserRemoved{Session: uint32(i)})
		}
		b.Emit(Disconnected{Reason: DisconnectUser})
		b.Close()
		b.mu.Lock()
		queued := len(b.queue)
		b.mu.Unlock()
		if queued != 0 {
			t.Errorf("%d events: %d left in the queue after Close", n, queued)
		}
		if st := b.State(); st.Connection != StateDisconnected {
			t.Errorf("%d events: state %v after the queued Disconnected", n, st.Connection)
		}
		if after := pumps(); after != before {
			t.Errorf("%d events: %d pump goroutines after Close, %d before the bus", n, after, before)
		}
	}
}

func TestCloseDrainsPendingEvents(t *testing.T) {
	var mu sync.Mutex
	var dispatched []func() bool
	idleAdd := func(f func() bool) {
		mu.Lock()
		dispatched = append(dispatched, f)
		mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
	b := testBus(idleAdd)

	var handled atomic.Int64
	unsub := Subscribe(b, func(UserAdded) { handled.Add(1) })
	defer unsub()

	const n = 12
	for range n {
		b.Emit(UserAdded{})
	}
	b.Close()
	b.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(dispatched) != n {
		t.Fatalf("Close drained %d of %d buffered events", len(dispatched), n)
	}
	for _, f := range dispatched {
		f()
	}
	if handled.Load() != n {
		t.Fatalf("handlers ran %d times, want %d", handled.Load(), n)
	}

	b.Emit(UserAdded{})
	b.mu.Lock()
	queued := len(b.queue)
	b.mu.Unlock()
	if queued != 0 {
		t.Fatalf("Emit after Close must be a no-op, %d queued", queued)
	}
}

func TestSubscribeUnsubscribeStrict(t *testing.T) {
	b := testBus(syncIdleAdd)
	defer b.Close()

	var calls atomic.Int64
	unsub := Subscribe(b, func(TextMessage) { calls.Add(1) })
	if SubscribeCount[TextMessage](b) != 1 {
		t.Fatal("SubscribeCount after subscribe = 0")
	}
	b.Emit(TextMessage{Message: "a"})
	waitCond(t, "first delivery", func() bool { return calls.Load() == 1 })

	unsub()
	unsub()
	if SubscribeCount[TextMessage](b) != 0 {
		t.Fatal("unsubscribe must remove the subscription")
	}
	b.Emit(TextMessage{Message: "b"})
	time.Sleep(100 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("handler called after unsubscribe: %d calls", calls.Load())
	}
}

// TestUnsubscribeLinearizedWithDispatch proves the strict guarantee: while a
// handler is mid-dispatch, Unsubscribe blocks until the handler returns, and
// afterwards no further invocation happens — even though dispatch runs on a
// different goroutine than Unsubscribe.
func TestUnsubscribeLinearizedWithDispatch(t *testing.T) {
	handlerEntered := make(chan struct{}, 1)
	handlerRelease := make(chan struct{})
	var calls atomic.Int64

	var mu sync.Mutex
	var pending []func() bool
	b := newBus(func(f func() bool) {
		mu.Lock()
		pending = append(pending, f)
		mu.Unlock()
	}, slog.Default())
	defer b.Close()

	unsub := Subscribe(b, func(TextMessage) {
		handlerEntered <- struct{}{}
		<-handlerRelease
		calls.Add(1)
	})

	b.Emit(TextMessage{})
	var f func() bool
	waitCond(t, "pump schedules dispatch", func() bool {
		mu.Lock()
		defer mu.Unlock()
		if len(pending) == 0 {
			return false
		}
		f = pending[0]
		return true
	})

	go f()
	<-handlerEntered

	unsubDone := make(chan struct{})
	go func() { unsub(); close(unsubDone) }()
	select {
	case <-unsubDone:
		t.Fatal("Unsubscribe returned while handler still running")
	case <-time.After(50 * time.Millisecond):
	}

	close(handlerRelease)
	select {
	case <-unsubDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Unsubscribe never returned after handler finished")
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestSubscribeCtxCancel(t *testing.T) {
	b := testBus(syncIdleAdd)
	defer b.Close()

	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int64
	unsub := SubscribeCtx(ctx, b, func(VoiceActivity) { calls.Add(1) })
	_ = unsub

	b.Emit(VoiceActivity{Session: 1, Active: true})
	waitCond(t, "delivery before cancellation", func() bool { return calls.Load() == 1 })

	cancel()
	waitCond(t, "cancellation unsubscribes", func() bool { return SubscribeCount[VoiceActivity](b) == 0 })
	b.Emit(VoiceActivity{Session: 2})
	time.Sleep(100 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatal("handler called after ctx cancellation")
	}
	unsub()
	unsub()
}

// afterFuncCtx is a context that is never done and keeps the callbacks
// registered on it through context.AfterFunc until they are stopped.
type afterFuncCtx struct {
	done  chan struct{}
	mu    sync.Mutex
	funcs map[int]func()
	next  int
}

func newAfterFuncCtx() *afterFuncCtx {
	return &afterFuncCtx{done: make(chan struct{}), funcs: map[int]func(){}}
}

func (c *afterFuncCtx) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *afterFuncCtx) Done() <-chan struct{}       { return c.done }
func (c *afterFuncCtx) Err() error                  { return nil }
func (c *afterFuncCtx) Value(any) any               { return nil }

func (c *afterFuncCtx) AfterFunc(f func()) (stop func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.next
	c.next++
	c.funcs[id] = f
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, ok := c.funcs[id]
		delete(c.funcs, id)
		return ok
	}
}

func (c *afterFuncCtx) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.funcs)
}

func TestSubscribeCtxUnsubscribeReleasesContext(t *testing.T) {
	b := testBus(syncIdleAdd)
	defer b.Close()

	ctx := newAfterFuncCtx()
	unsub := SubscribeCtx(ctx, b, func(VoiceActivity) {})
	if n := ctx.pending(); n != 1 {
		t.Fatalf("callbacks on the context while subscribed = %d, want 1", n)
	}
	unsub()
	if n := ctx.pending(); n != 0 {
		t.Fatalf("callbacks left on the context after unsubscribe = %d, want 0", n)
	}
	if n := SubscribeCount[VoiceActivity](b); n != 0 {
		t.Fatalf("handlers after unsubscribe = %d, want 0", n)
	}
	unsub()
}

func TestMultipleSubscribersAndTypeIsolation(t *testing.T) {
	b := testBus(syncIdleAdd)
	defer b.Close()

	var msgs, joins atomic.Int64
	unsubA := Subscribe(b, func(TextMessage) { msgs.Add(1) })
	unsubB := Subscribe(b, func(TextMessage) { msgs.Add(1) })
	unsubC := Subscribe(b, func(UserAdded) { joins.Add(1) })
	defer func() { unsubA(); unsubB(); unsubC() }()

	b.Emit(TextMessage{})
	waitCond(t, "both subscribers fire", func() bool { return msgs.Load() == 2 })
	if joins.Load() != 0 {
		t.Fatal("handler received event of another type")
	}
	if SubscribeCount[TextMessage](b) != 2 || SubscribeCount[UserAdded](b) != 1 {
		t.Fatal("SubscribeCount mismatch")
	}
}

func TestConcurrentSubscribeEmitRace(t *testing.T) {
	b := testBus(syncIdleAdd)
	defer b.Close()

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 200 {
				unsub := Subscribe(b, func(TextMessage) {})
				b.Emit(TextMessage{})
				unsub()
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for i := range 500 {
				b.Emit(LatencyStats{RTT: time.Duration(i)})
			}
		})
	}
	wg.Wait()

	deadline := time.Now().Add(5 * time.Second)
	for SubscribeCount[TextMessage](b) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if SubscribeCount[TextMessage](b) != 0 {
		t.Fatal("subscriptions leaked")
	}
}

func TestNewNilClientSmoke(t *testing.T) {
	b := New(nil)
	b.Emit(Connected{})
	b.Close()
}

// Whether the server lets users listen in is kept from Connected until the
// connection ends.
func TestStateKeepsChannelListeners(t *testing.T) {
	s := newStore()
	s.apply(Connected{SelfSession: 1, ChannelListeners: true})
	if !s.snapshot().ChannelListeners {
		t.Error("not kept from Connected")
	}
	s.apply(Disconnected{})
	if s.snapshot().ChannelListeners {
		t.Error("kept after Disconnected")
	}
	s.apply(Connected{SelfSession: 1})
	if s.snapshot().ChannelListeners {
		t.Error("kept into a connection to an older server")
	}
}
