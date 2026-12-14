package engine

import (
	"bytes"
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestDelayIsLogged: while somebody speaks, a debug line for each speaker
// tells every 10 s what the voice waits for; in silence there is none.
func TestDelayIsLogged(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	t.Cleanup(func() { slog.SetDefault(before) })
	eng, _, _ := newEngineWith(t, Options{})
	decodeValues(eng.mix)

	const period = 5
	o := newPeriodOutput(period)
	synctest.Test(t, func(t *testing.T) {
		slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
		ctx, cancel := context.WithCancel(t.Context())
		eng.dev, eng.playStep = o, 1
		eng.outOK.Store(true)
		go eng.mixLoop(ctx)
		time.Sleep(5 * time.Millisecond) // between two ticks
		// 25 s of speech by one, the first 15 s by another too; then silence.
		for i := range 6000 {
			if i < 2500 {
				eng.mix.push(7, value(int64(i), 100), time.Now())
			}
			if i < 1500 {
				eng.mix.push(9, value(int64(i), 100), time.Now())
			}
			if i%period == 0 {
				o.take()
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		synctest.Wait()
	})

	// The buffer's reserve of one frame is the depth; a frame that came
	// 5 ms before a tick plays at the second one after it.
	line := regexp.MustCompile(`level=DEBUG msg="voice: delay" session=(\d+) packet_ms=10 wanted_ms=10 actual_ms=(\d+) stock_ms=(\d+) need_ms=50 output_period_ms=100$`)
	var sessions []string
	var at []time.Time
	for l := range strings.Lines(log.String()) {
		if !strings.Contains(l, "voice: delay") {
			continue
		}
		m := line.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			t.Fatalf("unexpected line %s", l)
		}
		if m[2] != "15" {
			t.Errorf("actual_ms=%s, want 15: %s", m[2], l)
		}
		if m[3] == "0" {
			t.Errorf("no stock: %s", l)
		}
		sessions = append(sessions, m[1])
		stamp, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(strings.Fields(l)[0], "time="))
		if err != nil {
			t.Fatal(err)
		}
		at = append(at, stamp)
	}
	slices.Sort(sessions[:min(2, len(sessions))])
	if len(sessions) > 2 {
		slices.Sort(sessions[2:min(4, len(sessions))])
	}
	if want := []string{"7", "9", "7", "9", "7"}; !slices.Equal(sessions, want) {
		t.Fatalf("lines for the sessions %v, want %v\n%s", sessions, want, log.String())
	}
	for i, want := range []time.Duration{0, 0, 10 * time.Second, 10 * time.Second, 20 * time.Second} {
		if d := at[i].Sub(at[0]); d < want || d > want+20*time.Millisecond {
			t.Errorf("line %d came after %v, want %v", i, d, want)
		}
	}
}
