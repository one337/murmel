package jitter

import (
	"math"
	"time"
)

const (
	// quantile of the packets that should arrive before they are due.
	quantile = 0.995
	// forget is how much one packet weighs against the ones before it: a
	// measurement fades over about 500 packets, 10 s of speech.
	forget = 0.002
	// forgetTime is the time over which a measurement fades at the latest: 500
	// packets can be minutes of somebody who says little.
	forgetTime = 30 * time.Second
	// minWindow is how long the fastest packet counts as the reference; at
	// least that long, at most twice, so a clock that runs a little slower
	// at the speaker's does not look like growing delay.
	minWindow = 5 * time.Second
)

// delays measures how much later than the fastest packet the packets of a
// speaker arrive, and derives the depth the buffer needs from it. It
// outlives the speaker's pauses: the network is the same after them.
type delays struct {
	// late is the share of packets by lateness in frames, fading. What is
	// missing to 1 counts as in time, so that after a long silence the
	// first packets do not decide alone.
	late [MaxDepth + 1]float64
	seen time.Time // when the last packet came

	// The fastest transit of the current window and the one before, as
	// arrival time minus position; only comparable within one stream.
	cur, prev     time.Duration
	hasCur, hasPr bool
	since         time.Time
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
	keep := min(1-forget, math.Exp(-now.Sub(d.seen).Seconds()/forgetTime.Seconds()))
	d.seen = now
	for i := range d.late {
		d.late[i] *= keep
	}
	d.late[frames] += forget
}

// depth is the smallest depth, in frames, for which the share given by
// quantile arrives in time.
func (d *delays) depth() int {
	tooLate := 1 - quantile
	for i := MaxDepth; i > 0; i-- {
		if tooLate -= d.late[i]; tooLate < 0 {
			return i
		}
	}
	return 0
}
