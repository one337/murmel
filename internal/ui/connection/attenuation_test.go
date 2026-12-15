package connection

import (
	"testing"

	"github.com/one337/murmel/internal/audio/engine"
)

// Every value of the listener-attenuation setting reaches the engine as
// its mode; anything else plays listened voice unchanged.
func TestListenerAttenuationSetting(t *testing.T) {
	for v, want := range map[string]engine.Attenuation{
		"off":    engine.AttenuateOff,
		"talk":   engine.AttenuateTalk,
		"always": engine.AttenuateAlways,
		"":       engine.AttenuateOff,
		"loud":   engine.AttenuateOff,
	} {
		if got := listenerAttenuation(v); got != want {
			t.Errorf("%q: mode %d, want %d", v, got, want)
		}
	}
}
