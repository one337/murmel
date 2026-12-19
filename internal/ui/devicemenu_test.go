package ui

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/devicelist"
)

// appWithSound is testAppWith on the given sound system.
func appWithSound(t *testing.T, st settings.Settings, audio device.Opener) (*App, *bus.Bus) {
	t.Helper()
	b := bus.New(nil)
	var app *App
	onMain(func() {
		app = NewApp(st, b, audio)
		app.SetFlags(app.Flags() | gio.ApplicationNonUnique)
		if err := app.Register(context.Background()); err != nil {
			t.Errorf("register: %v", err)
			return
		}
		app.ensureWindow()
		app.window.Present()
	})
	t.Cleanup(func() {
		onMain(func() {
			app.window.Destroy()
			app.cancel()
		})
		b.Close()
	})
	return app, b
}

// menuState is what a device menu shows.
type menuState struct {
	choices []string // the entries, top to bottom
	chosen  string   // the marked one
	note    string   // below the system default
	silent  bool     // the note that the sound system does not answer
}

// readMenu reads the open menu of btn (main loop only).
func readMenu(btn *gtk.MenuButton) (m menuState) {
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		switch w := coreglib.BaseObject(w).Cast().(type) {
		case *gtk.CheckButton:
			name, note := choiceText(w)
			m.choices = append(m.choices, name)
			m.note += note
			if w.Active() {
				m.chosen += name
			}
			return
		case *gtk.Label:
			if w.Text() == "The sound system is not responding." && w.Mapped() {
				m.silent = true
			}
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(btn.Popover())
	return m
}

// choiceText is the name of an entry and the note below it, if any.
func choiceText(cb *gtk.CheckButton) (name, note string) {
	if l, ok := cb.Child().(*gtk.Label); ok {
		return l.Text(), ""
	}
	first := gtk.BaseWidget(cb.Child()).FirstChild()
	return first.(*gtk.Label).Text(), gtk.BaseWidget(first).NextSibling().(*gtk.Label).Text()
}

// wantMenu waits until btn's menu shows want.
func wantMenu(t *testing.T, btn *gtk.MenuButton, want menuState) {
	t.Helper()
	var got menuState
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		onMain(func() { got = readMenu(btn) })
		if slices.Equal(got.choices, want.choices) && got.chosen == want.chosen && got.note == want.note && got.silent == want.silent {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the menu shows %+v, want %+v", got, want)
		}
	}
}

// threeMics is a sound system with three microphones and the recording
// side of a speaker.
type threeMics struct{ audiotest.Opener }

func (threeMics) Devices() (*device.List, error) {
	return &device.List{
		Capture:  []device.Info{{Name: "Webcam"}, {Name: "Headset"}, {Name: "Monitor of Speaker"}, {Name: "Line in"}},
		Playback: []device.Info{{Name: audiotest.SpeakerName}},
	}, nil
}

// A device menu opens at once while the sound system hangs, with the
// stored device marked; after two seconds it says so. The other devices
// join once it answers, around the marked one, which keeps the focus;
// nothing is stored by that.
func TestGTKDeviceMenuWithASilentSoundSystem(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioInputDevice("Headset")
	system := audiotest.NewStuck(threeMics{})
	t.Cleanup(system.Answer)
	app, _ := appWithSound(t, st, system)
	var stored atomic.Int32
	t.Cleanup(st.ConnectChanged(func(string) { stored.Add(1) }))
	menu := app.window.status.micMenu
	waitMain(t, "the window", func() bool { return menu.Mapped() })

	start := time.Now()
	onMain(func() { menu.Activate() })
	waitMain(t, "the menu", func() bool { return menu.Popover().Mapped() })
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("the menu opened after %v", d)
	}
	wantMenu(t, menu, menuState{choices: []string{"System default", "Headset"}, chosen: "Headset"})
	wantMenu(t, menu, menuState{choices: []string{"System default", "Headset"}, chosen: "Headset", silent: true})
	if d := time.Since(start); d < 1900*time.Millisecond {
		t.Errorf("the note came after %v, want 2 s", d)
	}

	// The marked device has the focus, reached as with the arrow keys.
	focused := func() string {
		f := app.window.Focus()
		if f == nil {
			return ""
		}
		if cb, ok := coreglib.BaseObject(f).Cast().(*gtk.CheckButton); ok {
			name, _ := choiceText(cb)
			return name
		}
		return ""
	}
	waitMain(t, "the focus on the marked device", func() bool {
		if focused() != "Headset" {
			menu.Popover().ChildFocus(gtk.DirDown)
		}
		return focused() == "Headset"
	})

	system.Answer()
	wantMenu(t, menu, menuState{choices: []string{"System default", "Webcam", "Headset", "Line in"}, chosen: "Headset"})
	onMain(func() {
		if f := focused(); f != "Headset" {
			t.Errorf("the focus went to %q", f)
		}
	})
	if n := stored.Load(); n != 0 {
		t.Errorf("filling the menu stored %d settings", n)
	}
}

// Once the devices are known, a chosen device that is gone gives way to
// the system default, which is used instead, with the reason below it; the
// focus goes along. The device stays stored until the user chooses.
func TestGTKDeviceMenuWithAnUnpluggedDevice(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioOutputDevice("Unplugged")
	system := audiotest.NewStuck(audiotest.Opener{})
	t.Cleanup(system.Answer)
	app, _ := appWithSound(t, st, system)
	menu := app.window.status.outMenu
	waitMain(t, "the window", func() bool { return menu.Mapped() })
	onMain(func() { menu.Activate() })
	wantMenu(t, menu, menuState{choices: []string{"System default", "Unplugged"}, chosen: "Unplugged"})
	waitMain(t, "the focus on the chosen device", func() bool {
		cb := findCheck(menu.Popover(), "Unplugged")
		if !cb.HasFocus() {
			menu.Popover().ChildFocus(gtk.DirDown)
		}
		return cb.HasFocus()
	})
	system.Answer()
	const note = "Unplugged is not available"
	wantMenu(t, menu, menuState{choices: []string{"System default", audiotest.SpeakerName}, chosen: "System default", note: note})
	onMain(func() {
		if cb := findCheck(menu.Popover(), "System default"); !cb.HasFocus() || cb.TooltipText() != "System default\n"+note {
			t.Errorf("the system default has the focus %v, tooltip %q", cb.HasFocus(), cb.TooltipText())
		}
	})
	if got := st.AudioOutputDevice(); got != "Unplugged" {
		t.Errorf("showing the system default stored %q", got)
	}
	onMain(func() { findCheck(menu.Popover(), audiotest.SpeakerName).Activate() })
	waitMain(t, "the speaker stored", func() bool { return st.AudioOutputDevice() == audiotest.SpeakerName })
	onMain(func() { findCheck(menu.Popover(), "System default").Activate() })
	waitMain(t, "the system default stored", func() bool { return st.AudioOutputDevice() == "" })
}

// findCheck returns the entry named name below w (main loop only).
func findCheck(w gtk.Widgetter, name string) *gtk.CheckButton {
	if cb, ok := coreglib.BaseObject(w).Cast().(*gtk.CheckButton); ok {
		if got, _ := choiceText(cb); got == name {
			return cb
		}
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if cb := findCheck(c, name); cb != nil {
			return cb
		}
	}
	return nil
}

// A menu closed before the answer asks anew when it opens again; the late
// answer to the first question does not fill it twice.
func TestGTKDeviceMenuClosedBeforeTheAnswer(t *testing.T) {
	needGTK(t)
	system := audiotest.NewStuck(threeMics{})
	t.Cleanup(system.Answer)
	app, _ := appWithSound(t, settings.NewMemory(), system)
	menu := app.window.status.micMenu
	waitMain(t, "the window", func() bool { return menu.Mapped() })
	for range 3 {
		onMain(func() { menu.Popup() })
		waitMain(t, "the menu", func() bool { return menu.Popover().Mapped() })
		onMain(func() { menu.Popdown() })
		waitMain(t, "the menu closed", func() bool { return !menu.Popover().Mapped() })
	}
	onMain(func() { menu.Popup() })
	waitMain(t, "the menu", func() bool { return menu.Popover().Mapped() })
	system.Answer()
	want := menuState{choices: []string{"System default", "Webcam", "Headset", "Line in"}, chosen: "System default"}
	wantMenu(t, menu, want)
	time.Sleep(100 * time.Millisecond)
	wantMenu(t, menu, want)
}

// failing is a sound system without a sound server; it counts how often it
// is asked for its devices.
type failing struct {
	audiotest.Opener
	asked *atomic.Int32
}

func (f failing) Devices() (*device.List, error) {
	f.asked.Add(1)
	return nil, errors.New("no sound server")
}

// A sound system that fails is asked again only while the menu is open.
func TestGTKClosedDeviceMenuAsksNoMore(t *testing.T) {
	needGTK(t)
	var asked atomic.Int32
	app, _ := appWithSound(t, settings.NewMemory(), failing{asked: &asked})
	menu := app.window.status.outMenu
	waitMain(t, "the window", func() bool { return menu.Mapped() })
	// The idle microphone asks for the devices, too: only the menu counts.
	onMain(app.window.status.stopIdleMic)
	waitMain(t, "the idle microphone stopped", func() bool { return !app.window.status.idle.busy })
	asked.Store(0)
	onMain(func() { menu.Popup() })
	wantMenu(t, menu, menuState{choices: []string{"System default"}, chosen: "System default", silent: true})
	onMain(func() { menu.Popdown() })
	waitMain(t, "the menu closed", func() bool { return !menu.Popover().Mapped() })
	before := asked.Load()
	time.Sleep(devicelist.Retry + 500*time.Millisecond)
	if n := asked.Load(); before != 1 || n != before {
		t.Errorf("asked %d times with the menu open, %d times more after it closed; want 1 and 0", before, n-before)
	}
}

// Screen readers hear why the system default is used; asked over AT-SPI.
func TestGTKUnpluggedDeviceOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKUnpluggedDeviceOverATSPI") {
		return
	}
	st := settings.NewMemory()
	st.SetAudioOutputDevice("Unplugged")
	app, _ := appWithSound(t, st, audiotest.Opener{})
	menu := app.window.status.outMenu
	waitMain(t, "the window", func() bool { return menu.Mapped() })
	onMain(func() { menu.Activate() })
	wantMenu(t, menu, menuState{choices: []string{"System default", audiotest.SpeakerName}, chosen: "System default", note: "Unplugged is not available"})
	root := atspitest.Root(t)
	got := map[string]string{}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(got) == 0; time.Sleep(50 * time.Millisecond) {
		for _, n := range root.Find("", "System default") {
			if n.Showing() && n.Role() != "label" && n.Role() != "tool tip" {
				got[n.Role()] = n.Description()
			}
		}
	}
	if len(got) != 1 {
		t.Fatalf("entries named \"System default\": %v, want one", got)
	}
	for role, desc := range got {
		if desc != "Unplugged is not available" {
			t.Errorf("the %s is described as %q", role, desc)
		}
	}
}

// coming is a sound system whose devices come and go.
type coming struct {
	audiotest.Opener
	outs  atomic.Pointer[[]string]
	asked atomic.Int32
}

func (c *coming) Devices() (*device.List, error) {
	c.asked.Add(1)
	l := &device.List{Capture: []device.Info{{Name: audiotest.MicName}}}
	for _, n := range *c.outs.Load() {
		l.Playback = append(l.Playback, device.Info{Name: n})
	}
	return l, nil
}

func (c *coming) plug(names ...string) { c.outs.Store(&names) }

// An open device menu follows devices that go or come, also from and to
// none at all; the marked entry keeps the focus, nothing is stored, and a
// choice made meanwhile stays.
func TestGTKDeviceMenuFollowsTheDevices(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioOutputDevice("Headphones")
	sound := &coming{}
	sound.plug("Speaker", "Headphones")
	app, b := appWithSound(t, st, sound)
	menu := app.window.status.outMenu
	waitMain(t, "the window", func() bool { return menu.Mapped() })
	onMain(app.window.status.stopIdleMic) // it announces changes itself
	var stored atomic.Int32
	t.Cleanup(st.ConnectChanged(func(string) { stored.Add(1) }))
	onMain(func() { menu.Activate() })
	all := menuState{choices: []string{"System default", "Speaker", "Headphones"}, chosen: "Headphones"}
	wantMenu(t, menu, all)
	focusOn := func(name string) {
		t.Helper()
		waitMain(t, "the focus on "+name, func() bool {
			cb := findCheck(menu.Popover(), name)
			return cb != nil && cb.HasFocus()
		})
	}
	waitMain(t, "the focus in the menu", func() bool {
		cb := findCheck(menu.Popover(), "Headphones")
		if !cb.HasFocus() {
			menu.Popover().ChildFocus(gtk.DirDown)
		}
		return cb.HasFocus()
	})
	const gone = "Headphones is not available"
	change := func(names ...string) { sound.plug(names...); b.Emit(bus.SoundDevicesChanged{}) }
	change("Speaker")
	wantMenu(t, menu, menuState{choices: []string{"System default", "Speaker"}, chosen: "System default", note: gone})
	focusOn("System default")
	change()
	wantMenu(t, menu, menuState{choices: []string{"System default"}, chosen: "System default", note: gone})
	change("Speaker", "Headphones")
	wantMenu(t, menu, all)
	focusOn("Headphones")
	if n := stored.Load(); n != 0 {
		t.Errorf("following the devices stored %d settings", n)
	}
	onMain(func() { findCheck(menu.Popover(), "Speaker").Activate() })
	waitMain(t, "the speaker stored", func() bool { return st.AudioOutputDevice() == "Speaker" })
	change("Speaker")
	wantMenu(t, menu, menuState{choices: []string{"System default", "Speaker"}, chosen: "Speaker"})

	// Nothing new: the entries stay the same widgets. Closed, it asks no more.
	var before uintptr
	onMain(func() { before = coreglib.BaseObject(findCheck(menu.Popover(), "Speaker")).Native() })
	asked := sound.asked.Load()
	b.Emit(bus.SoundDevicesChanged{})
	waitMain(t, "the question", func() bool { return sound.asked.Load() == asked+1 })
	time.Sleep(50 * time.Millisecond)
	onMain(func() {
		if coreglib.BaseObject(findCheck(menu.Popover(), "Speaker")).Native() != before {
			t.Error("the entries were made anew though nothing changed")
		}
		menu.Popdown()
	})
	waitMain(t, "the menu to stop listening", func() bool { return bus.SubscribeCount[bus.SoundDevicesChanged](b) == 0 })
	b.Emit(bus.SoundDevicesChanged{})
	time.Sleep(100 * time.Millisecond)
	if n := sound.asked.Load(); n != asked+1 {
		t.Errorf("closed, the menu asked %d times more", n-asked-1)
	}
}
