package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/jitter"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// A packet plays at the factor the server sent; voice in the listen
// context also at the volume set for listening (servers before 1.5).
func TestPacketVolume(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target *gumble.VoiceTarget
		adjust float32
		listen float64
		want   float64
	}{
		{"normal speech", &gumble.VoiceTarget{ID: 0}, 1, 0.3, 1},
		{"no context", nil, 1, 0.3, 1},
		{"server factor", &gumble.VoiceTarget{ID: contextListen}, 0.5, 1, 0.5},
		{"server factor outside listening", &gumble.VoiceTarget{ID: 0}, 0.5, 0.3, 0.5},
		{"local listening volume", &gumble.VoiceTarget{ID: contextListen}, 1, 0.3, 0.3},
		{"whisper is not listening", &gumble.VoiceTarget{ID: 2}, 1, 0.3, 1},
		{"shout is not listening", &gumble.VoiceTarget{ID: 1}, 1, 0.3, 1},
		{"both multiply", &gumble.VoiceTarget{ID: contextListen}, 2, 0.25, 0.5},
	} {
		pkt := &gumble.AudioPacket{Target: tc.target, VolumeAdjustment: tc.adjust}
		if got := packetVolume(pkt, tc.listen); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The packet's volume and the user's gain multiply, and the result is
// clipped to 16 bits only after summing the speakers.
func TestMixFramesMultipliesThenClips(t *testing.T) {
	pcm := func(v int16) []int16 { return []int16{v, -v} }
	for _, tc := range []struct {
		name   string
		frames map[uint32]mixFrame
		gains  map[uint32]float64
		want   int16
	}{
		{"unchanged", map[uint32]mixFrame{1: {pcm(1000), 1, false}}, nil, 1000},
		{"volume times gain", map[uint32]mixFrame{1: {pcm(1000), 0.5, false}}, map[uint32]float64{1: 3}, 1500},
		{"no clipping before the gain", map[uint32]mixFrame{1: {pcm(20000), 4, false}}, map[uint32]float64{1: 0.25}, 20000},
		{"two speakers sum", map[uint32]mixFrame{1: {pcm(1000), 2, false}, 2: {pcm(500), 1, false}}, map[uint32]float64{2: 2}, 3000},
		{"clipped after the sum", map[uint32]mixFrame{1: {pcm(30000), 1, false}, 2: {pcm(30000), 1, false}}, nil, 32767},
		{"absurd volume", map[uint32]mixFrame{1: {pcm(30000), 1e30, false}, 2: {pcm(30000), 1e30, false}, 3: {pcm(30000), 1e30, false}}, nil, 32767},
	} {
		acc := make([]int32, 2)
		out := make([]int16, 2)
		mixFrames(acc, out, tc.frames, tc.gains, 1)
		low := -tc.want // the negative samples, clipped at their own end
		if tc.want == 32767 {
			low = -32768
		}
		if out[0] != tc.want || out[1] != low {
			t.Errorf("%s: %v, want ±%d", tc.name, out, tc.want)
		}
	}
}

// Every frame keeps its packet's volume.
func TestMixerKeepsPacketVolume(t *testing.T) {
	m := newValueMixer()
	m.setReserve(1)
	now := time.Now()
	for i, v := range []float64{0.5, 0.5, 2} {
		p := value(int64(i), 1)
		p.Volume = v
		m.push(1, p, now)
	}
	for i, want := range []float64{0.5, 0.5, 2} {
		f, _, _ := m.pull(now.Add(time.Duration(i+1) * tick))
		if got := f[1].volume; got != want {
			t.Errorf("frame %d: volume %v, want %v", i, got, want)
		}
	}
}

// The engine takes the listening volumes from the bus: voice in the
// listen context from a listed speaker is queued at that volume times the
// server's factor; other voice and other speakers stay at the server's
// factor. A later event replaces the volumes.
func TestEngineAppliesListenVolumes(t *testing.T) {
	eng, _, _ := connectEngine(t, &MumbleProto.UserState{}, Options{})
	speaker := &gumble.User{Session: 9}
	decodeValues(eng.mix)
	queued := func(pkts ...*gumble.AudioPacket) []float64 {
		now := time.Now()
		c := make(chan *gumble.AudioPacket, len(pkts))
		for i, p := range pkts {
			p.Number, p.Received = int64(i), now
			c <- p
		}
		close(c)
		eng.drainStream(&gumble.AudioStreamEvent{User: speaker, C: c})
		var vols []float64
		for range testReserve + 2*jitter.MaxConceal {
			now = now.Add(tick)
			frames, _, _ := eng.mix.pull(now)
			if f, ok := frames[speaker.Session]; ok && len(vols) < len(pkts) {
				vols = append(vols, f.volume)
			}
		}
		eng.mix.pull(now.Add(speakingHold)) // the speaker has left: forgotten
		return vols
	}
	pkt := func(context uint32, adjust float32) *gumble.AudioPacket {
		return &gumble.AudioPacket{Target: &gumble.VoiceTarget{ID: context}, VolumeAdjustment: adjust, Opus: []byte{0}} // 10 ms
	}
	waitGain := func(want float64) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			eng.gainMu.RLock()
			got, ok := eng.listenGains[speaker.Session]
			eng.gainMu.RUnlock()
			if ok && got == want || !ok && want == 1 {
				return
			}
		}
		t.Fatalf("the engine did not take the listening volume %v", want)
	}

	if got := queued(pkt(contextListen, 1), pkt(0, 0.5)); !slices.Equal(got, []float64{1, 0.5}) {
		t.Errorf("without listening volumes: %v, want [1 0.5]", got)
	}
	eng.b.Emit(bus.ListenVolumesChanged{Volumes: map[uint32]float64{speaker.Session: 0.25, 3: 2}})
	waitGain(0.25)
	if got := queued(pkt(contextListen, 1), pkt(0, 1), pkt(contextListen, 2)); !slices.Equal(got, []float64{0.25, 1, 0.5}) {
		t.Errorf("with a listening volume of 25 %%: %v, want [0.25 1 0.5]", got)
	}
	eng.b.Emit(bus.ListenVolumesChanged{})
	waitGain(1)
	if got := queued(pkt(contextListen, 1)); !slices.Equal(got, []float64{1}) {
		t.Errorf("after the volumes were cleared: %v, want [1]", got)
	}
}

// TestEnginePassesTheEndOfAStream: nothing is replaced after the packet
// that the speaker's client marked as the last.
func TestEnginePassesTheEndOfAStream(t *testing.T) {
	for _, marked := range []bool{false, true} {
		eng, _, _ := connectEngine(t, &MumbleProto.UserState{}, Options{})
		decodeValues(eng.mix)
		now := time.Now()
		c := make(chan *gumble.AudioPacket, 4)
		for i := range 4 {
			c <- &gumble.AudioPacket{VolumeAdjustment: 1, Opus: []byte{0}, Number: int64(i), Final: marked && i == 3, Received: now}
		}
		close(c)
		eng.drainStream(&gumble.AudioStreamEvent{User: &gumble.User{Session: 9}, C: c})
		played := 0
		for range 40 {
			now = now.Add(tick)
			if frames, _, _ := eng.mix.pull(now); len(frames) > 0 {
				played++
			}
		}
		want := 4
		if !marked {
			want += jitter.MaxConceal
		}
		if played != want {
			t.Errorf("last packet marked %v: %d frames played, want %d", marked, played, want)
		}
	}
}
