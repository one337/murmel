package bus

import (
	"context"
	"log/slog"
	"reflect"
	"sync"

	"github.com/one337/murmel/internal/protocol/gumble"
)

// peakLogged is the queue length from which the pump logs a burst's peak
// once the queue is empty again.
const peakLogged = 256

// Bus ferries events from gumble's blocking listener callbacks to handlers
// running on the main loop (see SetMainLoop). Create one per connection with New; events
// flow: gumble listener → copy → queue → pump goroutine → state store +
// main-loop dispatch → subscribed handlers.
//
// The queue has no limit: Emit only appends, so it never waits and never
// drops an event, from any goroutine (the network loop, the main loop) and at
// any rate. A burst (thousands of users leaving, a flood of messages) is
// held until the pump has passed it on. Handlers must not be registered or
// invoked on the network loop.
type Bus struct {
	mu     sync.Mutex
	queue  []Event
	closed bool
	// peak is the longest the queue has been since it was last empty.
	peak int
	// wake tells the pump that the queue has events or the bus closed.
	wake chan struct{}
	wg   sync.WaitGroup

	closeOnce sync.Once

	// idleAdd schedules a callback on the main loop: dispatchMainLoop in
	// production; injectable in tests.
	idleAdd func(f func() bool)
	logger  *slog.Logger

	store *store
	reg   *registry

	detachGumble func()
}

// New creates a Bus and, if client is non-nil, attaches the bridge listener
// to the client's configuration via the public gumble API. A nil client
// yields a working bus with no gumble bridge — tests and pre-connection UI
// drive it via Emit.
func New(client *gumble.Client) *Bus {
	b := newBus(dispatchMainLoop, slog.Default())
	if client != nil && client.Config != nil {
		b.detachGumble = attachGumbleBridge(b, client)
	}
	return b
}

// NewForConfig creates a Bus whose gumble bridge is attached to cfg before
// the client exists. Use it for a connection that is about to be dialed:
// gumble fires OnConnect (and the initial channel/user state) from inside
// DialWithDialer when ServerSync arrives, so a bridge attached after Dial
// returns would miss the Connected event.
func NewForConfig(cfg *gumble.Config) *Bus {
	b := newBus(dispatchMainLoop, slog.Default())
	if cfg != nil {
		detacher := cfg.Attach(&gumbleBridge{bus: b})
		b.detachGumble = detacher.Detach
	}
	return b
}

func newBus(idleAdd func(f func() bool), logger *slog.Logger) *Bus {
	b := &Bus{
		wake:    make(chan struct{}, 1),
		idleAdd: idleAdd,
		logger:  logger,
		store:   newStore(),
		reg:     newRegistry(),
	}
	b.wg.Add(1)
	go b.pump()
	return b
}

// pump is the single consumer of the queue and the single writer of the
// state store. It takes the queued events in the order they were emitted;
// for each it first folds the event into the store, then schedules dispatch
// on the main loop. Idle sources of equal priority run FIFO, so handler
// dispatch order matches emit order.
//
// After Close, pump hands on every event emitted before it and then ends:
// none is lost, and the queue is left empty.
func (b *Bus) pump() {
	defer b.wg.Done()
	for {
		b.mu.Lock()
		batch, closed, peak := b.queue, b.closed, b.peak
		b.queue = nil
		if len(batch) == 0 {
			b.peak = 0
		}
		b.mu.Unlock()
		if len(batch) == 0 {
			if peak >= peakLogged {
				b.logger.Debug("bus: queue empty again", "peak", peak)
			}
			if closed {
				return
			}
			<-b.wake
			continue
		}
		for i, ev := range batch {
			b.handle(ev)
			batch[i] = nil // the batch must not keep handled events alive
		}
	}
}

func (b *Bus) handle(ev Event) {
	b.store.apply(ev)
	b.idleAdd(func() bool {
		b.dispatch(ev)
		return false
	})
}

// dispatch runs on the main loop and fans the event out to the live
// subscribers of the event's concrete type. The subscriber list is snapshotted
// here, at run time; each subscription additionally checks its dead flag
// under its own mutex, so an Unsubscribe that returned before dispatch cannot
// have its handler invoked afterwards.
func (b *Bus) dispatch(ev Event) {
	for _, sub := range b.reg.subscribers(reflect.TypeOf(ev)) {
		sub.run(ev)
	}
}

// Emit queues an event. It never waits and never drops one: it appends to
// the queue under a lock held only for the append. It is the entry point
// used by the gumble bridge and by the UI's own events. Emit transfers
// ownership: the bus may retain the event, so callers must not mutate slice
// or pointer fields of the event after Emit returns (the gumble bridge always
// copies fork data into fresh values before emitting). Emit after Close is a
// no-op.
func (b *Bus) Emit(ev Event) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.queue = append(b.queue, ev)
	b.peak = max(b.peak, len(b.queue))
	b.mu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default: // the pump is already told
	}
}

// State returns a deep-copy snapshot of the bus-maintained world state.
// Intended to be read from main-loop handlers.
func (b *Bus) State() State { return b.store.snapshot() }

// Close stops the pump goroutine and detaches the gumble bridge. Every event
// emitted before Close is applied to the store and dispatched via idleAdd
// like any other; when Close returns, the queue is empty and the pump has
// ended. Emit after Close is a no-op. Close is idempotent.
func (b *Bus) Close() {
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		b.mu.Unlock()
		select {
		case b.wake <- struct{}{}:
		default:
		}
		if b.detachGumble != nil {
			b.detachGumble()
		}
		b.wg.Wait()
	})
}

// subscription is one registered handler. mu linearizes handler invocation
// against removal: dispatch runs the handler only while holding mu, and
// removal marks the subscription dead under mu. Hence once Unsubscribe
// returns, the handler is neither running nor invoked again — even when
// Unsubscribe is called from a non-main-loop goroutine mid-dispatch.
type subscription struct {
	id       uint64
	mu       sync.Mutex
	dead     bool
	dispatch func(Event)
}

func (s *subscription) run(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dead {
		s.dispatch(ev)
	}
}

func (s *subscription) kill() {
	s.mu.Lock()
	s.dead = true
	s.mu.Unlock()
}

// registry maps event concrete type to subscriber list. All operations are
// goroutine-safe; dispatch reads happen on the main loop, Subscribe and
// Unsubscribe may come from any thread (e.g. a context cancellation watcher).
type registry struct {
	mu     sync.RWMutex
	byType map[reflect.Type][]*subscription
	nextID uint64
}

func newRegistry() *registry {
	return &registry{byType: make(map[reflect.Type][]*subscription)}
}

func (r *registry) add(t reflect.Type, dispatch func(Event)) *subscription {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextID++
	sub := &subscription{id: r.nextID, dispatch: dispatch}
	r.byType[t] = append(r.byType[t], sub)
	return sub
}

func (r *registry) remove(t reflect.Type, id uint64) {
	r.mu.Lock()
	list := r.byType[t]
	for i, s := range list {
		if s.id == id {
			s.kill()
			r.byType[t] = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(r.byType[t]) == 0 {
		delete(r.byType, t)
	}
	r.mu.Unlock()
}

func (r *registry) subscribers(t reflect.Type) []*subscription {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*subscription, len(r.byType[t]))
	copy(out, r.byType[t])
	return out
}

func (r *registry) count(t reflect.Type) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byType[t])
}

// Subscribe registers handler for events of the concrete type T. Handlers run
// on the GLib main loop, in send order. The returned unsubscribe function is
// idempotent; call it on widget destroy. Once it returns, the handler will
// not be invoked again.
func Subscribe[T Event](b *Bus, handler func(T)) (unsubscribe func()) {
	t := reflect.TypeFor[T]()
	sub := b.reg.add(t, func(ev Event) { handler(ev.(T)) })
	return sync.OnceFunc(func() { b.reg.remove(t, sub.id) })
}

// SubscribeCtx is Subscribe with automatic unsubscription when ctx is done —
// the context-per-widget lifecycle pattern: tie ctx to the widget's lifetime
// and cancellation tears the handler down without an explicit call. The
// returned function detaches from ctx and unsubscribes; it is idempotent.
func SubscribeCtx[T Event](ctx context.Context, b *Bus, handler func(T)) (unsubscribe func()) {
	inner := Subscribe(b, handler)
	stop := context.AfterFunc(ctx, inner)
	return func() {
		stop()
		inner()
	}
}

// SubscribeCount reports the number of live handlers registered for T.
// Primarily for leak checks in tests.
func SubscribeCount[T Event](b *Bus) int {
	return b.reg.count(reflect.TypeFor[T]())
}
