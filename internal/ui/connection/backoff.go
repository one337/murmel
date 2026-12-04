package connection

import "time"

// reconnectDelays is the wait before each attempt of an automatic
// reconnect: the first two at once, then 10 s twice, 30 s twice, and 60 s
// from then on. A new reconnect starts over.
var reconnectDelays = []time.Duration{
	0, 0,
	10 * time.Second, 10 * time.Second,
	30 * time.Second, 30 * time.Second,
	60 * time.Second,
}

// retrySchedule produces the waits of one automatic reconnect. It is pure
// state; the controller owns the timers and cancellation.
type retrySchedule struct {
	attempt int
	// delays replaces reconnectDelays when set (tests).
	delays []time.Duration
}

// next returns the wait before the next attempt and advances the schedule.
// The last delay repeats.
func (s *retrySchedule) next() time.Duration {
	delays := s.delays
	if len(delays) == 0 {
		delays = reconnectDelays
	}
	i := min(s.attempt, len(delays)-1)
	if s.attempt < len(delays) {
		s.attempt++
	}
	return delays[i]
}
