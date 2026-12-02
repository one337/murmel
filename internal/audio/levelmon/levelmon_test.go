package levelmon

import (
	"io"
	"sync"
	"testing"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/pipeline"
)

type fakeSource struct {
	mu     sync.Mutex
	frames [][]int16
	closed bool
}

func (f *fakeSource) Read() ([]int16, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || len(f.frames) == 0 {
		return nil, io.EOF
	}
	fr := f.frames[0]
	f.frames = f.frames[1:]
	return fr, nil
}

func (f *fakeSource) Close() error { f.mu.Lock(); f.closed = true; f.mu.Unlock(); return nil }

func (f *fakeSource) Write([]int16) error  { return nil }
func (f *fakeSource) Errors() <-chan error { return nil }
func (f *fakeSource) PlaybackQueued() int  { return 0 }

// fakeOpener hands out src for a capture-only request.
type fakeOpener struct {
	t   *testing.T
	src *fakeSource
}

func (o fakeOpener) Devices() (*device.List, error) { return &device.List{}, nil }

func (o fakeOpener) Open(r device.Request) (device.Stream, error) {
	if !r.CaptureOnly || r.Capture != "mic" {
		o.t.Errorf("opened %+v, want capture only from mic", r)
	}
	return o.src, nil
}

func constFrame(v int16) []int16 {
	f := make([]int16, pipeline.FrameSize)
	for i := range f {
		if i%2 == 0 {
			f[i] = v
		} else {
			f[i] = -v
		}
	}
	return f
}

func TestMonitorReportsWindowMaxAndClipping(t *testing.T) {
	src := &fakeSource{frames: [][]int16{constFrame(328), constFrame(3277), constFrame(328), constFrame(32767), constFrame(1), constFrame(1)}}
	var got []Level
	var mu sync.Mutex
	m, err := Start(fakeOpener{t, src}, "mic", nil, func(l Level) { mu.Lock(); got = append(got, l); mu.Unlock() })
	if err != nil {
		t.Fatal(err)
	}
	<-m.done
	m.Stop()
	if len(got) != 2 {
		t.Fatalf("got %d readings, want 2", len(got))
	}
	if got[0].DB < -21 || got[0].DB > -19 || got[0].Clipping {
		t.Errorf("window 1 = %+v, want ≈-20 dBFS, no clipping", got[0])
	}
	if !got[1].Clipping {
		t.Errorf("window 2 = %+v, want clipping", got[1])
	}
}

func TestMonitorAppliesProcessing(t *testing.T) {
	src := &fakeSource{frames: [][]int16{constFrame(3277), constFrame(3277), constFrame(3277)}}
	var got Level
	m, _ := Start(fakeOpener{t, src}, "mic", func(f []int16) { clear(f) }, func(l Level) { got = l })
	<-m.done
	m.Stop()
	if got.DB > -100 {
		t.Fatalf("processing not applied before measuring: %+v", got)
	}
}
