package device

import (
	"context"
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

// snapctlTimeout bounds the question to snapctl.
const snapctlTimeout = 2 * time.Second

// CaptureAllowed reports whether Murmel may use the microphone: outside a
// Snap always; in a Snap when its audio-record plug is connected, as
// snapctl tells. It asks each time (the user may allow it meanwhile).
//
// Only snapctl's clear "not connected" (exit code 1) keeps the microphone
// closed. When snapctl gives no answer - it is missing, fails otherwise or
// takes longer than snapctlTimeout - the microphone is tried: opening is
// how a real lack of access shows, and a broken snapctl must not silence
// a microphone that works.
func CaptureAllowed() bool {
	if _, ok := os.LookupEnv("SNAP_NAME"); !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), snapctlTimeout)
	defer cancel()
	err := exec.CommandContext(ctx, "snapctl", "is-connected", "audio-record").Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true
	case errors.As(err, &exit) && exit.ExitCode() == 1: // killed after the timeout: no code 1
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
	// CaptureStream and PlaybackStream name the streams in the system's
	// volume controls (see Config).
	CaptureStream, PlaybackStream string
}

// WithStreamNames returns audio with the streams it opens named capture
// and playback, unless the request names them already.
func WithStreamNames(audio Opener, capture, playback string) Opener {
	return streamNames{Opener: audio, capture: capture, playback: playback}
}

type streamNames struct {
	Opener
	capture, playback string
}

func (n streamNames) Open(r Request) (Stream, error) {
	if r.CaptureStream == "" {
		r.CaptureStream = n.capture
	}
	if r.PlaybackStream == "" {
		r.PlaybackStream = n.playback
	}
	return n.Opener.Open(r)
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
	d, err := Open(configFor(r, Resolve(r.Capture, r.Playback)))
	if err != nil {
		return nil, err
	}
	return d, nil
}

// configFor completes cfg, the devices r resolved to, with the rest of r.
func configFor(r Request, cfg Config) Config {
	cfg.CaptureOnly = r.CaptureOnly
	cfg.PlaybackOnly = r.PlaybackOnly
	cfg.PlaybackPeriod = r.PlaybackPeriod
	cfg.CaptureStream = r.CaptureStream
	cfg.PlaybackStream = r.PlaybackStream
	return cfg
}
