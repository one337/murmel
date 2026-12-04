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

// A long reconnect against a server that keeps failing, with attempts
// without the refused password, early triggers (network back) and the
// user's "try now", never lets the automatic connections exceed the limit
// in any window. Simulated time; nothing waits.
func TestReconnectStaysBelowTheServerBan(t *testing.T) {
	for seed := range uint64(50) {
		rng := rand.New(rand.NewPCG(seed, 7))
		var l connLimit
		plan := &reconnectPlan{addr: "srv:64738", limit: &l}
		now := limitT0
		var opened []time.Time
		auto := 0
		open := func(automatic bool) {
			if automatic {
				if n := countIn(opened, now); n >= autoConnLimit {
					t.Fatalf("seed %d: automatic connection at +%v with %d others in the window",
						seed, now.Sub(limitT0), n)
				}
				auto++
			}
			opened = append(opened, now)
			plan.opened(now)
		}
		next := plan.afterFailure(now) // the connection dropped
		for now.Before(limitT0.Add(6 * time.Hour)) {
			switch r := rng.IntN(10); {
			case r == 0: // the user presses "try now" while waiting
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
				now = next
				open(true)
			}
			next = plan.afterFailure(now)
		}
		if auto < 100 {
			t.Fatalf("seed %d: only %d automatic connections simulated", seed, auto)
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
