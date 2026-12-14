package device

import "time"

const (
	// demandSettle is how long after the start the output's demand is not
	// measured yet: it fills its own buffers first.
	demandSettle = time.Second
	// demandWindow is how long a measured demand counts at least; at most
	// twice as long.
	demandWindow = 5 * time.Second
	// demandMax bounds the demand, unless the output takes more than half of
	// it at once: an output that was held up for long catches up for long,
	// and no stock of a bearable size would cover that.
	demandMax = sampleRate / 10 // 100 ms
)

// demand measures how much sound must be ready for an output that takes a
// period at a time while the sound comes in evenly. One period is enough
// only if the takes are evenly spaced too. PipeWire, for example, works in
// steps of its own: for a period of 50 ms it comes after 43, 43 and 64 ms,
// and then needs 65 ms. Used on the audio thread only.
type demand struct {
	begun, last time.Time
	// level is what was taken beyond what came in meanwhile.
	level float64
	// The highest level of the current window and the one before.
	since     time.Time
	cur, prev float64
	// The most taken at once in the same windows.
	most, mostPrev uint32
}

// take counts samples taken at now and returns the samples needed in stock.
func (d *demand) take(samples uint32, now time.Time) uint32 {
	if d.begun.IsZero() {
		d.begun, d.since = now, now
	}
	if settling := now.Sub(d.begun) < demandSettle; settling || now.Sub(d.since) > demandWindow {
		// The level starts anew as well: with a clock a little faster than
		// this computer's it would rise and rise.
		d.prev, d.cur, d.level, d.since = d.cur, 0, 0, now
		d.mostPrev, d.most = d.most, 0
		if settling {
			d.prev, d.mostPrev = 0, 0
		}
	} else {
		d.level = max(0, d.level-now.Sub(d.last).Seconds()*sampleRate)
	}
	d.last = now
	d.level += float64(samples)
	d.cur = max(d.cur, d.level)
	d.most = max(d.most, samples)
	return min(uint32(max(d.cur, d.prev)), max(demandMax, 2*max(d.most, d.mostPrev)))
}
