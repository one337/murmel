package engine

import (
	"context"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/pipeline"
	"github.com/one337/murmel/internal/bus"
)

// periodOutput is an output that takes period frames at once from what was
// written to it.
type periodOutput struct {
	period int
	done   chan struct{} // closed by Close
	// onWrite, when set, runs within every Write.
	onWrite func()

	mu    sync.Mutex
	queue [][]int16
	dry   uint64 // periods that came out short
}

func newPeriodOutput(period int) *periodOutput {
	return &periodOutput{period: period, done: make(chan struct{})}
}

func (o *periodOutput) Read() ([]int16, error) {
	<-o.done
	return nil, io.EOF
}
func (o *periodOutput) Errors() <-chan error { return nil }
func (o *periodOutput) Close() error         { close(o.done); return nil }
func (o *periodOutput) PlaybackNeed() int    { return o.period }
func (o *periodOutput) Underruns() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.dry
}

func (o *periodOutput) Write(f []int16) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.onWrite != nil {
		o.onWrite()
	}
	f = append([]int16(nil), f...)
	o.queue = append(o.queue, f)
	return nil
}

func (o *periodOutput) PlaybackQueued() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.queue)
}

// take plays one period: the first sample of each frame, 0 where nothing
// was left.
func (o *periodOutput) take() []int16 {
	o.mu.Lock()
	defer o.mu.Unlock()
	got := make([]int16, o.period)
	n := min(o.period, len(o.queue))
	if n < o.period {
		o.dry++
	}
	for i, f := range o.queue[:n] {
		got[i] = f[0]
	}
	o.queue = o.queue[n:]
	return got
}

// TestSentencesPlayWithoutBreaks plays sentences of 40 frames with long and
// short pauses on outputs with different periods, beginning at every point
// between two periods: each must come out in one piece.
func TestSentencesPlayWithoutBreaks(t *testing.T) {
	for _, period := range []int{1, 2, 3, 5, 10, 20} {
		for offset := range period {
			for _, pause := range []int{1, 2, period - 1, period, 3*period + 7} {
				heard := playSentences(t, newPeriodOutput(period), offset, pause)
				var sentences int
				for i := 0; i < len(heard); i++ {
					if heard[i] == 0 {
						continue
					}
					for k := range sentence {
						if i+k >= len(heard) || heard[i+k] != int16(k+1) {
							t.Fatalf("period %d, offset %d, pause %d: sentence %d breaks at frame %d: %v",
								period, offset, pause, sentences+1, k, heard[i:min(len(heard), i+sentence+period)])
						}
					}
					sentences++
					i += sentence - 1
				}
				if sentences != 3 {
					t.Errorf("period %d, offset %d, pause %d: heard %d sentences, want 3", period, offset, pause, sentences)
				}
			}
		}
	}
}

// sentence is the length of a test sentence in frames.
const sentence = 40

// playSentences plays three sentences, one frame per 10 ms with the values
// 1 to sentence, on an output that takes its first period after offset
// frames, and returns what it played.
func playSentences(t *testing.T, o *periodOutput, offset, pause int) (heard []int16) {
	t.Helper()
	var p player
	tick := 0
	step := func(f []int16) {
		if f == nil {
			p.pause()
		} else if err := p.play(o, f); err != nil {
			t.Fatal(err)
		}
		// A period in stock and the one that comes in until the output takes
		// the next; more is needless delay.
		if n := o.PlaybackQueued(); n > 2*o.period {
			t.Fatalf("period %d, offset %d, pause %d: %d frames in stock", o.period, offset, pause, n)
		}
		if tick%o.period == offset {
			heard = append(heard, o.take()...)
		}
		tick++
	}
	for range 3 {
		for i := range sentence {
			step(frame(int16(i + 1)))
		}
		for range pause {
			step(nil)
		}
	}
	for range 3 * o.period { // until everything is played
		step(nil)
	}
	return heard
}

// TestUnevenClocks: the output takes its periods now a little before, now a
// little after the frame that is due at the same time. Its stock is empty
// for a moment then, but nothing is missing, and nothing may be put in.
func TestUnevenClocks(t *testing.T) {
	for _, period := range []int{1, 2, 3, 5, 10} {
		for offset := range period {
			o := newPeriodOutput(period)
			var p player
			var heard []int16
			const length = 400
			for i := range length + 3*period {
				first := i%period == offset && (i/period)%3 != 0 // the output comes first
				if first {
					heard = append(heard, o.take()...)
				}
				if i < length {
					if err := p.play(o, frame(int16(i+1))); err != nil {
						t.Fatal(err)
					}
				}
				if i%period == offset && !first {
					heard = append(heard, o.take()...)
				}
			}
			for len(heard) > 0 && heard[0] == 0 {
				heard = heard[1:]
			}
			for i := range length {
				if i >= len(heard) || heard[i] != int16(i+1) {
					t.Fatalf("period %d, offset %d: breaks at frame %d: %v", period, offset, i, heard[max(0, i-3):min(len(heard), i+period+3)])
				}
			}
		}
	}
}

// TestTheStockShrinksAgain: the playback clock was held up within a long
// speech, the output ran dry, and the frames made up for make its stock
// larger than needed. It gets smaller while the speech goes on, without a
// break and without a jump.
func TestTheStockShrinksAgain(t *testing.T) {
	const period, length, heldAt, held = 5, 3000, 500, 10
	o := newPeriodOutput(period)
	var p player
	var heard []int16
	stock := 0 // the largest of the last second
	play := func(i int) {
		if err := p.play(o, frame(int16(10*i))); err != nil {
			t.Fatal(err)
		}
	}
	after := map[int]int{}
	for i := range length {
		switch {
		case i >= heldAt && i < heldAt+held: // nothing is written
		case i == heldAt+held:
			for k := range held + 1 {
				play(heldAt + k)
			}
		default:
			play(i)
		}
		stock = max(stock, o.PlaybackQueued())
		if i%100 == 99 {
			after[i/100], stock = stock, 0
		}
		if i%period == period-1 {
			heard = append(heard, o.take()...)
		}
	}
	if after[6] < 2*period+3 {
		t.Fatalf("the stock did not grow: %v", after)
	}
	if after[18] > 2*period+1 || after[29] > 2*period+1 {
		t.Errorf("the stock stays large: %v", after)
	}
	last, left := int16(0), 0
	for k, v := range heard[(heldAt+held+period)/period*period+2*period:] {
		if v < last && k > 0 || v > last+20 && k > 0 {
			t.Fatalf("jumps from %d to %d", last/10, v/10)
		}
		if k > 0 && v > last+10 {
			left++
		}
		last = v
	}
	if left == 0 || left > held {
		t.Errorf("%d frames left out", left)
	}
}

// TestLeftOutFrameIsBlended into the next one.
func TestLeftOutFrameIsBlended(t *testing.T) {
	o := newPeriodOutput(1)
	p := player{on: true, least: 9, checked: stockCheck - 1}
	for range 10 {
		_ = o.Write(frame(0))
	}
	for _, v := range []int16{1000, 2000, 3000} {
		if err := p.play(o, frame(v)); err != nil {
			t.Fatal(err)
		}
	}
	if len(o.queue) != 12 {
		t.Fatalf("%d frames queued, want 12: one of three left out", len(o.queue))
	}
	f := o.queue[10]
	if f[0] != 1000 || f[len(f)/2] != 1500 || f[len(f)-1] < 1990 || o.queue[11][0] != 3000 {
		t.Errorf("goes from %d over %d to %d, then %d", f[0], f[len(f)/2], f[len(f)-1], o.queue[11][0])
	}
}

// TestStock: what goes before a sentence is the period the output takes at
// once; when the output runs dry within it, one frame more.
func TestStock(t *testing.T) {
	for _, period := range []int{0, 1, 5, 20} {
		o := newPeriodOutput(period)
		var p player
		write := func(v int16) {
			if err := p.play(o, frame(v)); err != nil {
				t.Fatal(err)
			}
		}
		write(1)
		write(2)
		o.dry++
		write(3)
		write(4)
		want := append(make([]int16, period), 1, 2, 0, 3, 4)
		var got []int16
		for _, f := range o.queue {
			got = append(got, f[0])
		}
		if !slices.Equal(got, want) {
			t.Errorf("period %d: written %v, want %v", period, got, want)
		}
	}
}

// startedWith starts an engine that plays on o; activity carries the
// speaking indicator of remote speakers.
func startedWith(t *testing.T, o *periodOutput) (eng *Engine, activity <-chan bus.VoiceActivity) {
	t.Helper()
	eng, _, b := newEngineWith(t, Options{Open: func(device.Request) (IO, error) { return o, nil }})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); eng.Stop() })
	opened := make(chan struct{}, 1)
	bus.SubscribeCtx(ctx, b, func(bus.AudioDevices) { opened <- struct{}{} })
	events := make(chan bus.VoiceActivity, 16)
	bus.SubscribeCtx(ctx, b, func(ev bus.VoiceActivity) { events <- ev })
	decodeValues(eng.mix)
	eng.Start(ctx)
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("the output was not opened")
	}
	return eng, events
}

// waitQueued waits until o holds n frames.
func waitQueued(t *testing.T, o *periodOutput, n int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); o.PlaybackQueued() != n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d frames queued, want %d", o.PlaybackQueued(), n)
		}
	}
}

// TestTheEngineStocksItsOutput: the playback loop of a running engine
// writes through the stock, and fills it up again after a pause.
func TestTheEngineStocksItsOutput(t *testing.T) {
	const period = 7
	o := newPeriodOutput(period)
	eng, activity := startedWith(t, o)
	const length = 4
	speak := func() {
		for i := range length {
			p := value(int64(i), 100)
			p.Final = i == length-1
			eng.mix.push(1, p, time.Now())
		}
	}
	speak()
	waitQueued(t, o, period+length)
	o.take()
	for pausing := false; !pausing; {
		select {
		case ev := <-activity:
			pausing = ev.Session == 1 && !ev.Active
		case <-time.After(10 * time.Second):
			t.Fatal("the speaker did not stop")
		}
	}
	speak()
	waitQueued(t, o, period+length)
}

// TestTheEngineMakesUpLeftOutTicks holds the playback loop up for several
// ticks: the frames they would have played follow at once.
func TestTheEngineMakesUpLeftOutTicks(t *testing.T) {
	const held, after = 70 * time.Millisecond, 5
	o := newPeriodOutput(1)
	var (
		quickest = time.Hour
		writes   int
		resumed  time.Time
	)
	done := make(chan time.Duration, 1)
	o.onWrite = func() {
		switch writes++; writes {
		case 3: // the stock and one frame came before
			time.Sleep(held)
			resumed = time.Now()
		case 3 + after:
			done <- time.Since(resumed)
		}
	}
	eng, _ := startedWith(t, o)
	// A busy machine may hold the loop up again; one quick try is enough,
	// as the ticker alone is never faster than 10 ms a frame.
	for range 10 {
		o.mu.Lock()
		writes, o.queue = 0, nil
		o.mu.Unlock()
		for i := range 12 {
			p := value(int64(i), 100)
			p.Final = i == 11
			eng.mix.push(1, p, time.Now())
		}
		select {
		case d := <-done:
			quickest = min(quickest, d)
		case <-time.After(10 * time.Second):
			t.Fatal("the loop stopped writing")
		}
		if quickest < 25*time.Millisecond {
			return
		}
		time.Sleep(200 * time.Millisecond) // until everything is played
	}
	t.Errorf("%d frames took %v after the loop was held up, want them at once", after, quickest)
}

// TestPlayClock: ticks that were left out are made up, a long break is not.
func TestPlayClock(t *testing.T) {
	t0 := time.Now()
	at := func(ms float64) time.Time { return t0.Add(time.Duration(ms * float64(time.Millisecond))) }
	c := playClock{due: at(10)}
	for _, s := range []struct {
		ms   float64
		want int
	}{
		{10.1, 1}, {20.1, 1}, {29.9, 0}, {30, 1},
		{60.2, 3}, // two ticks left out
		{70.1, 1},
		{5000, 1}, // asleep
		{5010, 1},
	} {
		if got := c.frames(at(s.ms)); got != s.want {
			t.Errorf("at %v ms: %d frames, want %d", s.ms, got, s.want)
		}
	}
	if pipeline.FrameDuration != 10*time.Millisecond {
		t.Fatal("the test assumes frames of 10 ms")
	}
}
