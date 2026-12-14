package pipeline

// Blend goes over from frame a to frame b of the same length within the
// length of one: it stands for both where a frame has to be left out.
func Blend(a, b []int16) []int16 {
	out := make([]int16, len(a))
	for i := range out {
		out[i] = int16((int(a[i])*(len(a)-i) + int(b[i])*i) / len(a)) //nolint:gosec // between a and b
	}
	return out
}
