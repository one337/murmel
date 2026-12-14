package device

import "sync"

// Shared is a sound system that is never asked for its devices twice at
// the same time: while one answer is under way, everyone else who asks
// waits for it too. A sound system that does not answer holds a question
// for half a minute, and nothing can end it earlier; asked anew each time,
// the waiting threads would pile up.
type Shared struct {
	system Opener

	mu     sync.Mutex
	asking *answer // under way; nil when nobody asks
}

// answer is what Devices returns, known once done is closed.
type answer struct {
	done chan struct{}
	list *List
	err  error
}

// NewShared returns system with its device list shared.
func NewShared(system Opener) *Shared { return &Shared{system: system} }

// Devices lists the devices. The list may be shared with others who asked
// meanwhile: it must not be changed.
func (s *Shared) Devices() (*List, error) {
	s.mu.Lock()
	if a := s.asking; a != nil {
		s.mu.Unlock()
		<-a.done
		return a.list, a.err
	}
	a := &answer{done: make(chan struct{})}
	s.asking = a
	s.mu.Unlock()

	a.list, a.err = s.system.Devices()

	s.mu.Lock()
	s.asking = nil
	s.mu.Unlock()
	close(a.done)
	return a.list, a.err
}

// Open opens the requested devices.
func (s *Shared) Open(r Request) (Stream, error) { return s.system.Open(r) }
