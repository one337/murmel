package audiotest

import (
	"sync"

	"github.com/one337/murmel/internal/audio/device"
)

// Stuck is a sound system that takes every question and gives no answer
// until Answer is called, like a sound server that hangs. After Hang it
// keeps silent again. Make it with NewStuck.
type Stuck struct {
	// System answers once the sound system does.
	System device.Opener

	mu       sync.Mutex
	answered chan struct{} // closed while it answers
	asked    int
	now, max int
}

// NewStuck returns a hanging sound system; once it answers it does as
// system.
func NewStuck(system device.Opener) *Stuck {
	return &Stuck{System: system, answered: make(chan struct{})}
}

// Answer lets the sound system answer, also what was asked before.
func (s *Stuck) Answer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.answered:
	default:
		close(s.answered)
	}
}

// Hang makes the sound system hang (again) for whatever is asked from now
// on.
func (s *Stuck) Hang() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.answered:
		s.answered = make(chan struct{})
	default:
	}
}

// Asked returns how often it was asked for its devices, and how many of
// these questions were under way at once at most.
func (s *Stuck) Asked() (n, atOnce int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked, s.max
}

// Devices lists the devices once the sound system answers.
func (s *Stuck) Devices() (*device.List, error) {
	s.mu.Lock()
	s.asked++
	s.now++
	s.max = max(s.max, s.now)
	answered := s.answered
	s.mu.Unlock()
	<-answered
	s.mu.Lock()
	s.now--
	s.mu.Unlock()
	return s.System.Devices()
}

// Open opens a stream once the sound system answers.
func (s *Stuck) Open(r device.Request) (device.Stream, error) {
	s.mu.Lock()
	answered := s.answered
	s.mu.Unlock()
	<-answered
	return s.System.Open(r)
}
