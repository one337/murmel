package pipeline

import "testing"

func TestBlend(t *testing.T) {
	a, b := make([]int16, FrameSize), make([]int16, FrameSize)
	for i := range a {
		a[i], b[i] = 32767, -32768
	}
	out := Blend(a, b)
	if out[0] != 32767 || out[FrameSize-1] > -32600 || out[FrameSize/2] > 1 || out[FrameSize/2] < -1 {
		t.Errorf("begins at %d, %d in the middle, ends at %d", out[0], out[FrameSize/2], out[FrameSize-1])
	}
	for i := 1; i < len(out); i++ {
		if out[i] > out[i-1] {
			t.Fatalf("rises at %d", i)
		}
	}
	if a[0] != 32767 || b[0] != -32768 {
		t.Error("changed its arguments")
	}
}
