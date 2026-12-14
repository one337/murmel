package device

import (
	"testing"
	"time"
)

// takes calls f for every take of an output that wants period samples at a
// time and is served in steps of step samples from the start on: the next
// period is taken at the first step that uses the last one up.
func takes(period, step int, length time.Duration, f func(at time.Duration)) {
	have := 0
	for n := 0; ; n++ {
		at := time.Duration(n*step) * time.Second / sampleRate
		if at > length {
			return
		}
		for have < step {
			f(at)
			have += period
		}
		have -= step
	}
}

// TestDemand: evenly spaced takes need one period, bunched ones more.
func TestDemand(t *testing.T) {
	for _, c := range []struct{ period, step, least, most int }{
		{2400, 2400, 2400, 2401}, // evenly
		{2400, 480, 2400, 2401},
		{2400, 1024, 2753, 3424}, // PipeWire's default step: after 43, 43 and 64 ms
		{480, 1024, 1024, 1921},  // several at once
	} {
		var d demand
		t0 := time.Now()
		need := 0
		takes(c.period, c.step, 20*time.Second, func(at time.Duration) {
			need = int(d.take(uint32(c.period), t0.Add(at)))
		})
		if need < c.least || need > c.most {
			t.Errorf("period %d in steps of %d: %d samples, want %d to %d", c.period, c.step, need, c.least, c.most)
		}
	}
}

// TestDemandIsEnough plays a sentence with the stock the demand asks for,
// rounded up to frames, beginning at every millisecond between the takes:
// the output never runs dry.
func TestDemandIsEnough(t *testing.T) {
	for _, period := range []int{480, 960, 2400, 4800} {
		for _, step := range []int{256, 480, 512, 1024, 2048} {
			var d demand
			t0 := time.Now()
			var at []time.Duration
			need := 0
			takes(period, step, 12*time.Second, func(a time.Duration) {
				need = int(d.take(uint32(period), t0.Add(a)))
				at = append(at, a)
			})
			frames := (need + periodFrames - 1) / periodFrames
			for begin := 10 * time.Second; begin < 10*time.Second+200*time.Millisecond; begin += time.Millisecond {
				taken := 0
				for _, a := range at {
					if a < begin || a > begin+1500*time.Millisecond {
						continue
					}
					taken += period
					// The stock and a frame at once, then one every 10 ms.
					written := (frames + 1 + int((a-begin)/(10*time.Millisecond))) * periodFrames
					if taken > written {
						t.Fatalf("period %d in steps of %d, need %d: dry %v after the beginning", period, step, need, a-begin)
					}
				}
			}
		}
	}
}

// TestDemandIsBounded: however long the output was held up and caught up
// afterwards, the stock stays bearable; an output with large takes may have
// twice one of them.
func TestDemandIsBounded(t *testing.T) {
	for _, c := range []struct{ samples, want int }{{1024, 4800}, {2400, 4800}, {9600, 19200}} {
		var d demand
		at := time.Now()
		every := time.Duration(c.samples) * time.Second / sampleRate
		for range 100 {
			d.take(uint32(c.samples), at)
			at = at.Add(every)
		}
		at = at.Add(3 * time.Second)
		need := 0
		for range 40 {
			need = int(d.take(uint32(c.samples), at))
			at = at.Add(time.Millisecond)
		}
		if need != c.want {
			t.Errorf("takes of %d samples, held up for 3 s: need %d, want %d", c.samples, need, c.want)
		}
		for range 12 * time.Second / every {
			at = at.Add(every)
			need = int(d.take(uint32(c.samples), at))
		}
		if need > c.samples+1 {
			t.Errorf("takes of %d samples, 12 s later: need %d", c.samples, need)
		}
	}
}

// TestDemandForgets: the start, when the output fills its own buffers, does
// not count, a single late take counts for a while, and an output whose
// clock runs fast does not seem to need more and more.
func TestDemandForgets(t *testing.T) {
	var d demand
	t0 := time.Now()
	at := t0
	take := func(after time.Duration) int { at = at.Add(after); return int(d.take(2400, at)) }
	take(0)
	take(0)
	take(0)
	run := func(n int, every time.Duration) (need int) {
		for range n {
			need = take(every)
		}
		return need
	}
	if need := run(40, 50*time.Millisecond); need != 2400 {
		t.Errorf("after the start: %d samples, want 2400", need)
	}
	take(80 * time.Millisecond) // held up, the next ones catch up
	take(20 * time.Millisecond)
	if need := take(50 * time.Millisecond); need != 3840 {
		t.Errorf("after a late take: %d samples, want 3840", need)
	}
	if need := run(80, 50*time.Millisecond); need != 3840 {
		t.Errorf("4 s later: %d samples, want still 3840", need)
	}
	if need := run(200, 50*time.Millisecond); need != 2400 {
		t.Errorf("10 s later: %d samples, want 2400", need)
	}
	if need := run(20*3600, 49990*time.Microsecond); need > 2460 {
		t.Errorf("an hour with a fast clock: %d samples", need)
	}
}
