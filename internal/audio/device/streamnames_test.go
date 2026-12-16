package device

import (
	"testing"
	"time"

	"github.com/gen2brain/malgo"
)

// The sound server gets Murmel's name, not the program's file name.
func TestContextConfigNamesMurmel(t *testing.T) {
	name := cString(appName)
	if string(name) != "Murmel\x00" {
		t.Errorf("application name %q, want %q", name, "Murmel\x00")
	}
	if cfg := contextConfig(name); cfg.Pulse.PApplicationName != &name[0] {
		t.Error("the context configuration does not carry the application name")
	}
}

// Each stream carries its own name; without one the audio library names
// it as before.
func TestStreamConfigsNameTheStreams(t *testing.T) {
	p := streamConfigs(Config{CaptureStream: "Mic", PlaybackStream: "Voice"})
	if got := p.capture.Pulse.StreamNameCapture; got != "Mic" {
		t.Errorf("capture stream named %q, want %q", got, "Mic")
	}
	if got := p.playback.Pulse.StreamNamePlayback; got != "Voice" {
		t.Errorf("playback stream named %q, want %q", got, "Voice")
	}
	if p.capture.Pulse.StreamNamePlayback != "" || p.playback.Pulse.StreamNameCapture != "" {
		t.Errorf("a stream got the other one's name: %+v / %+v", p.capture.Pulse, p.playback.Pulse)
	}
	if q := streamConfigs(Config{}); q.capture.Pulse != (malgo.PulseDeviceConfig{}) || q.playback.Pulse != (malgo.PulseDeviceConfig{}) {
		t.Errorf("unnamed streams got names: %+v / %+v", q.capture.Pulse, q.playback.Pulse)
	}
}

// A request's stream names reach the device configuration, with the rest
// of the request and the devices it resolved to.
func TestConfigForCarriesTheRequest(t *testing.T) {
	id := &malgo.DeviceID{}
	r := Request{CaptureOnly: true, PlaybackOnly: true, PlaybackPeriod: 30 * time.Millisecond, CaptureStream: "Mic", PlaybackStream: "Voice"}
	got := configFor(r, Config{CaptureID: id, PlaybackID: id})
	want := Config{CaptureID: id, PlaybackID: id, CaptureOnly: true, PlaybackOnly: true, PlaybackPeriod: 30 * time.Millisecond, CaptureStream: "Mic", PlaybackStream: "Voice"}
	if got != want {
		t.Errorf("config %+v, want %+v", got, want)
	}
}

// recorder keeps the last request it was asked to open.
type recorder struct {
	last Request
}

func (r *recorder) Devices() (*List, error) { return &List{Capture: []Info{{Name: "mic"}}}, nil }

func (r *recorder) Open(q Request) (Stream, error) { r.last = q; return nil, nil }

// WithStreamNames names the streams of every request, keeps names a
// request brings along and leaves the rest of it alone.
func TestWithStreamNames(t *testing.T) {
	rec := &recorder{}
	named := WithStreamNames(rec, "Mic", "Voice")
	r := Request{Capture: "c", Playback: "p", CaptureOnly: true, PlaybackPeriod: 20 * time.Millisecond}
	if _, err := named.Open(r); err != nil {
		t.Fatal(err)
	}
	want := r
	want.CaptureStream, want.PlaybackStream = "Mic", "Voice"
	if rec.last != want {
		t.Errorf("opened %+v, want %+v", rec.last, want)
	}
	if _, err := named.Open(Request{CaptureStream: "own", PlaybackStream: "mine"}); err != nil {
		t.Fatal(err)
	}
	if rec.last.CaptureStream != "own" || rec.last.PlaybackStream != "mine" {
		t.Errorf("the request's own names were replaced: %+v", rec.last)
	}
	if list, err := named.Devices(); err != nil || len(list.Capture) != 1 || list.Capture[0].Name != "mic" {
		t.Errorf("devices %+v, %v; want the wrapped system's", list, err)
	}
}
