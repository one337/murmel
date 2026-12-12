package device

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// snapctl answers as code; a stand-in script on PATH.
func snapctl(t *testing.T, code int) {
	t.Helper()
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\n[ \"$1 $2\" = \"is-connected audio-record\" ] || exit 9\nexit %d\n", code)
	if err := os.WriteFile(filepath.Join(dir, "snapctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// In a Snap, snapctl decides: 0 allowed, 1 not; no answer tries the
// microphone. Outside a Snap it is allowed whatever snapctl would say.
func TestCaptureAllowedAsSnapctlSays(t *testing.T) {
	t.Setenv("SNAP_NAME", "murmel")
	for _, tt := range []struct {
		code int
		want bool
	}{{0, true}, {1, false}, {2, true}} {
		snapctl(t, tt.code)
		if got := CaptureAllowed(); got != tt.want {
			t.Errorf("snapctl exit %d: allowed %v, want %v", tt.code, got, tt.want)
		}
	}
	snapctl(t, 1)
	if err := os.Unsetenv("SNAP_NAME"); err != nil {
		t.Fatal(err)
	}
	if !CaptureAllowed() {
		t.Error("outside a Snap: not allowed")
	}
}

// Without the microphone allowed, a request for it fails before any sound
// system is asked (the test opens no device: it would fail the other way).
func TestSystemDoesNotTryAMicrophoneNotAllowed(t *testing.T) {
	// Should the check be missing, no sound system may be reachable
	// either: no sound server, an ALSA without devices.
	dir := t.TempDir()
	empty := filepath.Join(dir, "asound.conf")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("PULSE_SERVER", "unix:"+filepath.Join(dir, "none"))
	t.Setenv("PIPEWIRE_RUNTIME_DIR", dir)
	t.Setenv("ALSA_CONFIG_PATH", empty)
	t.Setenv("SNAP_NAME", "murmel")
	snapctl(t, 1)
	for _, r := range []Request{{}, {CaptureOnly: true}} {
		_, err := System{}.Open(r)
		if !errors.Is(err, ErrCaptureNotAllowed) || !errors.Is(err, ErrCapture) {
			t.Errorf("%+v: %v, want not allowed", r, err)
		}
	}
}
