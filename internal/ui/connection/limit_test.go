package connection

import (
	"math/rand/v2"
	"testing"
	"time"
)

var limitT0 = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

func TestConnLimitAllowsNineThenWaits(t *testing.T) {
	var l connLimit
	now := limitT0
	for i := range autoConnLimit {
		if got := l.notBefore("a:1", now); !got.Equal(now) {
			t.Fatalf("connection %d had to wait until %v", i+1, got)
		}
		l.add("a:1", now)
		now = now.Add(time.Second)
	}
	want := limitT0.Add(autoConnWindow + autoConnMargin)
	if got := l.notBefore("a:1", now); !got.Equal(want) {
		t.Fatalf("tenth connection at %v, want %v", got, want)
	}
	// Other servers count apart.
	if got := l.notBefore("b:1", now); !got.Equal(now) {
		t.Fatalf("another server had to wait until %v", got)
	}
}

// countIn returns how many of the opened times lie less than the window
// (plus margin) before t, t included.
func countIn(opened []time.Time, t time.Time) int {
	n := 0
	for _, o := range opened {
		if !o.After(t) && t.Sub(o) < autoConnWindow+autoConnMargin {
			n++
		}
	}
	return n
}

// firstFree returns the earliest time from t on at which fewer than
// autoConnLimit of the opened times lie in the window.
func firstFree(opened []time.Time, t time.Time) time.Time {
	if countIn(opened, t) < autoConnLimit {
		return t
	}
	var best time.Time
	for _, o := range opened {
		c := o.Add(autoConnWindow + autoConnMargin)
		if c.After(t) && countIn(opened, c) < autoConnLimit && (best.IsZero() || c.Before(best)) {
			best = c
		}
	}
	return best
}

// A long reconnect against a server that keeps failing, with attempts
// without the refused password, early triggers (network back) and the
// user's "try now" (at once, but counted), never lets the automatic
// connections exceed the limit in any window, and waits after each failure exactly as the schedule says
// (at once, at once, 10 s, 10 s, 30 s, 30 s, then 60 s) unless the limit
// moves the attempt later. Simulated time; nothing waits.
func TestReconnectStaysBelowTheServerBan(t *testing.T) {
	schedule := []time.Duration{0, 0, 10 * time.Second, 10 * time.Second, 30 * time.Second, 30 * time.Second, 60 * time.Second}
	for seed := range uint64(50) {
		rng := rand.New(rand.NewPCG(seed, 7))
		var l connLimit
		plan := &reconnectPlan{addr: "srv:64738", limit: &l}
		now := limitT0
		opened := []time.Time{now} // the connection that drops
		plan.opened(now)
		open := func(automatic bool) {
			if n := countIn(opened, now); automatic && n >= autoConnLimit {
				t.Fatalf("seed %d: automatic connection at +%v with %d others in the window",
					seed, now.Sub(limitT0), n)
			}
			opened = append(opened, now)
			plan.opened(now)
		}
		step := 0
		afterFailure := func() time.Time {
			want := firstFree(opened, now.Add(schedule[min(step, len(schedule)-1)]))
			step++
			next := plan.afterFailure(now)
			if !next.Equal(want) {
				t.Fatalf("seed %d: wait %d at +%v ends at +%v, want +%v", seed, step,
					now.Sub(limitT0), next.Sub(limitT0), want.Sub(limitT0))
			}
			return next
		}
		next := afterFailure() // the connection dropped
		for now.Before(limitT0.Add(6 * time.Hour)) {
			switch r := rng.IntN(10); {
			case r == 0: // the user presses "try now" while waiting: at once, counted
				now = now.Add(time.Duration(rng.IntN(int(next.Sub(now)) + 1)))
				open(false)
			case r <= 2: // the network comes back while waiting
				now = now.Add(time.Duration(rng.IntN(int(next.Sub(now)) + 1)))
				if when, ok := plan.networkBack(now, next); ok {
					next = when
				}
				continue
			default:
				now = next
				open(true)
			}
			if rng.IntN(3) == 0 { // refused with the password: once more without it
				next = plan.soon(now)
				if want := firstFree(opened, now); !next.Equal(want) {
					t.Fatalf("seed %d: attempt without the password at +%v, want +%v",
						seed, next.Sub(limitT0), want.Sub(limitT0))
				}
				now = next
				open(true)
			}
			next = afterFailure()
		}
		if len(opened) < 300 {
			t.Fatalf("seed %d: only %d connections simulated", seed, len(opened))
		}
	}
}

// When the network comes back, the waiting attempt starts at once, or as
// soon as the server's connection limit allows; a wait that ends sooner
// anyway stays. Simulated time.
func TestNetworkBackTriesAtOnce(t *testing.T) {
	full := func() *connLimit {
		var l connLimit
		for i := range autoConnLimit {
			l.add("a:1", limitT0.Add(time.Duration(i)*time.Second))
		}
		return &l
	}
	free := limitT0.Add(autoConnWindow + autoConnMargin) // the first of the full limit leaves
	now := limitT0.Add(30 * time.Second)
	for _, tc := range []struct {
		name   string
		limit  *connLimit
		next   time.Time
		want   time.Time
		sooner bool
	}{
		{"long wait", &connLimit{}, now.Add(60 * time.Second), now, true},
		{"wait ends now", &connLimit{}, now, now, false},
		{"limit reached", full(), now.Add(10 * time.Minute), free, true},
		{"limit later than the wait", full(), free.Add(-time.Second), free, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := &reconnectPlan{addr: "a:1", limit: tc.limit}
			when, sooner := plan.networkBack(now, tc.next)
			if sooner != tc.sooner || (sooner && !when.Equal(tc.want)) {
				t.Errorf("networkBack = %v, %v; want %v, %v", when.Sub(limitT0), sooner, tc.want.Sub(limitT0), tc.sooner)
			}
		})
	}
}
