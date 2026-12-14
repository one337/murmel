package jitter

import (
	"encoding/binary"
	"slices"
	"testing"
	"time"
)

// FuzzBuffer feeds a buffer with whatever a network may deliver: packets
// with any number, length and content at any time. The buffer stays within
// its bounds, falls silent when nothing more comes, and afterwards plays a
// speaker as if nothing had been: the first sentence may still suffer from
// what was learned, the second is whole but for the frames left out on the
// way back to a smaller depth.
func FuzzBuffer(f *testing.F) {
	packet := func(kind byte, number int64, frames byte, late byte) []byte {
		return append(binary.LittleEndian.AppendUint64([]byte{kind}, uint64(number)), frames, late)
	}
	var steady, odd []byte
	for i := range int64(40) {
		steady = append(steady, packet(1, 2*i, 2, 2)...)
		odd = append(odd, packet(byte(i%4), i*i*i*977-5000, byte(i%15), byte(i*31))...)
	}
	f.Add(steady)
	f.Add(odd)
	f.Add(packet(3, 1<<62, 12, 0))
	f.Add(slices.Concat(packet(1, 1<<50, 12, 0), packet(1, 0, 1, 3), packet(1, 1, 12, 1), packet(2, 2, 12, 1)))
	f.Fuzz(func(t *testing.T, data []byte) {
		b := New(testDecoder{fec: len(data)%2 == 0}, 3)
		now := time.Now()
		next := func() bool {
			frame, ok := b.Next(now)
			if ok != (len(frame.PCM) == FrameSize) {
				t.Fatalf("%d samples, playing %v", len(frame.PCM), ok)
			}
			checkBounds(t, b)
			now = now.Add(FrameDuration)
			return ok
		}
		last := int64(0)
		for len(data) >= 11 {
			number := int64(binary.LittleEndian.Uint64(data[1:]))
			if data[0]&4 != 0 {
				number = last + number%100 // near the one before
			}
			last = number
			p := Packet{Number: number, Frames: int(int8(data[9])), Final: data[0]&2 != 0, Volume: 1, Data: data[:1]}
			if data[0]&1 != 0 {
				p.Data = audio(0, max(0, p.Frames))
			}
			b.Put(p, now)
			checkBounds(t, b)
			for range data[10] % 8 {
				next()
			}
			data = data[11:]
		}
		for i := 0; !b.Idle(); i++ {
			if i > 2*(MaxSpan+MaxConceal+MaxDepth) {
				t.Fatal("does not fall silent")
			}
			next()
		}
		now = now.Add(time.Second)
		for i := range 2 {
			heard := play(b, now, 0, 200, speech(0, 0, 30, 2))
			now = now.Add(2 * time.Second)
			if i == 0 {
				continue
			}
			_, body := trim(heard)
			whole := len(body) >= 60-60/shrinkEvery && len(body) <= 60 && body[0] == 0 && body[len(body)-1] >= 58
			for k := 1; whole && k < len(body); k++ {
				whole = body[k] > body[k-1]
			}
			if !whole {
				t.Fatalf("a sentence afterwards: %v", body)
			}
		}
	})
}
