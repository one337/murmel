package jitter

import "time"

const (
	// quantile of the packets that should arrive before they are due.
	quantile = 0.995
	// forget is how much one packet weighs against the ones before it: a
	// measurement fades over about 500 packets, 10 s of speech.
	forget = 0.002
	// minWindow is how long the fastest packet counts as the reference; at
	// least that long, at most twice, so a clock that runs a little slower
	// at the speaker's does not look like growing delay.
	minWindow = 5 * time.Second
)

// delays measures how much later than the fastest packet the packets of a
// speaker arrive, and derives the depth the buffer needs from it. It
// outlives the speaker's pauses: the network is the same after them.
type delays struct {
	// late is the share of packets by lateness in frames, fading.
	late [MaxDepth + 1]float64

	// The fastest transit of the current window and the one before, as
	// arrival time minus position; only comparable within one stream.
	cur, prev     time.Duration
	hasCur, hasPr bool
	since         time.Time
}

func newDelays() delays {
	var d delays
	d.late[0] = 1
	return d
}

// restart forgets the reference: a new stream counts from another number.
func (d *delays) restart() { d.hasCur, d.hasPr = false, false }

// fastest is the transit of the fastest packet lately.
func (d *delays) fastest() time.Duration {
	if d.hasPr {
		return min(d.cur, d.prev)
	}
	return d.cur
}

// observe adds a packet that arrived at now with the given transit.
func (d *delays) observe(transit time.Duration, now time.Time) {
	if d.hasCur && now.Sub(d.since) > minWindow {
		d.prev, d.hasPr, d.hasCur = d.cur, true, false
	}
	switch {
	case !d.hasCur:
		d.cur, d.hasCur, d.since = transit, true, now
	case transit < d.cur:
		d.cur = transit
	}
	// To the nearest frame: the reserve covers the rest.
	frames := int((transit - d.fastest() + FrameDuration/2) / FrameDuration)
	frames = max(0, min(MaxDepth, frames))
	for i := range d.late {
		d.late[i] *= 1 - forget
	}
	d.late[frames] += forget
}

// depth is the smallest depth, in frames, for which the share given by
// quantile arrives in time.
func (d *delays) depth() int {
	sum := 0.0
	for i, share := range d.late {
		if sum += share; sum >= quantile {
			return i
		}
	}
	return MaxDepth
}
