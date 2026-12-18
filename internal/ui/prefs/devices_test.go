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
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	b := bus.New(nil)
	t.Cleanup(b.Close)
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
	var usual string
	onMain(func() {
		usual = in.group.Description()
		if time.Since(start) < time.Second && (usual == "" || strings.Contains(usual, silentNote) || out.group.Description() != "") {
			t.Errorf("at first the groups say %q and %q", usual, out.group.Description())
		}
	})
	until(t, "the note", func() bool {
		return in.group.Description() == silentNote+"\n\n"+usual && out.group.Description() == silentNote
	})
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
	start := time.Now()
	_, out := deviceSides(t, openPreferences(t, settings.NewMemory(), refusing{works: &works, asked: &asked}))
	until(t, "the note", func() bool { return out.group.Description() == silentNote })
	if d := time.Since(start); d > 1900*time.Millisecond {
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
