package engine

import (
	"log/slog"
	"sync"
	"time"

	"github.com/one337/murmel/internal/audio/jitter"
	"github.com/one337/murmel/internal/audio/opus"
)

const (
	// defaultReserve is the reserve of the receive buffers in frames of
	// 10 ms (configurable via setReserve).
	defaultReserve = 1
	// speakingHold keeps a remote speaking indicator on across short gaps.
	speakingHold = 250 * time.Millisecond
)

// speakerStop reports the end of a remote speaking episode.
type speakerStop struct {
	session uint32
	packets int
	// stats counts since the episode began.
	stats jitter.Stats
}

// mixer holds one receive buffer per remote speaker. push runs on the
// gumble stream goroutines, pull on the engine's playback clock.
type mixer struct {
	mu       sync.Mutex
	speakers map[uint32]*speaker
	reserve  int
	// decoder makes the decoder of a new speaker.
	decoder func() (jitter.Decoder, error)
	// inChannel reports whether a session is in the own channel (nil:
	// nobody is).
	inChannel func(session uint32) bool
}

// mixFrame is one 10 ms frame of a speaker with the volume factor of the
// packet it came from; listened marks voice heard only through listening
// to the speaker's channel.
type mixFrame struct {
	pcm      []int16
	volume   float64
	listened bool
}

// speaker is kept as long as the user is on the server: the buffer knows
// how the network delivers this user's voice.
type speaker struct {
	buffer   *jitter.Buffer
	speaking bool   // indicator state
	context  uint32 // of the last packet
	gone     bool   // the user left
	last     time.Time
	packets  int          // received in the current speaking episode
	before   jitter.Stats // at its beginning
}

func newMixer() *mixer {
	return &mixer{
		speakers: map[uint32]*speaker{},
		reserve:  defaultReserve,
		decoder:  func() (jitter.Decoder, error) { return opus.NewDecoder() },
	}
}

// setReserve sets what the receive buffers keep beyond what the network
// calls for, in frames of 10 ms.
func (m *mixer) setReserve(frames int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reserve = frames
	for _, s := range m.speakers {
		s.buffer.SetReserve(frames)
	}
}

// push adds a packet of session that arrived at now.
func (m *mixer) push(session uint32, p jitter.Packet, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.speakers[session]
	if s == nil {
		dec, err := m.decoder()
		if err != nil {
			slog.Warn("voice: no decoder for a speaker", "err", err)
			return
		}
		s = &speaker{buffer: jitter.New(dec, m.reserve)}
		m.speakers[session] = s
	}
	s.gone = false
	s.buffer.Put(p, now)
	s.packets++
	s.last = now
	s.context = p.Context
}

// channelTalk reports whether someone the user hears directly is
// speaking, as of the last pull: a speaker in the own channel, or one who
// whispers or shouts to the user. As in the official client, voice from
// linked channels does not count.
func (m *mixer) channelTalk() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for session, s := range m.speakers {
		if !s.speaking {
			continue
		}
		switch s.context {
		case contextShout, contextWhisper:
			return true
		case contextNormal:
			if m.inChannel != nil && m.inChannel(session) {
				return true
			}
		}
	}
	return false
}

// stats returns what the receive buffer of session did so far.
func (m *mixer) stats(session uint32) jitter.Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.speakers[session]; s != nil {
		return s.buffer.Stats()
	}
	return jitter.Stats{}
}

// remove forgets a speaker who left the server, once everything received
// is played.
func (m *mixer) remove(session uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.speakers[session]; s != nil {
		s.gone = true
	}
}

// pull takes the next frame of every playing speaker and reports speaking
// indicator transitions.
func (m *mixer) pull(now time.Time) (frames map[uint32]mixFrame, started []uint32, stopped []speakerStop) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for session, s := range m.speakers {
		if f, ok := s.buffer.Next(now); ok {
			if frames == nil {
				frames = map[uint32]mixFrame{}
			}
			frames[session] = mixFrame{pcm: f.PCM, volume: f.Volume, listened: f.Context == contextListen}
		}
		active := now.Sub(s.last) < speakingHold
		switch {
		case active && !s.speaking:
			s.speaking = true
			started = append(started, session)
		case !active && s.speaking:
			s.speaking = false
			stats := s.buffer.Stats()
			since := stats
			since.Concealed -= s.before.Concealed
			since.Late -= s.before.Late
			stopped = append(stopped, speakerStop{session: session, packets: s.packets, stats: since})
			s.packets, s.before = 0, stats
		}
		if s.gone && !active && s.buffer.Idle() {
			delete(m.speakers, session)
		}
	}
	return frames, started, stopped
}
