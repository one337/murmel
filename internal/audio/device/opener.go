package device

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"time"
)

// ErrCaptureNotAllowed is the error of a request for the microphone that
// Murmel may not use; it wraps ErrCapture as well.
var ErrCaptureNotAllowed = errors.New("device: the microphone is not allowed")

// CaptureAllowed reports whether Murmel may use the microphone: outside a
// Snap always; in a Snap when its audio-record plug is connected, as
// snapctl tells. When snapctl gives no answer, the microphone is tried.
// It asks each time (the user may allow it meanwhile).
func CaptureAllowed() bool {
	if _, ok := os.LookupEnv("SNAP_NAME"); !ok {
		return true
	}
	err := exec.Command("snapctl", "is-connected", "audio-record").Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false
	default:
		slog.Info("snapctl gave no answer about the microphone", "err", err)
		return true
	}
}

// Stream is an open audio endpoint; *Device implements it.
type Stream interface {
	Read() ([]int16, error)
	Write(frame []int16) error
	Errors() <-chan error
	PlaybackQueued() int
	Close() error
}

// Request says what Opener.Open opens. Capture and Playback are device
// names as Devices lists them; "" or a name that is not present selects
// the system default.
type Request struct {
	Capture, Playback string
	CaptureOnly       bool
	PlaybackOnly      bool
	// PlaybackPeriod is the requested playback buffer granularity (see
	// Config.PlaybackPeriod).
	PlaybackPeriod time.Duration
}

// Opener lists and opens sound devices. The application passes System;
// tests pass a synthetic one.
type Opener interface {
	Devices() (*List, error)
	Open(Request) (Stream, error)
}

// System is the computer's sound system.
type System struct{}

// Devices lists the capture and playback devices (see GetDevices).
func (System) Devices() (*List, error) { return GetDevices() }

// Open opens the requested devices (see Open). A microphone Murmel may
// not use (see CaptureAllowed) is not even tried: the request fails with
// ErrCaptureNotAllowed.
func (System) Open(r Request) (Stream, error) {
	if !r.PlaybackOnly && !CaptureAllowed() {
		return nil, fmt.Errorf("%w (%w)", ErrCaptureNotAllowed, ErrCapture)
	}
	cfg := Resolve(r.Capture, r.Playback)
	cfg.CaptureOnly = r.CaptureOnly
	cfg.PlaybackOnly = r.PlaybackOnly
	cfg.PlaybackPeriod = r.PlaybackPeriod
	d, err := Open(cfg)
	if err != nil {
		return nil, err
	}
	return d, nil
}
