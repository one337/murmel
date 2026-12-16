package ui

import (
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// waitRequest waits for a request audio opened that matches.
func waitRequest(t *testing.T, audio *audiotest.Requests, what string, match func(device.Request) bool) device.Request {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		for _, r := range audio.Seen() {
			if match(r) {
				return r
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: never opened; requests %+v", what, audio.Seen())
		}
	}
}

// Event sounds play on a stream of their own name.
func TestGTKEventSoundStreamIsNamed(t *testing.T) {
	needGTK(t)
	audio := &audiotest.Requests{}
	_, b := appWithSound(t, settings.NewMemory(), audio)
	b.Emit(bus.Connected{SelfSession: 1, Users: []bus.UserInfo{{Session: 1, Name: "me"}, {Session: 7, Name: "peer"}}})
	b.Emit(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: "hi"})
	r := waitRequest(t, audio, "event sound", func(r device.Request) bool { return r.PlaybackOnly })
	if r.PlaybackStream != "Event sounds" {
		t.Errorf("event sound stream named %q, want %q", r.PlaybackStream, "Event sounds")
	}
}

// The idle microphone listens on a stream named for the level it shows.
func TestGTKIdleMicStreamIsNamed(t *testing.T) {
	needGTK(t)
	audio := &audiotest.Requests{}
	startIdleMic(t, settings.NewMemory(), audio)
	r := waitRequest(t, audio, "idle microphone", func(r device.Request) bool { return r.CaptureOnly })
	if r.CaptureStream != "Microphone level" {
		t.Errorf("idle microphone stream named %q, want %q", r.CaptureStream, "Microphone level")
	}
}
