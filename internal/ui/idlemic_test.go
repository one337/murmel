package ui

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/atspitest"
)

// fickle is a sound system that can fail, hang and come back.
type fickle struct {
	mu      sync.Mutex
	err     error         // what opening and listing fail with
	mics    []string      // the microphones there are besides the test microphone
	outs    []string      // the same for outputs
	hang    chan struct{} // closed once it answers; nil: it answers at once
	opens   int           // how often the microphone was asked for
	devices []string      // the devices asked for
	asked   int           // questions, for the devices or a microphone
	now     int           // questions under way
	atOnce  int           // the most questions under way at the same time
	streams []*fickleMic
}

func (f *fickle) set(err error) { f.mu.Lock(); f.err = err; f.mu.Unlock() }

// stall makes everything asked from now on wait for the returned function.
func (f *fickle) stall() (answer func()) {
	c := make(chan struct{})
	f.mu.Lock()
	f.hang = c
	f.mu.Unlock()
	return sync.OnceFunc(func() {
		f.mu.Lock()
		f.hang = nil
		f.mu.Unlock()
		close(c)
	})
}

// answer waits while the sound system hangs and returns its error.
func (f *fickle) answer() error {
	f.mu.Lock()
	hang := f.hang
	f.asked++
	f.now++
	f.atOnce = max(f.atOnce, f.now)
	f.mu.Unlock()
	if hang != nil {
		<-hang
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now--
	return f.err
}

func (f *fickle) Devices() (*device.List, error) {
	if err := f.answer(); err != nil {
		return nil, err
	}
	list, err := audiotest.Opener{}.Devices()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, name := range f.mics {
		list.Capture = append(list.Capture, device.Info{Name: name})
	}
	for _, name := range f.outs {
		list.Playback = append(list.Playback, device.Info{Name: name})
	}
	return list, err
}

// plug makes names the microphones there are besides the test microphone.
func (f *fickle) plug(names ...string) { f.mu.Lock(); f.mics = names; f.mu.Unlock() }

func (f *fickle) Open(r device.Request) (device.Stream, error) {
	f.mu.Lock()
	f.opens++
	f.devices = append(f.devices, r.Capture)
	f.mu.Unlock()
	if err := f.answer(); err != nil {
		return nil, err
	}
	s, err := audiotest.Opener{}.Open(r)
	if err != nil {
		return nil, err
	}
	m := &fickleMic{Stream: s}
	f.mu.Lock()
	f.streams = append(f.streams, m)
	f.mu.Unlock()
	return m, nil
}

func (f *fickle) counts() (opens, atOnce, open int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.streams {
		if !s.closed.Load() {
			open++
		}
	}
	return f.opens, f.atOnce, open
}

// questions is how often anything was asked.
func (f *fickle) questions() int { f.mu.Lock(); defer f.mu.Unlock(); return f.asked }

// last is the microphone opened last.
func (f *fickle) last() *fickleMic {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streams[len(f.streams)-1]
}

// fickleMic can fall silent or end, as when the sound server hangs or
// quits.
type fickleMic struct {
	device.Stream
	silent, ended, closed atomic.Bool
}

func (m *fickleMic) Read() ([]int16, error) {
	for m.silent.Load() && !m.closed.Load() {
		time.Sleep(time.Millisecond)
	}
	if m.ended.Load() {
		return nil, io.EOF
	}
	return m.Stream.Read()
}

func (m *fickleMic) Close() error { m.closed.Store(true); return m.Stream.Close() }

var (
	errNoServer   = errors.New("no sound server")
	errNoMic      = fmt.Errorf("%w: no such source", device.ErrCapture)
	errNotAllowed = fmt.Errorf("%w (%w)", device.ErrCaptureNotAllowed, device.ErrCapture)
)

const (
	testPatience = 100 * time.Millisecond
	testRetry    = 150 * time.Millisecond
)

// idleTest is an idle microphone with short waits and what it told last.
type idleTest struct {
	*idleMic
	in, out bus.AudioDeviceState // main loop only
	told    int
}

func startIdleMic(t *testing.T, st settings.Settings, audio device.Opener) *idleTest {
	t.Helper()
	return startIdleMicWith(t, st, audio, testRetry)
}

func startIdleMicWith(t *testing.T, st settings.Settings, audio device.Opener, retry time.Duration) *idleTest {
	t.Helper()
	b := bus.New(nil)
	t.Cleanup(b.Close)
	i := &idleTest{}
	onMain(func() {
		i.idleMic = newIdleMic(st, b, audio, func(in, out bus.AudioDeviceState) {
			i.in, i.out = in, out
			i.told++
		})
		i.patience, i.retry = testPatience, retry
		i.start()
	})
	t.Cleanup(func() { onMain(i.stop) })
	return i
}

func (i *idleTest) waitTold(t *testing.T, what string, in, out bus.AudioDeviceState) {
	t.Helper()
	waitMain(t, what, func() bool { return i.in == in && i.out == out })
}

// A microphone that does not open is tried again until it does; meanwhile
// the idle microphone tells what is missing: only the microphone, or the
// whole sound system.
func TestGTKIdleMicTellsWhatIsMissing(t *testing.T) {
	needGTK(t)
	const ok = bus.AudioDeviceOK
	for _, tt := range []struct {
		name    string
		err     error
		in, out bus.AudioDeviceState
	}{
		{"no microphone", errNoMic, bus.AudioDeviceMissing, ok},
		{"not allowed", errNotAllowed, bus.AudioDeviceNotAllowed, ok},
		{"no sound server", errNoServer, bus.AudioSystemSilent, bus.AudioSystemSilent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sound := &fickle{}
			sound.set(tt.err)
			i := startIdleMic(t, settings.NewMemory(), sound)
			i.waitTold(t, "what is missing", tt.in, tt.out)
			time.Sleep(3 * testRetry)
			onMain(func() {
				if i.told != 1 {
					t.Errorf("told %d times, want once", i.told)
				}
			})
			if opens, _, _ := sound.counts(); opens < 3 {
				t.Errorf("tried %d times, want again and again", opens)
			}
			sound.set(nil)
			i.waitTold(t, "everything there", ok, ok)
			// If the microphone came between asking for the devices and
			// opening one, it opens once more for the list it now has.
			waitMain(t, "the microphones to be known", func() bool { return i.seen != "" && !i.busy })
			opens, atOnce, _ := sound.counts()
			time.Sleep(3 * testRetry)
			if n, _, open := sound.counts(); n != opens || open != 1 || atOnce != 1 {
				t.Errorf("an open microphone: opened %d times more, %d open, %d questions at once; want 0, 1 and 1", n-opens, open, atOnce)
			}
		})
	}
}

// While the sound system hangs, the idle microphone tells so after its
// patience and never asks twice at once, not even when it starts anew or
// another device is chosen; when the answer comes, one microphone is open.
func TestGTKIdleMicWithAHangingSoundSystem(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	sound := &fickle{}
	answer := sound.stall()
	t.Cleanup(answer)
	start := time.Now()
	i := startIdleMic(t, st, sound)
	i.waitTold(t, "the sound system silent", bus.AudioSystemSilent, bus.AudioSystemSilent)
	if d := time.Since(start); d < testPatience {
		t.Errorf("told after %v, want %v", d, testPatience)
	}
	onMain(func() {
		st.SetAudioInputDevice(audiotest.MicName)
		i.stop()
		i.start()
		st.SetAudioInputDevice("")
	})
	time.Sleep(3 * testRetry)
	if n := sound.questions(); n != 1 {
		t.Errorf("asked %d times while the first question is unanswered, want once", n)
	}
	i.waitTold(t, "still silent after the new start", bus.AudioSystemSilent, bus.AudioSystemSilent)
	answer()
	i.waitTold(t, "everything there", bus.AudioDeviceOK, bus.AudioDeviceOK)
	waitMain(t, "one microphone open", func() bool { _, _, open := sound.counts(); return open == 1 && i.mon != nil })
	if _, atOnce, _ := sound.counts(); atOnce != 1 {
		t.Errorf("%d questions at once, want 1", atOnce)
	}
}

// A microphone that ends (the sound server quits) is opened again, and
// what is missing is told until that works.
func TestGTKIdleMicComesBackWithTheSoundServer(t *testing.T) {
	needGTK(t)
	sound := &fickle{}
	i := startIdleMic(t, settings.NewMemory(), sound)
	waitMain(t, "the microphone", func() bool { return i.mon != nil })
	sound.set(errNoServer)
	sound.last().ended.Store(true)
	i.waitTold(t, "the sound system gone", bus.AudioSystemSilent, bus.AudioSystemSilent)
	sound.set(nil)
	i.waitTold(t, "everything there", bus.AudioDeviceOK, bus.AudioDeviceOK)
	waitMain(t, "a microphone that works", func() bool { return i.mon != nil && !i.mon.Ended() })
	if _, _, open := sound.counts(); open != 1 {
		t.Errorf("%d microphones open, want 1", open)
	}
}

// Another device chosen while the first one is still being opened is
// opened right after that, not at the next check.
func TestGTKIdleMicOpensTheDeviceChosenMeanwhile(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	sound := &fickle{}
	answer := sound.stall()
	t.Cleanup(answer)
	i := startIdleMicWith(t, st, sound, time.Hour)
	waitMain(t, "the question", func() bool { return sound.questions() == 1 })
	onMain(func() { st.SetAudioInputDevice(audiotest.MicName) })
	answer()
	waitMain(t, "the chosen microphone", func() bool { return i.mon != nil })
	waitMain(t, "only that one open", func() bool { _, _, open := sound.counts(); return open == 1 })
	sound.mu.Lock()
	defer sound.mu.Unlock()
	if want := []string{"", audiotest.MicName}; !slices.Equal(sound.devices, want) {
		t.Errorf("opened %q, want %q", sound.devices, want)
	}
}

// An open microphone that says nothing: the sound system is asked whether
// it still answers. When it does not, that is told until it does; a
// microphone that is only silent changes nothing.
func TestGTKIdleMicWithASilentMicrophone(t *testing.T) {
	needGTK(t)
	sound := &fickle{}
	i := startIdleMic(t, settings.NewMemory(), sound)
	waitMain(t, "the microphone", func() bool { return i.mon != nil })
	mic := sound.last()
	mic.silent.Store(true)
	time.Sleep(4 * testRetry)
	onMain(func() {
		if i.told != 0 || i.mon == nil {
			t.Errorf("a silent microphone: told %d times, still open %v; want 0 and true", i.told, i.mon != nil)
		}
	})
	answer := sound.stall()
	t.Cleanup(answer)
	i.waitTold(t, "the sound system silent", bus.AudioSystemSilent, bus.AudioSystemSilent)
	answer()
	mic.silent.Store(false)
	i.waitTold(t, "everything there", bus.AudioDeviceOK, bus.AudioDeviceOK)
	if opens, atOnce, _ := sound.counts(); opens != 1 || atOnce != 1 {
		t.Errorf("opened %d times, %d questions at once; want 1 and 1", opens, atOnce)
	}
}

// A microphone that is unplugged falls silent without ending: the idle
// microphone opens anew, then the sound system gives the default, and once
// more when the chosen one is back. Nothing counts as missing, and as long
// as no microphone comes or goes, it stays open.
func TestGTKIdleMicFollowsThePlug(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioInputDevice("Headset")
	sound := &fickle{}
	sound.plug("Headset")
	i := startIdleMic(t, st, sound)
	waitMain(t, "the microphone", func() bool { return i.mon != nil })
	time.Sleep(4 * testRetry)
	if opens, _, _ := sound.counts(); opens != 1 {
		t.Fatalf("opened %d times with nothing plugged or unplugged, want once", opens)
	}
	for n, step := range []struct {
		what string
		plug []string
	}{{"unplugged", nil}, {"plugged in again", []string{"Headset"}}} {
		old := sound.last()
		old.silent.Store(true)
		sound.plug(step.plug...)
		waitMain(t, "the microphone anew after it was "+step.what, func() bool {
			opens, _, open := sound.counts()
			return opens == n+2 && open == 1 && old.closed.Load() && i.mon != nil
		})
	}
	time.Sleep(4 * testRetry)
	if opens, atOnce, _ := sound.counts(); opens != 3 || atOnce != 1 {
		t.Errorf("opened %d times, %d questions at once; want 3 and 1", opens, atOnce)
	}
	onMain(func() {
		if i.told != 0 {
			t.Errorf("told %d times that something is missing", i.told)
		}
	})
	if got := st.AudioInputDevice(); got != "Headset" {
		t.Errorf("the chosen microphone became %q", got)
	}
}

// Stopped, the idle microphone neither tries nor tells anything more, and
// a microphone that opens only then is closed.
func TestGTKStoppedIdleMicKeepsQuiet(t *testing.T) {
	needGTK(t)
	sound := &fickle{}
	answer := sound.stall()
	t.Cleanup(answer)
	i := startIdleMic(t, settings.NewMemory(), sound)
	waitMain(t, "the question", func() bool { return sound.questions() == 1 })
	onMain(i.stop)
	time.Sleep(testPatience + 2*testRetry)
	answer()
	waitMain(t, "the late microphone closed", func() bool {
		sound.mu.Lock()
		defer sound.mu.Unlock()
		return len(sound.streams) == 1 && sound.streams[0].closed.Load()
	})
	time.Sleep(2 * testRetry)
	onMain(func() {
		if i.told != 0 {
			t.Errorf("told %d times after it was stopped", i.told)
		}
	})
	if opens, _, _ := sound.counts(); opens != 1 {
		t.Errorf("opened %d times, want once", opens)
	}
}

// shownHint waits until the hint of the status bar shows title, or with
// "" until the toggles show.
func (s *statusBar) shownHint(t *testing.T, title string) {
	t.Helper()
	var got string
	for deadline := time.Now().Add(8 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		onMain(func() {
			got = ""
			if mute, deafen, mic, out := s.shows(); mic && out && !mute && !deafen {
				got = s.micHint.button.TooltipText() + "|" + s.outHint.button.TooltipText()
			} else if mic || out || !mute || !deafen {
				got = "mixed"
			}
		})
		if title == "" && got == "" || got == title+"|"+title {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the hints show %q, want %q", got, title)
		}
	}
}

// Without a connection, a sound system that does not answer gets the
// hints after two seconds, without a button as there is nothing to
// choose; a failed connection leaves them, and so does a new one until it
// knows better. They go by themselves when the sound system answers.
func TestGTKSilentSoundSystemHintsWithoutAConnection(t *testing.T) {
	needGTK(t)
	const title = "No sound possible"
	sound := audiotest.NewStuck(audiotest.Opener{})
	t.Cleanup(sound.Answer)
	start := time.Now()
	app, b := appWithSound(t, settings.NewMemory(), sound)
	s := app.window.status
	s.shownHint(t, title)
	if d := time.Since(start); d < 1900*time.Millisecond {
		t.Errorf("the hints came after %v, want 2 s", d)
	}
	onMain(func() { s.outHint.button.Activate() })
	waitMain(t, "the note", func() bool { return s.outHint.button.Popover().Mapped() })
	onMain(func() {
		if got := s.outHint.body.Text(); got != "This computer’s sound system is not responding. Murmel keeps trying." {
			t.Errorf("the note says %q", got)
		}
		if s.outHint.action.Mapped() {
			t.Error("the note has a button")
		}
		s.outHint.button.Popdown()
	})

	b.Emit(bus.ConnectError{Text: "refused"})
	waitMain(t, "the failed connection", func() bool { return s.dotHolder.TooltipText() == "Connection failed: refused" })
	s.shownHint(t, title)
	b.Emit(bus.Connected{})
	waitMain(t, "the connection", func() bool { return app.window.connected })
	onMain(func() {
		if _, _, mic, out := s.shows(); !mic || !out {
			t.Error("the hints went before the connection's sound devices are known")
		}
	})
	b.Emit(bus.AudioDevices{Input: bus.AudioDeviceMissing, Output: bus.AudioDeviceMissing})
	waitMain(t, "the connection's hint with its button", func() bool {
		return s.micHint.button.TooltipText() == "No microphone found" && s.micHint.action.Visible()
	})
	b.Emit(bus.Disconnected{})
	s.shownHint(t, title)
	sound.Answer()
	s.shownHint(t, "")
}

// Without a connection, a microphone that is not allowed (a Snap) gets its
// hint as in a connection; its button asks for the instructions.
func TestGTKMicrophoneNotAllowedHintWithoutAConnection(t *testing.T) {
	needGTK(t)
	sound := &fickle{}
	sound.set(errNotAllowed)
	app, b := appWithSound(t, settings.NewMemory(), sound)
	var help atomic.Int32
	t.Cleanup(bus.Subscribe(b, func(bus.AudioPermissionHelpRequested) { help.Add(1) }))
	s := app.window.status
	waitMain(t, "the hint at the microphone only", func() bool {
		_, deafen, mic, out := s.shows()
		return mic && !out && deafen && s.micHint.button.TooltipText() == "Microphone Not Allowed"
	})
	onMain(func() { s.micHint.button.Activate() })
	waitMain(t, "the note", func() bool { return s.micHint.button.Popover().Mapped() })
	onMain(func() { s.micHint.action.Activate() })
	waitMain(t, "the instructions asked for", func() bool { return help.Load() == 1 })
}

// Screen readers get the name and the note of the hints; asked over
// AT-SPI.
func TestGTKSilentSoundSystemHintOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKSilentSoundSystemHintOverATSPI") {
		return
	}
	sound := &fickle{}
	sound.set(errNoServer)
	app, _ := appWithSound(t, settings.NewMemory(), sound)
	app.window.status.shownHint(t, "No sound possible")
	root := atspitest.Root(t)
	found := map[string]bool{}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(found) == 0; time.Sleep(50 * time.Millisecond) {
		for _, n := range root.Find("", "No sound possible") {
			if n.Showing() && n.Role() != "label" && n.Role() != "tool tip" {
				found[n.Description()] = true
			}
		}
	}
	if len(found) != 1 || !found["This computer’s sound system is not responding. Murmel keeps trying."] {
		t.Errorf("the hints are described as %v", found)
	}
}

// Without a connection the idle microphone announces each device that
// comes or goes once, an output too, for which the microphone stays open.
func TestGTKIdleMicAnnouncesDeviceChanges(t *testing.T) {
	needGTK(t)
	sound := &fickle{}
	i := startIdleMic(t, settings.NewMemory(), sound)
	waitMain(t, "the microphone", func() bool { return i.mon != nil })
	changes := 0 // main loop only
	onMain(func() {
		t.Cleanup(bus.Subscribe(i.bus, func(bus.SoundDevicesChanged) { onMainLater(func() { changes++ }) }))
	})
	want := func(what string, n int) {
		t.Helper()
		waitMain(t, what, func() bool { return changes >= n })
		time.Sleep(3 * testRetry)
		onMain(func() {
			if changes != n {
				t.Errorf("%s: announced %d times, want %d", what, changes, n)
			}
		})
	}
	want("nothing yet", 0)
	opens, _, _ := sound.counts()
	sound.plugOut("Headphones")
	want("an output came", 1)
	if n, _, _ := sound.counts(); n != opens {
		t.Errorf("an output opened the microphone %d times more", n-opens)
	}
	sound.plug("Headset")
	want("a microphone came", 2)
	sound.plug()
	want("a microphone went", 3)
	// What changes while a connection has the devices is not news later.
	onMain(i.stop)
	sound.plug("Webcam")
	onMain(i.start)
	want("a new start", 3)
}

// onMainLater runs f on the main loop without waiting for it.
func onMainLater(f func()) { glib.IdleAdd(f) }

// plugOut is plug for outputs.
func (f *fickle) plugOut(names ...string) { f.mu.Lock(); f.outs = names; f.mu.Unlock() }
