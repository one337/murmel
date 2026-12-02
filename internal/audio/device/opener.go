package device

import "time"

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

// Open opens the requested devices (see Open).
func (System) Open(r Request) (Stream, error) {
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
