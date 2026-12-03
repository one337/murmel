package connection

import "time"

// Reconnect schedule: exponential from 1s doubling to a 60s cap
// (1, 2, 4, 8, 16, 32, 60, 60, …), reset on a successful connection.
const (
	reconnectInitial = 1 * time.Second
	reconnectMax     = 60 * time.Second
	// maxShift caps the shift count; 1s << 30 already far exceeds the
	// 60s cap, so larger attempts saturate instead of overflowing.
	maxShift = 30
)

// backoff produces the auto-reconnect delay sequence. It is pure state;
// the controller owns the timers and cancellation.
type backoff struct {
	attempt int
	// initial and max replace reconnectInitial and reconnectMax when set.
	initial, max time.Duration
}

// next returns the next delay and advances the sequence.
func (b *backoff) next() time.Duration {
	initial, limit := reconnectInitial, reconnectMax
	if b.initial > 0 && b.max >= b.initial {
		initial, limit = b.initial, b.max
	}
	var d time.Duration
	if b.attempt >= maxShift {
		d = limit
	} else {
		d = initial << uint(b.attempt)
	}
	if d > limit || d < initial {
		d = limit
	}
	b.attempt++
	return d
}

// reset restarts the sequence at the initial delay.
func (b *backoff) reset() { b.attempt = 0 }
