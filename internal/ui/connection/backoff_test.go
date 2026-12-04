package connection

import (
	"testing"
	"time"
)

// The waits are fixed: at once twice, 10 s twice, 30 s twice, then 60 s.
func TestRetryScheduleSequence(t *testing.T) {
	want := []time.Duration{
		0, 0,
		10 * time.Second, 10 * time.Second,
		30 * time.Second, 30 * time.Second,
		60 * time.Second, 60 * time.Second,
	}
	for range 200 {
		want = append(want, 60*time.Second)
	}
	var s retrySchedule
	for i, w := range want {
		if got := s.next(); got != w {
			t.Fatalf("wait before attempt %d = %v, want %v", i+1, got, w)
		}
	}
}
