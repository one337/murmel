package engine

import (
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/jitter"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

func frame(v int16) []int16 {
	f := make([]int16, 480)
	for i := range f {
		f[i] = v
	}
	return f
}

// valueDecoder stands in for Opus: the first byte of a packet is the value
// of all its samples; a replacement is -1.
type valueDecoder struct{}

func (valueDecoder) Decode(data []byte, samples int) ([]int16, error) {
	pcm := make([]int16, samples)
	for i := range pcm {
		pcm[i] = int16(data[0])
	}
	return pcm, nil
}

func (valueDecoder) DecodeFEC(_ []byte, samples int, _ bool) ([]int16, error) {
	pcm := make([]int16, samples)
	for i := range pcm {
		pcm[i] = -1
	}
	return pcm, nil
}

// decodeValues makes m take packets made by value.
func decodeValues(m *mixer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.decoder = func() (jitter.Decoder, error) { return valueDecoder{}, nil }
}

// value is a packet of one frame whose samples are v.
func value(number int64, v byte) jitter.Packet {
	return jitter.Packet{Number: number, Frames: 1, Data: []byte{v}, Volume: 1}
}

// testReserve is the reserve of newValueMixer.
const testReserve = 3

func newValueMixer() *mixer {
	m := newMixer()
	m.setReserve(testReserve)
	decodeValues(m)
	return m
}

const tick = 10 * time.Millisecond

func TestMixerPlaysInOrderAfterTheReserve(t *testing.T) {
	m := newValueMixer()
	now := time.Now()
	m.push(1, value(0, 10), now)
	m.push(1, value(2, 12), now.Add(2*tick))
	m.push(1, value(1, 11), now.Add(2*tick)) // swapped on the way
	if f, started, _ := m.pull(now.Add(2 * tick)); len(f) != 0 || len(started) != 1 || started[0] != 1 {
		t.Fatalf("before the reserve is there: frames=%d started=%v, want 0 frames and speaker 1 started", len(f), started)
	}
	for i := range 3 {
		f, _, _ := m.pull(now.Add(time.Duration(testReserve+i) * tick))
		if len(f[1].pcm) == 0 || f[1].pcm[0] != int16(10+i) {
			t.Fatalf("frame %d: %v", i, f)
		}
	}
}

func TestMixerTwoSpeakersAndStop(t *testing.T) {
	m := newValueMixer()
	now := time.Now()
	for i := range 4 {
		m.push(1, value(int64(i), 10), now)
		m.push(2, value(int64(i), 20), now)
	}
	now = now.Add(testReserve * tick)
	f, started, _ := m.pull(now)
	if len(f) != 2 || len(started) != 2 || f[1].pcm[0] != 10 || f[2].pcm[0] != 20 {
		t.Fatalf("frames=%v started=%v, want both speakers", f, started)
	}
	var stopped []speakerStop
	for range speakingHold/tick + 1 {
		now = now.Add(tick)
		_, _, s := m.pull(now)
		stopped = append(stopped, s...)
	}
	got := map[uint32]speakerStop{}
	for _, s := range stopped {
		got[s.session] = s
	}
	if len(stopped) != 2 || got[1].packets != 4 || got[2].packets != 4 {
		t.Fatalf("stopped=%v, want speakers 1 and 2 with 4 packets each after the hold time", stopped)
	}
	if got[1].stats.Concealed != jitter.MaxConceal+1 {
		t.Errorf("%d frames replaced at the end without a last packet", got[1].stats.Concealed)
	}
	// The counters of the next episode start from zero.
	m.push(1, value(0, 10), now)
	stopped = nil
	for range speakingHold/tick + 1 {
		_, _, s := m.pull(now)
		stopped = append(stopped, s...)
		now = now.Add(tick)
	}
	if len(stopped) != 1 || stopped[0].packets != 1 || stopped[0].stats.Concealed != jitter.MaxConceal+1 {
		t.Errorf("next episode: %+v", stopped)
	}
}

// TestMixerKeepsSpeakersUntilTheyLeave: the buffer, and with it what it
// learned about the network, outlives the pauses, but not the user.
func TestMixerKeepsSpeakersUntilTheyLeave(t *testing.T) {
	m := newValueMixer()
	now := time.Now()
	run := func() {
		for range 60 {
			now = now.Add(tick)
			m.pull(now)
		}
	}
	m.push(1, value(0, 10), now)
	run()
	kept := m.speakers[1]
	if kept == nil {
		t.Fatal("a speaker was forgotten in a pause")
	}
	m.push(1, value(0, 10), now)
	m.remove(1)
	if m.pull(now); m.speakers[1] != kept {
		t.Fatal("a speaker was forgotten before the voice was played")
	}
	run()
	if len(m.speakers) != 0 {
		t.Error("a speaker who left is still there")
	}
	m.remove(5) // never spoke
}

// TestMixerDepth: the setting applies to speakers that are there and to
// new ones.
func TestMixerReserve(t *testing.T) {
	m := newValueMixer()
	now := time.Now()
	m.push(1, value(0, 1), now)
	m.setReserve(6)
	m.push(2, value(0, 2), now)
	if f, _, _ := m.pull(now.Add(5 * tick)); len(f) != 0 {
		t.Fatal("playback started below the reserve of 6 frames")
	}
	if f, _, _ := m.pull(now.Add(6 * tick)); len(f) != 2 {
		t.Fatalf("%d speakers play at the reserve of 6 frames, want 2", len(f))
	}
}

type fakeStats struct{ drops, under uint64 }

func (f *fakeStats) PlaybackDrops() uint64 { return f.drops }
func (f *fakeStats) Underruns() uint64     { return f.under }

func TestStallWatch(t *testing.T) {
	var w stallWatch
	st := &fakeStats{}
	t0 := time.Now()
	w.stalled(t0, st)
	st.drops = 200 // frames written, nothing consumed, no underruns
	if w.stalled(t0.Add(stallWindow), st) {
		t.Fatal("one stuck window must not be enough (stream start-up)")
	}
	st.drops = 400
	if !w.stalled(t0.Add(2*stallWindow), st) {
		t.Fatal("stuck output not detected after two windows")
	}
	st.drops = 600
	if w.stalled(t0.Add(3*stallWindow), st) {
		t.Fatal("stall must be reported once")
	}
	st.under = 10 // device pulls again (underruns while idle)
	if w.stalled(t0.Add(4*stallWindow), st) {
		t.Fatal("healthy device flagged")
	}
}

// TestEngineReserveSetting: the setting reaches the mixer, at the start and
// when it changes.
func TestEngineReserveSetting(t *testing.T) {
	eng, _, _ := connectEngine(t, &MumbleProto.UserState{}, Options{JitterFrames: 7})
	if eng.mix.reserve != 7 {
		t.Errorf("reserve %d, want 7", eng.mix.reserve)
	}
	if eng.SetJitterFrames(5); eng.mix.reserve != 5 {
		t.Errorf("reserve %d after the change, want 5", eng.mix.reserve)
	}
}

// TestPlaybackLadderStartsSafe guards the EPOS GSA 70 finding: a first
// playback buffer below 50 ms makes pipewire-pulse pick a 256-sample
// quantum that wedges some USB headsets for every application.
func TestPlaybackLadderStartsSafe(t *testing.T) {
	if playbackPeriods[0] < 50*time.Millisecond {
		t.Fatalf("first playback buffer %v < 50 ms", playbackPeriods[0])
	}
	for i := 1; i < len(playbackPeriods); i++ {
		if playbackPeriods[i] <= playbackPeriods[i-1] {
			t.Fatalf("ladder not increasing at %d", i)
		}
	}
}
