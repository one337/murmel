package engine

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/audio/jitter"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
)

// Frames keep whether their packet came in the listen context.
func TestMixerMarksListenedFrames(t *testing.T) {
	m := newValueMixer()
	now := time.Now()
	for i, ctx := range []uint32{contextListen, contextNormal, contextListen, contextWhisper} {
		p := value(int64(i), 1)
		p.Context = ctx
		m.push(1, p, now)
	}
	for i, want := range []bool{true, false, true, false} {
		f, _, _ := m.pull(now.Add(time.Duration(testReserve+i) * tick))
		if got := f[1].listened; got != want {
			t.Errorf("frame %d: listened %v, want %v", i, got, want)
		}
	}
}

// Only voice heard through listening is multiplied by the listened
// factor; the rest of the mix stays.
func TestMixFramesAttenuatesOnlyListenedVoice(t *testing.T) {
	acc := make([]int32, 1)
	out := make([]int16, 1)
	frames := map[uint32]mixFrame{
		1: {pcm: []int16{1000}, volume: 1, listened: true},
		2: {pcm: []int16{300}, volume: 1},
	}
	// Speaker 1 has a gain of 2, which applies as well.
	for _, tc := range []struct {
		listened float64
		want     int16
	}{{1, 2300}, {0.5, 1300}, {0, 300}} {
		mixFrames(acc, out, frames, map[uint32]float64{1: 2}, tc.listened)
		if out[0] != tc.want {
			t.Errorf("listened factor %v: %d, want %d", tc.listened, out[0], tc.want)
		}
	}
}

// listenedFactor follows the mode: off never attenuates, always does all
// the time, talk only while someone the user hears directly speaks: a
// user in the own channel, or one who whispers or shouts to the user. A
// speaker outside the own channel (a linked channel) and the listened
// speaker themselves do not count, as in the official client.
func TestListenedFactor(t *testing.T) {
	const listened, inside, outside = 5, 6, 7
	for _, tc := range []struct {
		name    string
		mode    Attenuation
		speaker uint32 // 0: only the listened speaker talks
		context uint32
		want    float64
	}{
		{"off, someone in the channel", AttenuateOff, inside, contextNormal, 1},
		{"always, nobody else", AttenuateAlways, 0, 0, 0.3},
		{"talk, nobody else", AttenuateTalk, 0, 0, 1},
		{"talk, someone in the channel", AttenuateTalk, inside, contextNormal, 0.3},
		{"talk, someone in a linked channel", AttenuateTalk, outside, contextNormal, 1},
		{"talk, a whisper from outside", AttenuateTalk, outside, contextWhisper, 0.3},
		{"talk, a shout from outside", AttenuateTalk, outside, contextShout, 0.3},
		{"talk, a second listened speaker", AttenuateTalk, outside, contextListen, 1},
	} {
		e := &Engine{mix: newValueMixer()}
		e.mix.inChannel = func(s uint32) bool { return s == inside }
		e.SetListenerAttenuation(tc.mode, 70)
		now := time.Now()
		p := value(0, 1)
		p.Context = contextListen
		e.mix.push(listened, p, now)
		if tc.speaker != 0 {
			q := value(0, 1)
			q.Context = tc.context
			e.mix.push(tc.speaker, q, now)
		}
		e.mix.pull(now)
		if got := e.listenedFactor(); got < tc.want-1e-9 || got > tc.want+1e-9 {
			t.Errorf("%s: factor %v, want %v", tc.name, got, tc.want)
		}
		// Once the other speaker is silent long enough, talk ends.
		e.mix.pull(now.Add(speakingHold + tick))
		if tc.mode == AttenuateTalk {
			if got := e.listenedFactor(); got != 1 {
				t.Errorf("%s: factor %v after everyone stopped, want 1", tc.name, got)
			}
		}
	}
}

// The amount is clamped to 0–100 %.
func TestSetListenerAttenuationClamps(t *testing.T) {
	e := &Engine{mix: newValueMixer()}
	for _, tc := range []struct {
		percent int
		want    float64
	}{{-10, 1}, {0, 1}, {50, 0.5}, {100, 0}, {150, 0}} {
		e.SetListenerAttenuation(AttenuateAlways, tc.percent)
		if got := e.listenedFactor(); got != tc.want {
			t.Errorf("%d %%: factor %v, want %v", tc.percent, got, tc.want)
		}
	}
}

// The engine starts with the attenuation from its options and knows who
// is in the own channel from the server's user states: users joining,
// leaving and the own user moving; after the connection nobody is.
func TestEngineTracksOwnChannel(t *testing.T) {
	eng, client, srv := connectEngine(t, &MumbleProto.UserState{}, Options{
		ListenerAttenuation: AttenuateAlways, ListenerAttenuationPercent: 30,
	})
	if got := eng.listenedFactor(); got < 0.7-1e-9 || got > 0.7+1e-9 {
		t.Errorf("factor from the options %v, want 0.7", got)
	}

	send := func(m proto.Message) {
		t.Helper()
		if err := srv.conn.WriteProto(m); err != nil {
			t.Fatalf("send: %v", err)
		}
	}
	user := func(session, channel uint32) *MumbleProto.UserState {
		return &MumbleProto.UserState{Session: proto.Uint32(session), Name: proto.String(fmt.Sprintf("u%d", session)), ChannelId: proto.Uint32(channel)}
	}
	waitPeers := func(step string, want map[uint32]bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			ok := true
			for s, in := range want {
				if eng.inChannel(s) != in {
					ok = false
				}
			}
			if ok {
				return
			}
		}
		got := map[uint32]bool{}
		for s := range want {
			got[s] = eng.inChannel(s)
		}
		t.Fatalf("%s: in the own channel %v, want %v", step, got, want)
	}

	send(&MumbleProto.ChannelState{ChannelId: proto.Uint32(1), Parent: proto.Uint32(0), Name: proto.String("Side")})
	send(user(2, 0))
	send(user(3, 1))
	waitPeers("after joining", map[uint32]bool{2: true, 3: false, selfSession: false})
	send(user(2, 1))
	waitPeers("after 2 moved away", map[uint32]bool{2: false, 3: false})
	send(&MumbleProto.UserState{Session: proto.Uint32(selfSession), ChannelId: proto.Uint32(1)})
	waitPeers("after the own move", map[uint32]bool{2: true, 3: true, selfSession: false})
	send(&MumbleProto.UserRemove{Session: proto.Uint32(3)})
	waitPeers("after 3 left the server", map[uint32]bool{2: true, 3: false})
	if err := client.Disconnect(); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	waitPeers("after the connection ended", map[uint32]bool{2: false})

}

// Each packet's context from the network reaches its frames: only voice
// in the listen context is marked as listened.
func TestEngineMarksListenedVoice(t *testing.T) {
	eng := &Engine{mix: newValueMixer()}
	c := make(chan *gumble.AudioPacket, 3)
	now := time.Now()
	for i, target := range []*gumble.VoiceTarget{{ID: contextListen}, nil, {ID: contextShout}} {
		c <- &gumble.AudioPacket{Target: target, VolumeAdjustment: 1, Opus: []byte{0}, Number: int64(i), Received: now}
	}
	close(c)
	eng.drainStream(&gumble.AudioStreamEvent{User: &gumble.User{Session: 9}, C: c})
	var marks []bool
	for range testReserve + 2*jitter.MaxConceal {
		now = now.Add(tick)
		if f, ok := mixedFrame(eng.mix, now, 9); ok && len(marks) < 3 {
			marks = append(marks, f.listened)
		}
	}
	if len(marks) != 3 || !marks[0] || marks[1] || marks[2] {
		t.Errorf("listened marks %v, want [true false false]", marks)
	}
}

// mixedFrame pulls the mix at now and returns session's frame.
func mixedFrame(m *mixer, now time.Time, session uint32) (mixFrame, bool) {
	frames, _, _ := m.pull(now)
	f, ok := frames[session]
	return f, ok
}
