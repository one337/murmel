package connection

import (
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
)

// The voice streams of a connection are named for the system's volume
// controls: the microphone and the others' voices.
func TestGTKVoiceStreamsAreNamed(t *testing.T) {
	needGTK(t)
	devs := &audiotest.Requests{}
	s := newSessionWith(t, "", devs)
	m := startMurmur(t)
	s.connect(t, m)
	var seen []device.Request
	for deadline := time.Now().Add(10 * time.Second); len(seen) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the connection never opened its sound devices")
		}
		seen = devs.Seen()
	}
	for _, r := range seen {
		if r.PlaybackOnly || r.CaptureOnly {
			continue
		}
		if r.CaptureStream != "Microphone" || r.PlaybackStream != "Voice" {
			t.Errorf("voice streams named %q and %q, want %q and %q", r.CaptureStream, r.PlaybackStream, "Microphone", "Voice")
		}
		return
	}
	t.Fatalf("no voice request with both streams among %+v", seen)
}
