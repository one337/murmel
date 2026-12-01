package ui

import (
	"testing"

	"github.com/one337/murmel/internal/bus"
)

// The meter's colour follows what happens to the voice as the voice
// engine reports it: green only while it is really sent.
func TestLevelState(t *testing.T) {
	for _, tc := range []struct {
		name string
		ev   bus.InputLevel
		want meterState
	}{
		{"quiet", bus.InputLevel{}, meterQuiet},
		{"sent", bus.InputLevel{Transmitting: true, Detected: true}, meterTalking},
		{"held back (muted, not allowed to speak, key not held, not connected)", bus.InputLevel{Detected: true}, meterDetected},
		{"too loud", bus.InputLevel{Transmitting: true, Detected: true, Clipping: true}, meterClipping},
	} {
		if got := levelState(tc.ev); got != tc.want {
			t.Errorf("%s: levelState = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestGTKVoiceMeterFollowsWhatIsSent(t *testing.T) {
	needGTK(t)
	var m *voiceMeter
	onMain(func() { m = newVoiceMeter() })
	for _, tc := range []struct {
		name  string
		ev    bus.InputLevel
		class string
	}{
		{"sent", bus.InputLevel{LevelDB: -20, Transmitting: true, Detected: true}, "transmitting"},
		{"held back", bus.InputLevel{LevelDB: -20, Detected: true}, "detected"},
		{"too loud", bus.InputLevel{LevelDB: -1, Transmitting: true, Detected: true, Clipping: true}, "clipping"},
		{"quiet", bus.InputLevel{LevelDB: -70}, ""},
	} {
		var classes map[string]bool
		onMain(func() {
			m.push(tc.ev)
			classes = map[string]bool{}
			for _, c := range []string{"transmitting", "detected", "clipping"} {
				classes[c] = m.root.HasCSSClass(c)
			}
		})
		for c, on := range classes {
			if on != (c == tc.class) {
				t.Errorf("%s: class %q set = %v", tc.name, c, on)
			}
		}
	}
}
