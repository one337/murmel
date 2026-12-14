package ui

import (
	"errors"
	"log/slog"
	"math"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/audio/apm"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/levelmon"
	"github.com/one337/murmel/internal/audio/pipeline"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/devicelist"
)

// idleHoldWindows keeps "voice detected" up for 300 ms (10 × 30 ms) after
// the level drops below the threshold, like the voice engine's hangover,
// so the meter does not flicker between syllables.
const idleHoldWindows = 10

// idleMic listens to the microphone while no server is connected, so the
// status bar meter shows the voice from the start (detected, not sent).
// It reports bus.InputLevel like the voice engine, which also feeds the
// threshold popover's level meter. The engine takes over while connected.
//
// It also finds out whether the sound system works at all: a microphone
// that cannot be opened is tried again until it can, and report tells what
// is missing meanwhile. Main loop only, except for threshold and heard.
type idleMic struct {
	st     settings.Settings
	bus    *bus.Bus
	audio  device.Opener
	report func(in, out bus.AudioDeviceState)
	// How long an answer may take, and the pause between two tries.
	patience, retry time.Duration

	mon     *levelmon.Monitor
	gen     int  // invalidates starts that finish too late
	running bool // wanted: started and not stopped since
	// busy: a question to the sound system is under way, perhaps from
	// before a stop. It may take half a minute; there is never a second.
	busy bool
	// late runs out while a question is unanswered, tick repeats the check.
	late, tick glib.SourceHandle
	threshold  atomic.Uint64
	heard      atomic.Bool          // a level came since the last check
	in, out    bus.AudioDeviceState // told last
}

func newIdleMic(st settings.Settings, b *bus.Bus, audio device.Opener, report func(in, out bus.AudioDeviceState)) *idleMic {
	m := &idleMic{
		st: st, bus: b, audio: audio, report: report,
		patience: devicelist.Patience, retry: devicelist.Retry,
	}
	m.updateThreshold()
	st.ConnectChanged(func(key string) {
		switch key {
		case "vad-threshold":
			m.updateThreshold()
		case "audio-input-device", "noise-suppression":
			if m.running {
				m.close()
				m.open()
			}
		}
	})
	return m
}

func (m *idleMic) updateThreshold() {
	m.threshold.Store(math.Float64bits(pipeline.ThresholdDB(m.st.VADThreshold())))
}

// start listens until stop; already started, it only tells once more what
// is missing.
func (m *idleMic) start() {
	if m.running {
		m.report(m.in, m.out)
		return
	}
	m.running = true
	m.in, m.out = bus.AudioDeviceOK, bus.AudioDeviceOK
	m.tick = glib.TimeoutAdd(uint(m.retry/time.Millisecond), func() bool { //nolint:gosec // a few seconds at most
		m.check()
		return true
	})
	m.open()
}

// stop closes the microphone (a connection's voice engine takes over).
func (m *idleMic) stop() {
	if !m.running {
		return
	}
	m.running = false
	glib.SourceRemove(m.tick)
	m.close()
}

// close closes the microphone, also one that is still being opened.
func (m *idleMic) close() {
	m.gen++
	m.answered()
	if m.mon != nil {
		mon := m.mon
		m.mon = nil
		go mon.Stop()
	}
}

// open opens the microphone.
func (m *idleMic) open() {
	dev := m.st.AudioInputDevice()
	// The same noise suppression as the voice engine, so detection here
	// matches what a connection would transmit.
	level := m.st.NoiseSuppression()
	m.ask(func() func(current bool) {
		var process func([]int16)
		if level > 0 {
			if proc, err := apm.New(apm.ForLevel(level)); err == nil {
				process = func(f []int16) { _ = proc.Process(f) }
			}
		}
		mon, err := levelmon.Start(m.audio, dev, process, m.level())
		return func(current bool) {
			switch {
			case !current && err == nil:
				go mon.Stop()
			case current:
				m.mon = mon
				m.tell(stateOf(err))
			}
		}
	})
}

// level returns what reports the microphone's level, for one opening.
func (m *idleMic) level() func(levelmon.Level) {
	hold := 0
	return func(l levelmon.Level) {
		m.heard.Store(true)
		thr := math.Float64frombits(m.threshold.Load())
		if l.DB >= thr {
			hold = idleHoldWindows
		} else if hold > 0 {
			hold--
		}
		m.bus.Emit(bus.InputLevel{
			LevelDB:     l.DB,
			ThresholdDB: thr,
			Detected:    hold > 0, // nothing is sent without a connection
			Clipping:    l.Clipping,
		})
	}
}

// check tries a microphone that did not open or that ended again. One that
// is open but says nothing may belong to a sound system that stopped
// answering: it is asked for its devices.
func (m *idleMic) check() {
	switch {
	case m.mon == nil:
		m.open()
	case m.mon.Ended():
		m.close()
		m.open()
	case !m.heard.Swap(false):
		m.ask(func() func(bool) {
			_, err := m.audio.Devices()
			return func(current bool) {
				if current {
					m.tell(stateOf(err))
				}
			}
		})
	}
}

// ask puts question to the sound system off the main loop and calls what
// it returns back on the main loop, with whether the microphone is still
// the one it was asked for. An answer that takes longer than patience is
// told as missing until it comes.
func (m *idleMic) ask(question func() func(current bool)) {
	m.answered()
	m.late = glib.TimeoutAdd(uint(m.patience/time.Millisecond), func() bool { //nolint:gosec // a few seconds at most
		m.late = 0
		m.tell(bus.AudioSystemSilent, bus.AudioSystemSilent)
		return false
	})
	if m.busy {
		return // the end of the question under way opens the microphone
	}
	m.busy = true
	gen := m.gen
	go func() {
		then := question()
		glib.IdleAdd(func() {
			m.busy = false
			then(gen == m.gen)
			if gen == m.gen {
				m.answered()
			} else if m.running {
				m.open()
			}
		})
	}()
}

// answered ends the wait for an answer.
func (m *idleMic) answered() {
	if m.late != 0 {
		glib.SourceRemove(m.late)
		m.late = 0
	}
}

// tell reports what is missing when that changed.
func (m *idleMic) tell(in, out bus.AudioDeviceState) {
	if in == m.in && out == m.out {
		return
	}
	m.in, m.out = in, out
	slog.Info("idle microphone: devices", "input", in, "output", out)
	m.report(in, out)
}

// stateOf is what is missing after err.
func stateOf(err error) (in, out bus.AudioDeviceState) {
	switch {
	case err == nil:
		return bus.AudioDeviceOK, bus.AudioDeviceOK
	case errors.Is(err, device.ErrCaptureNotAllowed):
		return bus.AudioDeviceNotAllowed, bus.AudioDeviceOK
	case errors.Is(err, device.ErrCapture):
		return bus.AudioDeviceMissing, bus.AudioDeviceOK
	default:
		return bus.AudioSystemSilent, bus.AudioSystemSilent
	}
}
