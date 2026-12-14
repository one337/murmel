package device

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

// stuckList is a sound system that names its microphone once answer is
// closed, or fails with err.
type stuckList struct {
	answer chan struct{}
	asked  atomic.Int32
	err    error
}

func (s *stuckList) Devices() (*List, error) {
	s.asked.Add(1)
	<-s.answer
	if s.err != nil {
		return nil, s.err
	}
	return &List{Capture: []Info{{Name: "microphone"}}}, nil
}

func (s *stuckList) Open(Request) (Stream, error) { return nil, s.err }

// Whoever asks for the devices while an answer is under way gets that
// answer; the sound system is asked once. Afterwards it is asked anew.
func TestSharedAsksOnceAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		system := &stuckList{answer: make(chan struct{})}
		shared := NewShared(system)
		const askers = 20
		lists := make(chan *List, askers)
		for range askers {
			go func() {
				list, err := shared.Devices()
				if err != nil {
					t.Errorf("devices: %v", err)
				}
				lists <- list
			}()
		}
		synctest.Wait()
		if n := system.asked.Load(); n != 1 {
			t.Errorf("the sound system was asked %d times, want once", n)
		}
		close(system.answer)
		for range askers {
			if list := <-lists; list == nil || len(list.Capture) != 1 || list.Capture[0].Name != "microphone" {
				t.Fatalf("got the devices %+v", list)
			}
		}
		if _, err := shared.Devices(); err != nil {
			t.Fatal(err)
		}
		if n := system.asked.Load(); n != 2 {
			t.Errorf("asked %d times, want twice", n)
		}
	})
}

// What goes wrong in the sound system is passed on.
func TestSharedPassesErrorsOn(t *testing.T) {
	broken := errors.New("no sound server")
	system := &stuckList{answer: make(chan struct{}), err: broken}
	close(system.answer)
	shared := NewShared(system)
	if _, err := shared.Devices(); !errors.Is(err, broken) {
		t.Errorf("devices: %v, want %v", err, broken)
	}
	if _, err := shared.Open(Request{}); !errors.Is(err, broken) {
		t.Errorf("open: %v, want %v", err, broken)
	}
}
