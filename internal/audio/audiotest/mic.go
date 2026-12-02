package audiotest

import (
	"io"
	"sync"
	"time"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/pipeline"
)

// Device names Opener lists.
const (
	MicName     = "Test Microphone"
	SpeakerName = "Test Speaker"
)

// Opener is a synthetic sound system with one microphone that hears a
// loud tone, a 10 ms frame every 10 ms, and one speaker that takes any
// audio. The zero value is ready to use.
type Opener struct{}

// Devices lists the test microphone and speaker.
func (Opener) Devices() (*device.List, error) {
	return &device.List{
		Capture:  []device.Info{{Name: MicName, IsDefault: true}},
		Playback: []device.Info{{Name: SpeakerName, IsDefault: true}},
	}, nil
}

// Open opens a stream of the synthetic devices, whatever is requested.
func (Opener) Open(device.Request) (device.Stream, error) {
	return &stream{
		tick: time.NewTicker(10 * time.Millisecond),
		buf:  make([]int16, pipeline.FrameSize),
		errs: make(chan error),
		done: make(chan struct{}),
	}, nil
}

// tone is a square wave at -8 dBFS.
var tone = func() []int16 {
	f := make([]int16, pipeline.FrameSize)
	for i := range f {
		if i%20 < 10 {
			f[i] = 12000
		} else {
			f[i] = -12000
		}
	}
	return f
}()

type stream struct {
	tick *time.Ticker
	buf  []int16 // handed out by Read; the reader may change it
	errs chan error
	done chan struct{}
	once sync.Once
}

func (s *stream) Read() ([]int16, error) {
	select {
	case <-s.done:
		return nil, io.EOF
	case <-s.tick.C:
	}
	copy(s.buf, tone)
	return s.buf, nil
}

func (s *stream) Write([]int16) error  { return nil }
func (s *stream) Errors() <-chan error { return s.errs }
func (s *stream) PlaybackQueued() int  { return 0 }

func (s *stream) Close() error {
	s.once.Do(func() {
		s.tick.Stop()
		close(s.done)
	})
	return nil
}
