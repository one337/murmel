package jitter

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// testDecoder turns a packet made by audio into samples that name the
// frame: every sample of frame n is n. A replacement is -1, the copy of
// the packet before is the negative frame number below -1000.
type testDecoder struct{ fec bool }

var errBroken = errors.New("broken packet")

// audio is the data of the packet with frames first to first+n-1.
func audio(first, n int) []byte {
	return binary.LittleEndian.AppendUint16([]byte{byte(n)}, uint16(first))
}

func (d testDecoder) Decode(data []byte, samples int) ([]int16, error) {
	if len(data) != 3 || int(data[0])*FrameSize != samples {
		return nil, errBroken
	}
	first := int(binary.LittleEndian.Uint16(data[1:]))
	pcm := make([]int16, samples)
	for i := range pcm {
		pcm[i] = int16(first + i/FrameSize)
	}
	return pcm, nil
}

func (d testDecoder) DecodeFEC(data []byte, samples int, fec bool) ([]int16, error) {
	pcm := make([]int16, samples)
	for i := range pcm {
		pcm[i] = -1
		if fec && d.fec && len(data) == 3 {
			first := int(binary.LittleEndian.Uint16(data[1:])) - samples/FrameSize
			pcm[i] = int16(-1000 - first - i/FrameSize)
		}
	}
	return pcm, nil
}

// arrival is a packet and when it arrives, in ms.
type arrival struct {
	ms float64
	p  Packet
}

// speech is a stream of packets of n frames each, sent in real time from
// ms on, numbered by frames from number on.
func speech(ms float64, number int64, packets, n int) []arrival {
	var a []arrival
	for i := range packets {
		a = append(a, arrival{ms + float64(10*n*i), Packet{
			Number: number + int64(n*i), Frames: n, Data: audio(n*i, n), Final: i == packets-1, Volume: 1,
		}})
	}
	return a
}

// play runs b with the packets for the given number of ticks of 10 ms,
// at 5, 15, … ms, and returns the first sample of each frame; silent ticks
// are quiet.
func play(b *Buffer, t0 time.Time, from, ticks int, packets []arrival) []int {
	packets = slices.Clone(packets)
	slices.SortStableFunc(packets, func(x, y arrival) int {
		switch {
		case x.ms < y.ms:
			return -1
		case x.ms > y.ms:
			return 1
		}
		return 0
	})
	at := func(ms float64) time.Time { return t0.Add(time.Duration(ms * float64(time.Millisecond))) }
	var heard []int
	for i := from; i < from+ticks; i++ {
		now := float64(10*i + 5)
		for len(packets) > 0 && packets[0].ms <= now {
			b.Put(packets[0].p, at(packets[0].ms))
			packets = packets[1:]
		}
		f, ok := b.Next(at(now))
		switch {
		case !ok:
			heard = append(heard, quiet)
		default:
			heard = append(heard, int(f.PCM[FrameSize/2]))
		}
	}
	return heard
}

const quiet = -9999

// trim cuts the quiet frames at both ends and returns how many led.
func trim(heard []int) (lead int, body []int) {
	for lead < len(heard) && heard[lead] == quiet {
		lead++
	}
	end := len(heard)
	for end > lead && heard[end-1] == quiet {
		end--
	}
	return lead, heard[lead:end]
}

func count(n int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = i
	}
	return s
}

func wantHeard(t *testing.T, what string, heard, want []int) {
	t.Helper()
	if _, body := trim(heard); !slices.Equal(body, want) {
		t.Errorf("%s:\nheard %v\nwant  %v", what, body, want)
	}
}

// TestSteadyStream: without trouble every frame plays once, in order, for
// every packet length, after the reserve.
func TestSteadyStream(t *testing.T) {
	for _, n := range []int{1, 2, 4, 6, 12} {
		b := New(testDecoder{}, 3)
		heard := play(b, time.Now(), 0, 300, speech(0, 0, 24, n))
		wantHeard(t, "steady", heard, count(24*n))
		if lead, _ := trim(heard); lead != 3 {
			t.Errorf("%d frames a packet: began after %d frames, want 3", n, lead)
		}
		if s := b.Stats(); s.Concealed != 0 || s.Late != 0 || s.Depth != 3 {
			t.Errorf("%d frames a packet: %+v", n, s)
		}
		if !b.Idle() {
			t.Error("not idle after the end")
		}
	}
}

// TestSwappedPackets: packets within the depth play in order.
func TestSwappedPackets(t *testing.T) {
	a := speech(0, 100, 30, 2)
	for i := 2; i+1 < len(a); i += 5 {
		a[i].ms += 25 // behind the next one
	}
	b := New(testDecoder{}, 4)
	wantHeard(t, "swapped", play(b, time.Now(), 0, 100, a), count(60))
	if s := b.Stats(); s.Concealed != 0 || s.Late != 0 {
		t.Errorf("%+v", s)
	}
}

// TestDuplicates play once.
func TestDuplicates(t *testing.T) {
	a := speech(0, 0, 20, 2)
	wantHeard(t, "duplicates", play(New(testDecoder{}, 3), time.Now(), 0, 100, append(a, speech(3, 0, 20, 2)...)), count(40))
}

// TestLostPackets are replaced in place: by concealment, or by the copy in
// the next packet; the audio around them stays where it is.
func TestLostPackets(t *testing.T) {
	for _, tc := range []struct {
		name string
		lost []int // packets of 2 frames
		fec  bool
		want map[int]int // frames that differ from their number
	}{
		{"one", []int{10}, false, map[int]int{20: -1, 21: -1}},
		{"one with a copy", []int{10}, true, map[int]int{20: -1020, 21: -1021}},
		{"two with a copy of the second", []int{10, 11}, true, map[int]int{20: -1, 21: -1, 22: -1022, 23: -1023}},
		{"five", []int{10, 11, 12, 13, 14}, false, map[int]int{20: -1, 21: -1, 22: -1, 23: -1, 24: -1, 25: -1, 26: -1, 27: -1, 28: -1, 29: -1}},
		{"apart", []int{3, 9, 15}, false, map[int]int{6: -1, 7: -1, 18: -1, 19: -1, 30: -1, 31: -1}},
	} {
		a := speech(0, 0, 25, 2)
		var got []arrival
		for i, p := range a {
			if !slices.Contains(tc.lost, i) {
				got = append(got, p)
			}
		}
		want := count(50)
		for i, v := range tc.want {
			want[i] = v
		}
		b := New(testDecoder{fec: tc.fec}, 13) // deep enough to see the next packet
		wantHeard(t, tc.name, play(b, time.Now(), 0, 120, got), want)
		if s := b.Stats(); s.Concealed != 2*len(tc.lost) {
			t.Errorf("%s: %d concealed, want %d", tc.name, s.Concealed, 2*len(tc.lost))
		}
	}
}

// TestUndecodablePacket counts as lost.
func TestUndecodablePacket(t *testing.T) {
	a := speech(0, 0, 10, 2)
	a[4].p.Data = []byte{1}
	want := count(20)
	want[8], want[9] = -1, -1
	wantHeard(t, "broken", play(New(testDecoder{}, 3), time.Now(), 0, 60, a), want)
}

// TestStreamWithoutEnd: a stream whose last packets are lost ends after
// MaxConceal replaced frames, faded out; the next one plays whole.
func TestStreamWithoutEnd(t *testing.T) {
	for _, number := range []int64{0, 500} { // from the start again, or counting on
		a := speech(0, 0, 10, 2)
		a[9].p.Final = false
		b := New(testDecoder{}, 3)
		heard := play(b, time.Now(), 0, 120, append(a, speech(600, number, 10, 2)...))
		_, body := trim(heard)
		if len(body) < 30+20 {
			t.Fatalf("too little heard: %v", body)
		}
		want := count(20)
		for range MaxConceal {
			want = append(want, -1)
		}
		want[len(want)-1] = 0 // faded: half of -1
		if !slices.Equal(body[:30], want) || body[30] != quiet {
			t.Errorf("first stream %v\nwant %v", body[:31], want)
		}
		if !slices.Equal(body[len(body)-20:], count(20)) {
			t.Errorf("second stream %v", body[len(body)-20:])
		}
	}
}

// TestLongGap: audio goes on in time after a gap longer than what is
// replaced.
func TestLongGap(t *testing.T) {
	a := speech(0, 0, 30, 2)
	a = append(a[:10:10], a[20:]...)
	b := New(testDecoder{}, 25)
	_, body := trim(play(b, time.Now(), 0, 150, a))
	want := count(60)
	for i := 20; i < 40; i++ {
		want[i] = -1
		if i >= 20+MaxConceal {
			want[i] = 0
		}
	}
	if !slices.Equal(body, want) {
		t.Errorf("heard %v\nwant  %v", body, want)
	}
}

// TestDepthFollowsTheNetwork: with delays of up to 60 ms the buffer runs
// dry at first, then has learned: later sentences play without a break,
// the pauses between them do not make it forget, and when the network is
// steady again it gets back to the reserve alone.
func TestDepthFollowsTheNetwork(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	b := New(testDecoder{}, 3)
	t0 := time.Now()
	const sentence, every = 50, 150 // packets, ticks
	tick := 0
	run := func(jitter float64) []int {
		a := speech(float64(10*tick), 0, sentence, 2)
		for i := range a {
			a[i].ms += jitter * rnd.Float64()
		}
		heard := play(b, t0, tick, every, a)
		tick += every
		return heard
	}
	for range 8 {
		run(60)
	}
	depth := b.Stats().Depth
	if depth < 3+4 || depth > 3+6 {
		t.Errorf("depth %d frames with delays of up to 60 ms", depth)
	}
	before := b.Stats()
	for range 5 {
		wantHeard(t, "after learning", run(60), count(2*sentence))
	}
	if s := b.Stats(); s.Concealed != before.Concealed || s.Late != before.Late {
		t.Errorf("after learning: %+v, before %+v", s, before)
	}
	for range 60 {
		run(0)
	}
	if d := b.Stats().Depth; d != 3 {
		t.Errorf("depth %d frames on a steady network, want 3", d)
	}
}

// TestRunsDryAndGoesOn: one delay longer than the depth within a sentence
// is bridged, and the audio goes on later instead of being left out, but
// for the frame or two that bring the buffer back to the depth needed.
func TestRunsDryAndGoesOn(t *testing.T) {
	a := speech(0, 0, 40, 2)
	for i := 20; i < len(a); i++ {
		a[i].ms += 60 // from here on
	}
	heard := play(New(testDecoder{}, 3), time.Now(), 0, 120, a)
	_, body := trim(heard)
	var played []int
	replaced := 0
	for _, v := range body {
		switch v {
		case -1:
			replaced++
		case quiet:
			t.Fatalf("broke off: %v", body)
		default:
			played = append(played, v)
		}
	}
	if len(played) < 78 || !slices.IsSorted(played) || played[len(played)-1] != 79 {
		t.Errorf("played %v", played)
	}
	if replaced < 3 || replaced > 6 {
		t.Errorf("%d frames replaced for a delay of 60 ms over a depth of 30 ms", replaced)
	}
}

// TestShrinksAfterABurst: after a pause in the network its packets come at
// once; the delay they leave behind goes away while the speech goes on.
func TestShrinksAfterABurst(t *testing.T) {
	a := speech(0, 0, 400, 2)
	for i := 20; i < 25; i++ {
		a[i].ms = 490 // up to 90 ms late, all at once
	}
	b := New(testDecoder{}, 3)
	t0 := time.Now()
	play(b, t0, 0, 60, a)
	lag := func(tick int) time.Duration {
		return b.behind(t0.Add(time.Duration(10*tick+5)*time.Millisecond), b.next)
	}
	grown := lag(59)
	rest := slices.DeleteFunc(slices.Clone(a), func(x arrival) bool { return x.ms <= 595 })
	play(b, t0, 60, 400, rest)
	if now := lag(459); grown < 70*time.Millisecond || now > time.Duration(b.depth()+2)*FrameDuration {
		t.Errorf("behind by %v after the burst, %v four seconds later with a depth of %d frames", grown, now, b.depth())
	}
}

// stepDecoder decodes frame n to samples of 100 n.
type stepDecoder struct{ testDecoder }

func (d stepDecoder) Decode(data []byte, samples int) ([]int16, error) {
	pcm, err := d.testDecoder.Decode(data, samples)
	for i := range pcm {
		pcm[i] *= 100
	}
	return pcm, err
}

// TestLeftOutFramesAreBlended: where a frame is left out, the sound goes
// over into the next one without a jump.
func TestLeftOutFramesAreBlended(t *testing.T) {
	a := speech(0, 0, 60, 2)
	for i := range 10 {
		a[i].ms = 180 // at once: far more than the depth
	}
	b := New(stepDecoder{}, 3)
	t0 := time.Now()
	last, played := 0, 0
	for i := range 200 {
		now := float64(10*i + 5)
		for len(a) > 0 && a[0].ms <= now {
			b.Put(a[0].p, t0.Add(time.Duration(a[0].ms)*time.Millisecond))
			a = a[1:]
		}
		f, ok := b.Next(t0.Add(time.Duration(now) * time.Millisecond))
		if !ok {
			continue
		}
		played++
		for _, v := range f.PCM {
			if d := int(v) - last; d < 0 || d > 101 { // rounded once
				t.Fatalf("frame %d jumps from %d to %d", played, last, v)
			}
			last = int(v)
		}
	}
	if played >= 120 || played < 100 {
		t.Errorf("%d of 120 frames played, want some left out", played)
	}
}

// TestAnotherClockAtTheSpeaker: a speaker whose clock runs a little slower
// does not look like a network that gets slower and slower.
func TestAnotherClockAtTheSpeaker(t *testing.T) {
	a := speech(0, 0, 3000, 2)
	for i := range a {
		a[i].ms *= 1.001
	}
	b := New(testDecoder{}, 3)
	play(b, time.Now(), 0, 5900, a)
	if d := b.Stats().Depth; d > 4 {
		t.Errorf("depth %d frames after a minute with a clock 0.1 %% slower, want at most 4", d)
	}
}

// TestNumbersStartAgainWithoutAnEnd: the last packet of a long stream is
// lost and the next one begins at once, from number 0.
func TestNumbersStartAgainWithoutAnEnd(t *testing.T) {
	a := speech(0, 0, 100, 2)
	a = append(a[:99], speech(2000, 0, 20, 2)...)
	_, body := trim(play(New(testDecoder{}, 3), time.Now(), 0, 300, a))
	if len(body) < 40 || !slices.Equal(body[len(body)-40:], count(40)) {
		t.Errorf("heard %v", body)
	}
}

// byPacketNumbers numbers packets one by one, as Murmel did up to 0.7.0.
func byPacketNumbers(a []arrival) []arrival {
	a = slices.Clone(a)
	for i := range a {
		a[i].p.Number = int64(i)
	}
	return a
}

// TestPacketsCountedOneByOne: speakers whose client counts packets instead
// of frames play in order and whole, with swapped and lost packets, from
// the first sentence on.
func TestPacketsCountedOneByOne(t *testing.T) {
	for _, n := range []int{1, 2, 4, 6} {
		b := New(testDecoder{}, 4)
		t0 := time.Now()
		const packets = 24
		for k := range 3 {
			heard := play(b, t0, k*400, 400, byPacketNumbers(speech(float64(4000*k), 0, packets, n)))
			wantHeard(t, "counted by packets", heard, count(packets*n))
		}
		if b.byPacket != (n > 1) {
			t.Errorf("%d frames a packet: counted by packets: %v", n, b.byPacket)
		}
		a := byPacketNumbers(speech(12000, 0, packets, n))
		a = slices.Delete(a, 10, 11)
		a[4].ms += float64(10*n) + 2 // after the next one
		want := count(packets * n)
		for i := range n {
			want[10*n+i] = -1
		}
		b.SetReserve(16)
		wantHeard(t, "swapped and lost", play(b, t0, 1200, 400, a), want)
	}
}

// TestCountingIsLearnedAgain: the numbers of a client that counts frames
// win over an earlier guess.
func TestCountingIsLearnedAgain(t *testing.T) {
	for _, n := range []int{2, 6} {
		b := New(testDecoder{}, 3)
		t0 := time.Now()
		play(b, t0, 0, 200, byPacketNumbers(speech(0, 0, 20, n)))
		if !b.byPacket {
			t.Fatalf("%d frames a packet: packets counted one by one were not recognised", n)
		}
		play(b, t0, 200, 200, speech(2000, 0, 20, n))
		if b.byPacket {
			t.Errorf("%d frames a packet: a stream counted in frames was not recognised", n)
		}
		wantHeard(t, "next sentence", play(b, t0, 400, 200, speech(4000, 0, 20, n)), count(20*n))
	}
}

// TestNextStreamBeforeTheEnd: a key pressed again while the end of the
// sentence still waits in the buffer.
func TestNextStreamBeforeTheEnd(t *testing.T) {
	for _, number := range []int64{0, 45} {
		a := append(speech(0, 0, 20, 2), speech(410, number, 20, 2)...)
		heard := play(New(testDecoder{}, 8), time.Now(), 0, 150, a)
		var played []int
		for _, v := range heard {
			if v != quiet {
				played = append(played, v)
			}
		}
		if want := append(count(40), count(40)...); !slices.Equal(played, want) {
			t.Errorf("next stream from %d: %v", number, played)
		}
	}
}

// TestLatePacketAfterTheEnd begins no new stream.
func TestLatePacketAfterTheEnd(t *testing.T) {
	a := speech(0, 0, 10, 2)
	a[8].ms = 240 // its sentence is over by then
	b := New(testDecoder{}, 3)
	heard := play(b, time.Now(), 0, 60, a)
	want := count(20)
	want[16], want[17] = -1, -1
	wantHeard(t, "late", heard, want)
	if s := b.Stats(); s.Late != 1 {
		t.Errorf("%d late, want 1", s.Late)
	}
}

// playedOn reports whether heard ends with the frames first to last in order,
// complete but for those left out to get back to the depth needed.
func playedOn(heard []int, first, last int) bool {
	_, body := trim(heard)
	n := last - first + 1
	i := len(body) - 1
	for i > 0 && body[i-1] >= first && body[i-1] < body[i] {
		i--
	}
	return i >= 0 && body[i] == first && body[len(body)-1] == last && len(body)-i >= n-n/shrinkEvery
}

// TestHeldUpEndOfTheLastSentence: the last packets of a short sentence are
// lost, all but one that comes much later, within the next sentence or right
// before it. The next sentence is heard whole, and the buffer does not get
// deeper: its packets are not late ones of the sentence before.
func TestHeldUpEndOfTheLastSentence(t *testing.T) {
	const length = 60 // frames
	for _, n := range []int{1, 2, 4, 6} {
		for _, tc := range []struct{ pause, late float64 }{{200, 400}, {300, 400}, {200, 250}, {400, 400}, {500, 480}} {
			a := speech(0, 0, length/n, n)
			held := a[len(a)-2]
			held.ms += tc.late
			a = append(a[:len(a)-2], held)
			a = append(a, speech(600+tc.pause, 0, length/n, n)...)
			b := New(testDecoder{}, 3)
			heard := play(b, time.Now(), 0, 250, a)
			if second := heard[int(600+tc.pause)/10:]; !playedOn(second, 0, length-1) {
				t.Errorf("%d frames a packet, pause %v, late by %v: heard %v", n, tc.pause, tc.late, second)
			}
			if d := b.Stats().Depth; d != 3 {
				t.Errorf("%d frames a packet, pause %v, late by %v: depth %d frames, want 3", n, tc.pause, tc.late, d)
			}
			// Within the next sentence it is a late one, before it a short
			// sentence of its own.
			want := 0
			if held.ms > 600+tc.pause {
				want = 1
			}
			if got := b.Stats().Late; got != want {
				t.Errorf("%d frames a packet, pause %v, late by %v: %d late, want %d", n, tc.pause, tc.late, got, want)
			}
		}
	}
}

// TestGoesOnAfterAStall: the network stops for a moment. Whether the packets
// of that time come all at once and swapped, or are lost, they and what
// follows belong to the same sentence.
func TestGoesOnAfterAStall(t *testing.T) {
	a := speech(0, 0, 100, 2)
	for i := 20; i <= 36; i++ {
		a[i].ms = 730
	}
	a[21], a[23] = a[23], a[21]
	heard := play(New(testDecoder{}, 28), time.Now(), 0, 400, a)
	if !playedOn(heard, 40, 199) {
		t.Errorf("at once: heard %v", heard)
	}

	a = speech(0, 0, 100, 2)
	for i := range 5 {
		a[i].ms += 400 // the stall is as old as the sentence
	}
	a = slices.Delete(a, 5, 25)
	heard = play(New(testDecoder{}, 3), time.Now(), 0, 400, a)
	if !playedOn(heard, 50, 199) {
		t.Errorf("lost: heard %v", heard)
	}
}

// TestForgetsInTime: the depth that a bad network called for goes away within
// three minutes, however little the speaker says and however long the packets
// are.
func TestForgetsInTime(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	for _, n := range []int{2, 6} {
		for _, every := range []int{100, 600, 3000} { // ticks from one sentence of 0.6 s to the next
			b, t0 := New(testDecoder{}, 3), time.Now()
			tick := 0
			run := func(jitter float64) {
				a := speech(float64(10*tick), 0, 60/n, n)
				for i := range a {
					a[i].ms += jitter * rnd.Float64()
				}
				play(b, t0, tick, every, a)
				tick += every
			}
			for range 60 {
				run(150)
			}
			if d := b.Stats().Depth; d < 10 {
				t.Errorf("%d frames a packet, every %d0 ms: depth %d frames with delays of up to 150 ms", n, every, d)
			}
			for range 18000 / every {
				run(0)
			}
			if d := b.Stats().Depth; d != 3 {
				t.Errorf("%d frames a packet, every %d0 ms: depth %d frames after three minutes of a steady network, want 3", n, every, d)
			}
		}
	}
}

// TestFirstPacketAfterASilence does not decide the depth alone: a late one
// after minutes without a word is like any other late one.
func TestFirstPacketAfterASilence(t *testing.T) {
	b, t0 := New(testDecoder{}, 3), time.Now()
	play(b, t0, 0, 1000, speech(0, 0, 400, 2))
	a := speech(300_000, 0, 60, 2)
	a[10].ms += 100
	play(b, t0, 30_000, 200, a)
	if d := b.Stats().Depth; d != 3 {
		t.Errorf("depth %d frames after one late packet, want 3", d)
	}
}

// TestNonsense: numbers and packets that make no sense are ignored or
// begin a new stream; what follows plays.
func TestNonsense(t *testing.T) {
	good := Packet{Number: 10, Frames: 2, Data: audio(0, 2), Volume: 1}
	for name, change := range map[string]func(*Packet){
		"negative number": func(p *Packet) { p.Number = -1 },
		"lowest number":   func(p *Packet) { p.Number = -1 << 63 },
		"highest number":  func(p *Packet) { p.Number = 1<<63 - 1 },
		"no audio":        func(p *Packet) { p.Data = nil },
		"no length":       func(p *Packet) { p.Frames = 0 },
		"negative length": func(p *Packet) { p.Frames = -3 },
		"too long":        func(p *Packet) { p.Frames = MaxPacketFrames + 1 },
		"too large":       func(p *Packet) { p.Data = make([]byte, maxPacketBytes+1) },
	} {
		p := good
		change(&p)
		b := New(testDecoder{}, 3)
		b.Put(p, time.Now())
		if !b.Idle() || b.opened {
			t.Errorf("%s: taken", name)
		}
	}

	// One packet far off within a sentence costs no more than a moment.
	for _, number := range []int64{maxNumber, 5000, 0} {
		a := speech(0, 1000, 40, 2)
		a = append(a, arrival{405, Packet{Number: number, Frames: 2, Data: audio(7000, 2), Volume: 1}})
		_, body := trim(play(New(testDecoder{}, 3), time.Now(), 0, 200, a))
		right := 0
		for i, v := range body {
			if i > 0 && v == body[i-1]+1 {
				right++
			}
		}
		if right < 60 || body[len(body)-1] != 79 {
			t.Errorf("number %d: %d frames in order: %v", number, right, body)
		}
	}
}

// TestBounds floods a buffer with a whole day of packets at once, in both
// directions.
func TestBounds(t *testing.T) {
	b := New(testDecoder{}, 3)
	now := time.Now()
	for i := range int64(5000) {
		n := i
		if i%1000 > 500 {
			n = 20000 - i
		}
		b.Put(Packet{Number: n, Frames: 1, Data: audio(1, 1), Final: i%97 == 0, Volume: 1}, now)
		checkBounds(t, b)
	}
}

// TestStraysWait: packets that do not fit the stream count as waiting, and
// not more of them than fit a buffer are kept.
func TestStraysWait(t *testing.T) {
	b, now := New(testDecoder{}, 3), time.Now()
	b.Put(Packet{Number: 0, Frames: 1, Data: audio(0, 1), Volume: 1}, now)
	for i := range int64(200) {
		b.Put(Packet{Number: 40, Frames: 1, Data: audio(40, 1), Volume: 1}, now.Add(time.Duration(i)*time.Millisecond/2))
		checkBounds(t, b)
	}
	if len(b.strays) == 0 {
		t.Error("a packet 400 ms too early was not set aside")
	}
	b.packets = nil // as if played
	if b.Idle() {
		t.Error("idle although packets wait")
	}
}

// checkBounds fails when b holds more than it may.
func checkBounds(t *testing.T, b *Buffer) {
	t.Helper()
	if len(b.packets) > maxPackets || len(b.after) > maxPackets || len(b.strays) > maxPackets {
		t.Fatalf("%d packets buffered, %d for the next stream, %d strays", len(b.packets), len(b.after), len(b.strays))
	}
	if n := len(b.packets); n > 0 {
		if span := b.packets[n-1].end() - b.start(b.packets[0].pos); span > MaxSpan {
			t.Fatalf("buffered up to %d frames ahead", span)
		}
	}
	if d := b.depth(); d < b.reserve || d > MaxDepth {
		t.Fatalf("depth %d", d)
	}
	if len(b.pcm) > MaxPacketFrames*FrameSize {
		t.Fatalf("%d samples decoded ahead", len(b.pcm))
	}
}

// TestVolume: every frame has the volume of its packet, a replaced one that
// of the packet before.
func TestVolume(t *testing.T) {
	a := speech(0, 0, 4, 2)
	for i, v := range []float64{0.5, 2, 3, 4} {
		a[i].p.Volume = v
	}
	a = slices.Delete(a, 2, 3)
	b := New(testDecoder{}, 6)
	t0 := time.Now()
	var got []float64
	for i := range 30 {
		now := t0.Add(time.Duration(10*i+5) * time.Millisecond)
		for len(a) > 0 && a[0].ms <= float64(10*i+5) {
			b.Put(a[0].p, t0.Add(time.Duration(a[0].ms)*time.Millisecond))
			a = a[1:]
		}
		if f, ok := b.Next(now); ok {
			got = append(got, f.Volume)
		}
	}
	if want := []float64{0.5, 0.5, 2, 2, 2, 2, 4, 4}; !slices.Equal(got, want) {
		t.Errorf("volumes %v, want %v", got, want)
	}
}

// Every frame carries the context of the packet it came from; a replaced
// frame keeps that of the packet before.
func TestContext(t *testing.T) {
	a := speech(0, 0, 4, 2)
	for i, c := range []uint32{3, 0, 2, 3} {
		a[i].p.Context = c
	}
	a = slices.Delete(a, 2, 3)
	b := New(testDecoder{}, 6)
	t0 := time.Now()
	var got []uint32
	for i := range 30 {
		now := t0.Add(time.Duration(10*i+5) * time.Millisecond)
		for len(a) > 0 && a[0].ms <= float64(10*i+5) {
			b.Put(a[0].p, t0.Add(time.Duration(a[0].ms)*time.Millisecond))
			a = a[1:]
		}
		if f, ok := b.Next(now); ok {
			got = append(got, f.Context)
		}
	}
	if want := []uint32{3, 3, 0, 0, 0, 0, 3, 3}; !slices.Equal(got, want) {
		t.Errorf("contexts %v, want %v", got, want)
	}
}
