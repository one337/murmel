// Package jitter puts the voice packets of one speaker back into order and
// in time: the network delivers them late, swapped or not at all, the sound
// output wants 10 ms every 10 ms.
//
// A Buffer holds the encoded packets by position and decodes a packet only
// when it is due, so one that arrives late or out of order still finds its
// place and the decoder sees the packets in order. Time counts in frames of
// 10 ms; Next hands out one frame per call and is the clock.
//
//   - A missing packet is replaced: from the copy the next packet carries
//     (Opus FEC), if it has one, else by the decoder's concealment, for at
//     most MaxConceal frames; then the stream ends.
//   - The depth, the time between the arrival of the fastest packets and
//     their playback, is what the measured delays call for (see delays) and
//     a reserve on top, as in the official client. It outlasts the
//     speaker's pauses for a minute or two. It grows at once when the buffer
//     runs dry although packets still come, and shrinks frame by frame.
//   - Everything from the network is bounded: the numbers are only compared
//     within MaxSpan frames, a number outside starts a new stream.
//   - A packet whose number does not fit the time it came at, like one of
//     the sentence before that was held up, is set aside: the next packets
//     show whether it stands alone or a new stream has begun (see astray).
//
// A Buffer is not safe for concurrent use.
package jitter

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/one337/murmel/internal/audio/pipeline"
)

const (
	// FrameSize is one frame: 10 ms of mono sound at 48 kHz.
	FrameSize = pipeline.FrameSize
	// FrameDuration is the length of one frame.
	FrameDuration = pipeline.FrameDuration
	// MaxDepth bounds the depth, in frames.
	MaxDepth = 30
	// MaxSpan bounds the buffered part of a stream, in frames.
	MaxSpan = 60
	// MaxConceal is how long lost audio is replaced, in frames.
	MaxConceal = 10
	// maxPackets bounds the number of buffered packets.
	maxPackets = MaxSpan
	// MaxPacketFrames is the longest packet Opus allows: 120 ms.
	MaxPacketFrames = 12
	// maxPacketBytes is the largest packet Opus allows: 6 frames of 20 ms
	// with 1275 bytes each, and their header.
	maxPacketBytes = 6*1275 + 7
	// maxNumber is the largest packet number taken: 497 days of speech
	// without a pause, and small enough to count in nanoseconds.
	maxNumber = 1 << 32
	// maxLate is how far behind, in frames, a packet that comes while the
	// end of its stream is being played is taken for a late one and not
	// for the first of the next stream.
	maxLate = 3
	// lateAfterEnd is how long after its end packets of a stream are still
	// expected.
	lateAfterEnd = 60 * time.Millisecond
	// tooEarly is how much earlier than the fastest packet, by its number, a
	// packet has to come to be taken for one of another stream.
	tooEarly = 100 * time.Millisecond
	// shrinkEvery is the pause, in frames, between two frames left out to
	// get back to the depth needed.
	shrinkEvery = 20
)

// Decoder decodes the packets of one speaker (implemented by
// *opus.Decoder). Empty data conceals a loss.
type Decoder interface {
	Decode(data []byte, samples int) ([]int16, error)
	// DecodeFEC decodes the copy of the packet before that data carries,
	// or conceals if there is none.
	DecodeFEC(data []byte, samples int, fec bool) ([]int16, error)
}

// Packet is a received voice packet.
type Packet struct {
	// Number is the packet's number from the network.
	Number int64
	// Frames is the length of the audio in frames of 10 ms.
	Frames int
	// Data is the encoded audio; the buffer keeps it.
	Data []byte
	// Final marks the last packet of a stream.
	Final bool
	// Volume is the factor to play the packet at.
	Volume float64
	// Context is the packet's audio context from the network, handed on
	// to its frames unchanged.
	Context uint32
}

// Frame is 10 ms of sound to play, with the Volume and Context of the
// packet it came from.
type Frame struct {
	PCM     []int16
	Volume  float64
	Context uint32
}

// Stats counts what a Buffer did since its creation, in frames.
type Stats struct {
	// Concealed frames were not there in time.
	Concealed int
	// Late packets came after their audio was due.
	Late int
	// Depth is the present depth.
	Depth int
	// Delay is how long after the fastest packets the last frame played:
	// Depth in effect, and more while the buffer is getting back to it.
	Delay time.Duration
	// Packet is the length of the last packet, in frames.
	Packet int
}

type packet struct {
	Packet
	pos     int64 // position in the stream, in frames
	arrived time.Time
}

func (p *packet) end() int64 { return p.pos + int64(p.Frames) }

// Buffer is the receive buffer of one speaker.
type Buffer struct {
	dec Decoder
	// reserve is the depth beyond what the delays call for, in frames.
	reserve int

	delays  delays
	packets []packet // by position, without overlap of equal positions
	// after holds the packets of the next stream that arrived before the
	// end of the present one was played.
	after []packet
	// strays holds the packets that do not fit the stream and came after
	// the last one that did.
	strays []packet

	// playing: the stream has begun; next is the position due next.
	playing bool
	next    int64
	// final is the position after the last packet of the stream, once it
	// arrived.
	hasFinal bool
	final    int64
	ended    time.Time // when the last stream ended
	endPos   int64

	// How positions follow from numbers: base + (number - base) × step.
	base   int64
	opened bool // a stream is there; base and last are set
	last   packet
	// byPacket: the speaker's client numbers packets one by one whatever
	// they hold (Murmel up to 0.7.0) instead of counting frames. asFrames
	// counts packets in a row that contradict that.
	byPacket bool
	asFrames int

	pcm       []int16 // decoded, not played yet
	volume    float64 // of the packet pcm came from
	context   uint32  // likewise
	concealed int     // frames replaced in a row
	sinceCut  int     // frames since the last one left out
	stats     Stats
}

// New returns an empty buffer that decodes with dec and has a reserve of
// the given number of frames.
func New(dec Decoder, reserve int) *Buffer {
	b := &Buffer{dec: dec, volume: 1}
	b.SetReserve(reserve)
	return b
}

// SetReserve sets the reserve in frames, within 1 and MaxDepth.
func (b *Buffer) SetReserve(frames int) { b.reserve = max(1, min(MaxDepth, frames)) }

// Stats returns the counters.
func (b *Buffer) Stats() Stats {
	s := b.stats
	s.Depth = b.depth()
	s.Packet = b.last.Frames
	return s
}

// Idle reports whether nothing is playing or waiting to be played.
func (b *Buffer) Idle() bool {
	return !b.playing && len(b.packets) == 0 && len(b.after) == 0 && len(b.strays) == 0
}

func (b *Buffer) depth() int { return min(MaxDepth, b.delays.depth()+b.reserve) }

// Put adds a packet that arrived at now. A packet that makes no sense is
// ignored.
func (b *Buffer) Put(p Packet, now time.Time) {
	if p.Number < 0 || p.Number > maxNumber || p.Frames < 1 || p.Frames > MaxPacketFrames ||
		len(p.Data) == 0 || len(p.Data) > maxPacketBytes {
		return
	}
	b.put(p, now)
}

func (b *Buffer) put(p Packet, now time.Time) {
	if !b.opened {
		if now.Sub(b.ended) < lateAfterEnd && p.Number < b.endPos && b.endPos-p.Number <= MaxSpan {
			b.stats.Late++
			return
		}
		b.open(p)
	}
	b.learnNumbering(p)
	pos := b.position(p)
	if b.hasFinal && (len(b.after) > 0 || pos >= b.final || pos < b.start(pos)-maxLate) {
		b.keepForNext(packet{Packet: p, arrived: now})
		return
	}
	if pos < b.start(pos)-MaxSpan {
		// Far behind: the speaker's client counts from the start again.
		b.close(now)
		b.open(p)
		pos = b.position(p)
	}
	q := packet{Packet: p, pos: pos, arrived: now}
	if b.astray(q) {
		return
	}
	b.last = q
	b.delays.observe(q.transit(), now)
	if b.playing && q.end() <= b.next {
		// Its time has passed. If the buffer ran dry waiting for it, the
		// speaker's audio just takes longer: go on from here, deeper by
		// the time it took.
		if len(b.packets) > 0 || b.next-q.pos > int64(b.concealed) {
			b.stats.Late++
			return
		}
		b.next = q.pos
	} else if b.playing && len(b.packets) == 0 && q.pos < b.next && b.next-q.pos <= int64(b.concealed) {
		b.next = q.pos
	}
	i, found := slices.BinarySearchFunc(b.packets, q.pos, func(p packet, pos int64) int { return cmp.Compare(p.pos, pos) })
	if found {
		return // a duplicate
	}
	b.packets = slices.Insert(b.packets, i, q)
	if p.Final {
		b.hasFinal, b.final = true, q.end()
	}
	b.bound()
}

// astray sets q aside and reports true if it does not fit the stream. The
// next packet that does fit shows that the strays were late ones of some
// stream before. When none comes any more, the stream runs dry, and they are
// the next one; so they have to fit each other.
func (b *Buffer) astray(q packet) bool {
	if !b.playing && len(b.packets) == 0 {
		return false // nothing to compare with
	}
	n := len(b.strays)
	fits := b.fits(q, b.last, b.delays.fastest()) ||
		b.byPacket && b.asFrames > 0 // the positions may be wrong, see learnNumbering
	if fits || n > 0 && !b.fits(q, b.strays[n-1], b.fastestStray()) {
		b.stats.Late += n
		b.strays = b.strays[:0]
	}
	if fits {
		return false
	}
	if len(b.strays) == maxPackets {
		b.strays = slices.Delete(b.strays, 0, 1)
	}
	b.strays = append(b.strays, q)
	return true
}

// fits reports whether q can belong to the stream of which last is the last
// packet and fastest the transit of the fastest one: not if it goes back to a
// number so old that no depth could wait for it, nor if it comes much too
// early.
func (b *Buffer) fits(q, last packet, fastest time.Duration) bool {
	last.pos = b.position(last.Packet) // the numbering may have changed
	if q.pos < last.pos && q.transit()-last.transit() >= MaxDepth*FrameDuration {
		return false
	}
	return fastest-q.transit() < tooEarly
}

// fastestStray is the transit of the fastest stray.
func (b *Buffer) fastestStray() time.Duration {
	fastest := time.Duration(math.MaxInt64)
	for _, q := range b.strays {
		q.pos = b.position(q.Packet)
		fastest = min(fastest, q.transit())
	}
	return fastest
}

// transit is the arrival time minus the position, against an arbitrary
// origin.
func (p *packet) transit() time.Duration {
	return p.arrived.Sub(origin) - time.Duration(p.pos)*FrameDuration
}

// origin makes durations out of arrival times, on the monotonic clock.
var origin = time.Now()

// open begins a stream with p.
func (b *Buffer) open(p Packet) {
	b.opened, b.base, b.last = true, p.Number, packet{}
	b.hasFinal, b.playing, b.concealed = false, false, 0
	b.asFrames = 0
	b.stats.Late += len(b.strays)
	b.strays = b.strays[:0]
	b.delays.restart()
}

// close ends the stream.
func (b *Buffer) close(now time.Time) {
	b.opened, b.playing, b.hasFinal = false, false, false
	b.ended, b.endPos = now, b.next
	b.packets = b.packets[:0]
	b.pcm = nil
	b.concealed = 0
}

// keepForNext keeps a packet of the next stream: of one stream only, so
// that what waits stays short, and its newest packets.
func (b *Buffer) keepForNext(p packet) {
	if n := len(b.after); n > 0 && b.after[n-1].Final {
		b.after = b.after[:0]
	}
	if len(b.after) == maxPackets {
		b.after = slices.Delete(b.after, 0, 1)
	}
	b.after = append(b.after, p)
}

// begin turns to the packets of the next stream that came already.
func (b *Buffer) begin() {
	waiting := append(b.after, b.strays...)
	b.after, b.strays = nil, nil
	if len(waiting) > 0 {
		b.ended = time.Time{} // they are not late ones of the last stream
	}
	for _, p := range waiting {
		b.put(p.Packet, p.arrived)
	}
}

// start is the position the stream has reached: the one due next, or the
// first that waits; pos for an empty stream.
func (b *Buffer) start(pos int64) int64 {
	switch {
	case b.playing:
		return b.next
	case len(b.packets) > 0:
		return b.packets[0].pos
	}
	return pos
}

// position is where p belongs in the stream.
func (b *Buffer) position(p Packet) int64 {
	if b.byPacket {
		return b.base + (p.Number-b.base)*int64(p.Frames)
	}
	return p.Number
}

// learnNumbering finds out whether the numbers count packets or frames. A
// packet of several frames whose successor comes fewer numbers later shows
// that they count packets: counted in frames, the two would overlap.
func (b *Buffer) learnNumbering(p Packet) {
	q := b.last
	if q.Frames < 2 || p.Frames != q.Frames {
		return
	}
	d := p.Number - q.Number
	switch {
	case d == 0:
	case -int64(q.Frames) < d && d < int64(q.Frames):
		b.asFrames = 0
		b.setByPacket(true)
	case d == int64(q.Frames):
		// Only when every packet between was lost does a count of packets
		// look like this, time after time.
		if b.asFrames++; b.asFrames >= 5 {
			b.setByPacket(false)
		}
	default:
		b.asFrames = 0
	}
}

// setByPacket changes the numbering and moves the waiting packets.
func (b *Buffer) setByPacket(on bool) {
	if b.byPacket == on {
		return
	}
	b.byPacket = on
	b.delays.restart()
	if !on && b.playing {
		// The positions so far were too far apart; go on with the next
		// packet.
		b.playing = false
		b.base = b.last.Number
		b.packets = b.packets[:0]
		b.hasFinal = false
		return
	}
	for i := range b.packets {
		q := &b.packets[i]
		q.pos = b.position(q.Packet)
		if q.Final {
			b.final = q.end()
		}
	}
	slices.SortStableFunc(b.packets, func(p, q packet) int { return cmp.Compare(p.pos, q.pos) })
	b.bound()
	for _, q := range b.packets {
		b.delays.observe(q.transit(), q.arrived)
	}
}

// bound keeps the buffered part within MaxSpan and maxPackets: when the
// packets reach further, playback goes on with the newest ones.
func (b *Buffer) bound() {
	if len(b.packets) == 0 {
		return
	}
	newest := b.packets[len(b.packets)-1]
	if newest.end()-b.start(newest.pos) <= MaxSpan && len(b.packets) <= maxPackets {
		return
	}
	from := newest.end() - int64(b.depth()+newest.Frames)
	i := 0
	for i < len(b.packets)-1 && b.packets[i].pos < from {
		i++
	}
	b.packets = slices.Delete(b.packets, 0, i)
	b.next = b.packets[0].pos
	b.pcm = nil
	b.concealed = 0
}

// Next returns the frame due at now; ok is false while the speaker is
// silent. It is called once for every 10 ms.
func (b *Buffer) Next(now time.Time) (f Frame, ok bool) {
	if !b.playing {
		if len(b.packets) == 0 || b.behind(now, b.packets[0].pos) < time.Duration(b.depth())*FrameDuration {
			return Frame{}, false
		}
		b.playing, b.next, b.concealed, b.sinceCut = true, b.packets[0].pos, 0, 0
	}
	pcm, ok := b.frame(now)
	if !ok {
		return Frame{}, false
	}
	b.stats.Delay = b.behind(now, b.next-1)
	// Deeper than needed: leave out one frame, blended into the next.
	b.sinceCut++
	if b.concealed == 0 && b.sinceCut >= shrinkEvery &&
		b.behind(now, b.next) >= time.Duration(b.depth()+2)*FrameDuration {
		if after, ok := b.frame(now); ok {
			pcm = pipeline.Blend(pcm, after)
		}
		b.sinceCut = 0
	}
	return Frame{PCM: pcm, Volume: b.volume, Context: b.context}, true
}

// behind is the time since the fastest packet for pos arrived or would
// have arrived: the depth, if pos is played now.
func (b *Buffer) behind(now time.Time, pos int64) time.Duration {
	return now.Sub(origin) - time.Duration(pos)*FrameDuration - b.delays.fastest()
}

// frame returns the frame at next and moves on; ok is false when the
// stream is over.
func (b *Buffer) frame(now time.Time) (pcm []int16, ok bool) {
	if len(b.pcm) == 0 {
		if !b.hasFinal || b.next < b.final {
			b.decode()
		}
		if len(b.pcm) == 0 {
			b.close(now)
			b.begin()
			return nil, false
		}
	}
	pcm, b.pcm = b.pcm[:FrameSize:FrameSize], b.pcm[FrameSize:]
	b.next++
	return pcm, true
}

// decode fills pcm with the audio from next on: the packet there, or a
// replacement. It leaves pcm nil when there is nothing left to replace.
func (b *Buffer) decode() {
	b.pcm = nil
	for len(b.packets) > 0 && b.packets[0].end() <= b.next {
		b.packets = slices.Delete(b.packets, 0, 1) // overtaken
	}
	if len(b.packets) > 0 && b.packets[0].pos <= b.next {
		p := b.packets[0]
		b.packets = slices.Delete(b.packets, 0, 1)
		pcm, err := b.dec.Decode(p.Data, p.Frames*FrameSize)
		if err == nil && len(pcm) == p.Frames*FrameSize {
			b.pcm = pcm[(b.next-p.pos)*FrameSize:]
			b.volume = p.Volume
			b.context = p.Context
			b.concealed = 0
			return
		}
		// Not decodable: as good as lost.
	}
	frames := 1
	var fec []byte
	if len(b.packets) > 0 {
		// The packet after the gap may carry a copy of the one before it.
		if p := b.packets[0]; p.pos-b.next == int64(p.Frames) && b.concealed+p.Frames <= MaxConceal {
			frames, fec = p.Frames, p.Data
		}
	}
	b.concealed += frames
	b.stats.Concealed += frames
	if b.concealed > MaxConceal {
		if len(b.packets) > 0 {
			b.pcm = make([]int16, FrameSize) // silent until the audio goes on
		}
		return
	}
	pcm, err := b.dec.DecodeFEC(fec, frames*FrameSize, fec != nil)
	if err != nil || len(pcm) != frames*FrameSize {
		pcm = make([]int16, frames*FrameSize)
	}
	if b.concealed == MaxConceal && len(b.packets) == 0 {
		fade(pcm[len(pcm)-FrameSize:])
	}
	b.pcm = pcm
}

// fade lowers a frame to silence.
func fade(pcm []int16) {
	for i := range pcm {
		pcm[i] = int16(int(pcm[i]) * (len(pcm) - i) / len(pcm)) //nolint:gosec // not larger than before
	}
}
