package audiotest

import (
	"sync"

	"github.com/one337/murmel/internal/audio/device"
)

// Requests is the test sound system that keeps every request it opens.
type Requests struct {
	Opener
	mu  sync.Mutex
	got []device.Request
}

// Open keeps r and opens the test streams.
func (q *Requests) Open(r device.Request) (device.Stream, error) {
	q.mu.Lock()
	q.got = append(q.got, r)
	q.mu.Unlock()
	return q.Opener.Open(r)
}

// Seen returns the requests opened so far.
func (q *Requests) Seen() []device.Request {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]device.Request(nil), q.got...)
}
