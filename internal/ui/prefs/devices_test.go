package prefs

import (
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/devicelist"
)

const silentNote = "The sound system is not responding. The list of devices appears once it is back."

// openPreferences shows the preferences on a sound system that may hang
// and fails if that holds up the main loop.
func openPreferences(t *testing.T, st settings.Settings, audio device.Opener) *Window {
	t.Helper()
	b := bus.New(nil)
	t.Cleanup(b.Close)
	return openPreferencesOn(t, st, audio, b)
}

// openPreferencesOn is openPreferences on the bus b.
func openPreferencesOn(t *testing.T, st settings.Settings, audio device.Opener, b *bus.Bus) *Window {
	t.Helper()
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	win := testWindow(t)
	opened := make(chan *Window, 1)
	go onMain(func() {
		pw := New(st, mgr, fixedPasswords{}, nil, audio, b, nil)
		pw.Present(win)
		opened <- pw
	})
	select {
	case pw := <-opened:
		t.Cleanup(func() { onMain(func() { pw.ForceClose() }) })
		return pw
	case <-time.After(5 * time.Second):
		t.Fatal("the preferences do not open while the sound system hangs")
		return nil
	}
}

// deviceSide is the device row of one page and its group.
type deviceSide struct {
	row   *adw.ComboRow
	group *adw.PreferencesGroup
}

// deviceSides finds the device rows of pw, the microphone's first.
func deviceSides(t *testing.T, pw *Window) (in, out deviceSide) {
	t.Helper()
	find := func(title string) (d deviceSide) {
		for _, g := range allOfType(pw, "AdwPreferencesGroup") {
			group := coreglib.BaseObject(g).Cast().(*adw.PreferencesGroup)
			if group.Title() != title {
				continue
			}
			d.group = group
			d.row = coreglib.BaseObject(allOfType(group, "AdwComboRow")[0]).Cast().(*adw.ComboRow)
		}
		return d
	}
	onMain(func() { in, out = find("Capture Device"), find("Playback Device") })
	if in.row == nil || out.row == nil {
		t.Fatal("no device rows")
	}
	return in, out
}

// offers returns the entries of the row (main loop only).
func (d deviceSide) offers() []string {
	model := d.row.Model()
	var names []string
	for i := range model.NItems() {
		names = append(names, model.Item(i).Cast().(*gtk.StringObject).String())
	}
	return names
}

// wantOffers waits until the row offers names and shows chosen.
func (d deviceSide) wantOffers(t *testing.T, chosen string, names ...string) {
	t.Helper()
	var got []string
	var shown string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		onMain(func() { got, shown = d.offers(), d.row.Subtitle() })
		if slices.Equal(got, names) && shown == chosen {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the row offers %q and shows %q, want %q and %q", got, shown, names, chosen)
		}
	}
}

// A sound system that does not answer holds up neither the preferences nor
// the main loop: the rows show the stored devices at once, after two
// seconds a note. Once it answers, the lists are filled; the choice stays
// and nothing is stored.
func TestGTKPreferencesWithASilentSoundSystem(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioInputDevice(audiotest.MicName)
	st.SetAudioOutputDevice("Unplugged")
	var stored atomic.Int32
	t.Cleanup(st.ConnectChanged(func(key string) {
		if strings.HasPrefix(key, "audio-") {
			stored.Add(1)
		}
	}))
	system := audiotest.NewStuck(audiotest.Opener{})
	t.Cleanup(system.Answer)
	start := time.Now()
	pw := openPreferences(t, st, device.NewShared(system))
	in, out := deviceSides(t, pw)
	in.wantOffers(t, audiotest.MicName, "System default", audiotest.MicName)
	out.wantOffers(t, "Unplugged", "System default", "Unplugged")
	var usual, first string
	onMain(func() {
		if time.Since(start) > time.Second {
			return // a busy computer: the note may be there already
		}
		first = in.group.Description()
		if first == "" || strings.Contains(first, silentNote) || out.group.Description() != "" {
			t.Errorf("at first the groups say %q and %q", first, out.group.Description())
		}
	})
	until(t, "the note", func() bool {
		var noted bool
		usual, noted = strings.CutPrefix(in.group.Description(), silentNote+"\n\n")
		return noted && usual != "" && out.group.Description() == silentNote
	})
	if first != "" && usual != first {
		t.Errorf("below the note the group says %q, want %q as before", usual, first)
	}
	if d := time.Since(start); d < 1900*time.Millisecond {
		t.Errorf("the note came after %v, want 2 s", d)
	}
	if n, _ := system.Asked(); n != 1 {
		t.Errorf("the sound system was asked %d times for both rows, want once", n)
	}

	system.Answer()
	in.wantOffers(t, audiotest.MicName, "System default", audiotest.MicName)
	// The chosen speaker is gone: the row shows what is used instead.
	const instead = "System default\nUnplugged is not available"
	out.wantOffers(t, instead, instead, audiotest.SpeakerName)
	until(t, "the note gone", func() bool { return in.group.Description() == usual && out.group.Description() == "" })
	if n := stored.Load(); n != 0 {
		t.Errorf("filling the rows stored %d settings", n)
	}
	onMain(func() { out.row.SetSelected(1) })
	if got := st.AudioOutputDevice(); got != audiotest.SpeakerName {
		t.Errorf("choosing the speaker stored %q", got)
	}
	onMain(func() { out.row.SetSelected(0) })
	if got := st.AudioOutputDevice(); got != "" {
		t.Errorf("choosing the system default stored %q", got)
	}
}

// What the user chooses before the devices are known stays chosen.
func TestGTKDeviceChosenBeforeTheListStays(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioInputDevice(audiotest.MicName)
	system := audiotest.NewStuck(audiotest.Opener{})
	t.Cleanup(system.Answer)
	in, _ := deviceSides(t, openPreferences(t, st, system))
	onMain(func() { in.row.SetSelected(0) })
	if got := st.AudioInputDevice(); got != "" {
		t.Fatalf("choosing the system default stored %q", got)
	}
	system.Answer()
	// The microphone chosen before is an entry of the list now.
	until(t, "the list", func() bool { return len(in.offers()) == 2 && in.row.Subtitle() == "System default" })
	time.Sleep(50 * time.Millisecond)
	onMain(func() {
		if in.row.Selected() != 0 {
			t.Errorf("entry %d is chosen, want the system default", in.row.Selected())
		}
	})
	if got := st.AudioInputDevice(); got != "" {
		t.Errorf("the answer stored %q", got)
	}
}

// refusing is a sound system that fails until it works.
type refusing struct {
	audiotest.Opener
	works *atomic.Bool
	asked *atomic.Int32
}

func (r refusing) Devices() (*device.List, error) {
	r.asked.Add(1)
	if !r.works.Load() {
		return nil, errors.New("no sound server")
	}
	return r.Opener.Devices()
}

// A sound system that fails at once gets the note at once; it is asked
// again, and the list comes when it works.
func TestGTKDeviceListComesWhenTheSoundSystemIsBack(t *testing.T) {
	needGTK(t)
	var works atomic.Bool
	var asked atomic.Int32
	_, out := deviceSides(t, openPreferences(t, settings.NewMemory(), refusing{works: &works, asked: &asked}))
	start := time.Now() // opening them takes its time on a busy computer
	until(t, "the note", func() bool { return out.group.Description() == silentNote })
	if d := time.Since(start); d > time.Second {
		t.Errorf("the note came after %v, want it at once", d)
	}
	works.Store(true)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var n int
		onMain(func() { n = len(out.offers()) })
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the list does not come once the sound system works")
		}
	}
	until(t, "the note gone", func() bool { return out.group.Description() == "" })
}

// Preferences closed before the sound system answers are freed while it
// still hangs; its late answer reaches nothing.
func TestGTKPreferencesClosedBeforeTheAnswer(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	var buf syncBuffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	b := bus.New(nil)
	t.Cleanup(b.Close)
	system := audiotest.NewStuck(audiotest.Opener{})
	t.Cleanup(system.Answer)
	win := testWindow(t)
	w := leakWatch{log: &buf}
	for range 3 {
		onMain(func() {
			pw := New(settings.NewMemory(), mgr, fixedPasswords{}, nil, system, b, nil)
			w.object(pw.PreferencesDialog)
			pw.SetVisiblePageName(ui.PrefsOutputPage)
			pw.Present(win)
			pw.ForceClose()
		})
	}
	w.check(t, "preferences closed while the sound system hangs")
	system.Answer()
	time.Sleep(100 * time.Millisecond)
	onMain(func() {})
	if late := w.lateSignals(); len(late) > 0 {
		t.Errorf("signals reached released Go handlers:\n%s", strings.Join(late, "\n"))
	}
	for _, bad := range []string{"CRITICAL", "still has children left"} {
		if strings.Contains(buf.String(), bad) {
			t.Errorf("GTK complains:\n%s", buf.String())
		}
	}
}

// A sound system that fails is asked again only while the preferences are
// open.
func TestGTKClosedPreferencesAskNoMore(t *testing.T) {
	needGTK(t)
	var works atomic.Bool
	var asked atomic.Int32
	pw := openPreferences(t, settings.NewMemory(), refusing{works: &works, asked: &asked})
	_, out := deviceSides(t, pw)
	until(t, "the note", func() bool { return out.group.Description() == silentNote })
	onMain(func() { pw.ForceClose() })
	before := asked.Load()
	time.Sleep(devicelist.Retry + 500*time.Millisecond)
	if n := asked.Load(); before != 1 || n != before {
		t.Errorf("asked %d times while open, %d times more after closing; want 1 and 0", before, n-before)
	}
}

// plugged is a sound system whose devices come and go.
type plugged struct {
	audiotest.Opener
	list  atomic.Pointer[device.List]
	asked atomic.Int32
}

func (p *plugged) Devices() (*device.List, error) {
	p.asked.Add(1)
	return p.list.Load(), nil
}

// devices is a list of microphones and speakers by name.
func devices(mics, speakers []string) *device.List {
	l := &device.List{}
	for _, n := range mics {
		l.Capture = append(l.Capture, device.Info{Name: n})
	}
	for _, n := range speakers {
		l.Playback = append(l.Playback, device.Info{Name: n})
	}
	return l
}

// Devices that go or come while the preferences are open show at once:
// the chosen one that is gone gives way to the system default and is the
// choice again when it is back. Nothing is stored; a side on which nothing
// changed keeps its list; closed, the preferences ask no more.
func TestGTKPreferencesFollowTheDevices(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioInputDevice("Headset")
	st.SetAudioOutputDevice("Headphones")
	var stored atomic.Int32
	t.Cleanup(st.ConnectChanged(func(string) { stored.Add(1) }))
	with, without := devices([]string{"Webcam", "Headset"}, []string{"Speaker", "Headphones"}), devices([]string{"Webcam"}, []string{"Speaker"})
	sound := &plugged{}
	sound.list.Store(with)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	pw := openPreferencesOn(t, st, sound, b)
	in, out := deviceSides(t, pw)
	in.wantOffers(t, "Headset", "System default", "Webcam", "Headset")
	out.wantOffers(t, "Headphones", "System default", "Speaker", "Headphones")
	for range 2 {
		sound.list.Store(without)
		b.Emit(bus.SoundDevicesChanged{})
		const noMic, noOut = "System default\nHeadset is not available", "System default\nHeadphones is not available"
		in.wantOffers(t, noMic, noMic, "Webcam")
		out.wantOffers(t, noOut, noOut, "Speaker")
		sound.list.Store(with)
		b.Emit(bus.SoundDevicesChanged{})
		in.wantOffers(t, "Headset", "System default", "Webcam", "Headset")
		out.wantOffers(t, "Headphones", "System default", "Speaker", "Headphones")
	}
	if n := stored.Load(); n != 0 || st.AudioInputDevice() != "Headset" || st.AudioOutputDevice() != "Headphones" {
		t.Errorf("following the devices stored %d settings, now %q and %q", n, st.AudioInputDevice(), st.AudioOutputDevice())
	}

	// Only a microphone comes: the outputs keep their list.
	var before *coreglib.Object
	onMain(func() { before = coreglib.BaseObject(out.row.Model()) })
	sound.list.Store(devices([]string{"Webcam", "Headset", "Line in"}, []string{"Speaker", "Headphones"}))
	b.Emit(bus.SoundDevicesChanged{})
	in.wantOffers(t, "Headset", "System default", "Webcam", "Headset", "Line in")
	onMain(func() {
		if coreglib.BaseObject(out.row.Model()).Native() != before.Native() {
			t.Error("the outputs got a new list though none changed")
		}
		pw.ForceClose()
	})
	until(t, "the preferences to stop listening", func() bool { return bus.SubscribeCount[bus.SoundDevicesChanged](b) == 0 })
	asked := sound.asked.Load()
	b.Emit(bus.SoundDevicesChanged{})
	time.Sleep(100 * time.Millisecond)
	if n := sound.asked.Load(); n != asked {
		t.Errorf("closed, the preferences asked %d times more", n-asked)
	}
}
