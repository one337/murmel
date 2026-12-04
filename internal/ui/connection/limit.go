package connection

import "time"

// A Mumble server bans an address that opens too many connections in a
// short time: murmur counts every accepted connection, by default 10
// within 120 seconds, and then refuses the address for 5 minutes. Murmel
// starts at most autoConnLimit connections of its own within any
// autoConnWindow, counting the ones the user started too.
const (
	autoConnLimit  = 9
	autoConnWindow = 120 * time.Second
	// autoConnMargin keeps the count safe although the server sees each
	// connection a little later than Murmel starts it.
	autoConnMargin = time.Second
)

// connLimit records the connections opened to each server address.
type connLimit struct {
	opened map[string][]time.Time // oldest first
}

// add records a connection to addr started at t.
func (l *connLimit) add(addr string, t time.Time) {
	if l.opened == nil {
		l.opened = make(map[string][]time.Time)
	}
	l.opened[addr] = append(l.recent(addr, t), t)
}

// recent returns the connections to addr that still count at t: those
// started less than autoConnWindow plus autoConnMargin before t.
func (l *connLimit) recent(addr string, t time.Time) []time.Time {
	times := l.opened[addr]
	from := t.Add(-autoConnWindow - autoConnMargin)
	i := 0
	for i < len(times) && !times[i].After(from) {
		i++
	}
	return times[i:]
}

// notBefore returns the earliest time from t on at which Murmel may start
// another connection to addr on its own: no window of autoConnWindow
// (plus autoConnMargin) then holds more than autoConnLimit connections.
func (l *connLimit) notBefore(addr string, t time.Time) time.Time {
	recent := l.recent(addr, t)
	if len(recent) < autoConnLimit {
		return t
	}
	// Wait until enough of them have left the window.
	free := recent[len(recent)-autoConnLimit].Add(autoConnWindow + autoConnMargin)
	if free.After(t) {
		return free
	}
	return t
}

// reconnectPlan times the attempts of one automatic reconnect: the
// schedule's wait after a failure, and in any case the connection limit.
type reconnectPlan struct {
	addr  string
	sched retrySchedule
	limit *connLimit
}

// afterFailure returns when to try again after the connection dropped or
// an attempt failed.
func (p *reconnectPlan) afterFailure(now time.Time) time.Time {
	return p.limit.notBefore(p.addr, now.Add(p.sched.next()))
}

// soon returns the earliest time for an attempt that does not wait for
// the schedule (an attempt without the password the server refused).
func (p *reconnectPlan) soon(now time.Time) time.Time {
	return p.limit.notBefore(p.addr, now)
}

// networkBack returns when to try again when the network comes back at
// now while the next attempt waits until next: at once unless the
// connection limit says later. ok is false when that is not sooner.
func (p *reconnectPlan) networkBack(now, next time.Time) (when time.Time, ok bool) {
	when = p.soon(now)
	return when, when.Before(next)
}

// opened records an attempt's connection.
func (p *reconnectPlan) opened(now time.Time) { p.limit.add(p.addr, now) }
