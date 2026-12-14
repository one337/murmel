package devicelist

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
)

// shown records what ask shows and when.
type shown struct {
	start time.Time
	what  []string
	at    []time.Duration
}

func (s *shown) show(list *device.List) {
	what := "silent"
	if list != nil {
		what = list.Capture[0].Name
	}
	s.what = append(s.what, what)
	s.at = append(s.at, time.Since(s.start))
}

func (s *shown) want(t *testing.T, what []string, at []time.Duration) {
	t.Helper()
	if len(s.what) != len(what) {
		t.Fatalf("shown %v at %v, want %v at %v", s.what, s.at, what, at)
	}
	for i := range what {
		if s.what[i] != what[i] || s.at[i] != at[i] {
			t.Fatalf("shown %v at %v, want %v at %v", s.what, s.at, what, at)
		}
	}
}

// later is a sound system that answers after a while, fails at first or
// both.
type later struct {
	audiotest.Opener
	after time.Duration
	fails int32
	asked atomic.Int32
}

func (l *later) Devices() (*device.List, error) {
	n := l.asked.Add(1)
	time.Sleep(l.after)
	if n <= l.fails {
		return nil, errors.New("no sound server")
	}
	return l.Opener.Devices()
}

func TestAskTellsOfASilentSoundSystem(t *testing.T) {
	const s = time.Second
	for _, tt := range []struct {
		name   string
		system *later
		what   []string
		at     []time.Duration
	}{
		{"answers at once", &later{after: s / 10}, []string{audiotest.MicName}, []time.Duration{s / 10}},
		{"answers late", &later{after: 30 * s}, []string{"silent", audiotest.MicName}, []time.Duration{Patience, 30 * s}},
		{"fails twice", &later{fails: 2}, []string{"silent", audiotest.MicName}, []time.Duration{0, 2 * Retry}},
		{"fails late, then answers late", &later{after: 30 * s, fails: 1}, []string{"silent", audiotest.MicName}, []time.Duration{Patience, 60*s + Retry}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := &shown{start: time.Now()}
				ask(t.Context(), tt.system, Patience, Retry, got.show)
				got.want(t, tt.what, tt.at)
			})
		})
	}
}

// Once ctx is done, ask ends at once whatever it waits for, and shows
// nothing more.
func TestAskEndsWithItsContext(t *testing.T) {
	for _, tt := range []struct {
		name   string
		system *later
		cancel time.Duration
		shown  int
	}{
		{"before the note", &later{after: 30 * time.Second}, time.Second, 0},
		{"after the note", &later{after: 30 * time.Second}, 10 * time.Second, 1},
		{"between two questions", &later{fails: 100}, Retry / 2, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tt.cancel)
				defer cancel()
				got := &shown{start: time.Now()}
				ask(ctx, tt.system, Patience, Retry, got.show)
				if d := time.Since(got.start); d != tt.cancel {
					t.Errorf("ended after %v, want %v", d, tt.cancel)
				}
				time.Sleep(time.Minute) // a late answer
				if len(got.what) != tt.shown {
					t.Errorf("shown %v, want %d", got.what, tt.shown)
				}
				if tt.system.asked.Load() != 1 {
					t.Errorf("asked %d times, want once", tt.system.asked.Load())
				}
			})
		})
	}
}
