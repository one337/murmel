package prefs

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/effects"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Long names, as sound systems and users give them.
const (
	longMic     = "Family 17h/19h HD Audio Controller Analog Stereo Microphone Input"
	longSpeaker = "Family 17h/19h HD Audio Controller Analog Stereo Headphones Output"
	longSound   = "a-long-recorded-notification-sound-for-messages.ogg"
)

// longNames lists one microphone and one speaker with long names.
type longNames struct{ audiotest.Opener }

func (longNames) Devices() (*device.List, error) {
	return &device.List{
		Capture:  []device.Info{{Name: longMic}},
		Playback: []device.Info{{Name: longSpeaker}},
	}, nil
}

// labelsShowing returns the texts of the labels inside w that are on
// screen and their full text fits (not cut with an ellipsis).
func labelsShowing(w gtk.Widgetter) map[string]bool {
	shown := map[string]bool{}
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if l, ok := coreglib.BaseObject(c).Cast().(*gtk.Label); ok && l.Mapped() && l.Width() > 0 && !l.Layout().IsEllipsized() {
				shown[l.Text()] = true
			}
			walk(c)
		}
	}
	walk(w)
	return shown
}

// rowsIn360 shows the rows in a window of the narrowest width Murmel
// allows and waits until all of them are laid out.
func rowsIn360(t *testing.T, rows ...*adw.ComboRow) {
	t.Helper()
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(360, 600)
		list := gtk.NewListBox()
		list.AddCSSClass("boxed-list")
		for _, r := range rows {
			list.Append(r)
		}
		win.SetChild(list)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	deadline := time.Now().Add(5 * time.Second)
	for {
		laidOut := true
		onMain(func() {
			for _, r := range rows {
				laidOut = laidOut && r.Mapped() && r.Width() > 0
			}
		})
		if laidOut {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("rows not laid out within 5 s")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitShown waits until row shows text in full as its subtitle, and fails
// with what it shows instead.
func waitShown(t *testing.T, row *adw.ComboRow, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var subtitle string
		var shown map[string]bool
		onMain(func() {
			subtitle = row.Subtitle()
			shown = labelsShowing(row)
		})
		if subtitle == text && shown[text] {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("row %q: subtitle %q, labels shown in full %v; want %q shown in full as the subtitle",
				row.Title(), subtitle, shown, text)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// In the narrowest window, the device rows show the chosen device's long
// name in full, also after choosing another one.
func TestGTKDeviceRowsShowTheWholeName(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetAudioInputDevice(longMic)
	var in, out *adw.ComboRow
	onMain(func() {
		list, _ := longNames{}.Devices()
		var fillIn, fillOut func(*device.List)
		in, fillIn = deviceRow(st.AudioInputDevice, st.SetAudioInputDevice, func(l *device.List) []device.Info { return l.Capture })
		out, fillOut = deviceRow(st.AudioOutputDevice, st.SetAudioOutputDevice, func(l *device.List) []device.Info { return l.Playback })
		fillIn(list)
		fillOut(list)
	})
	rowsIn360(t, in, out)
	waitShown(t, in, longMic)
	waitShown(t, out, i18n.Tr("System default"))

	onMain(func() {
		in.SetSelected(0)
		out.SetSelected(1)
	})
	waitShown(t, in, i18n.Tr("System default"))
	waitShown(t, out, longSpeaker)
	if got := st.AudioOutputDevice(); got != longSpeaker {
		t.Errorf("output device stored as %q, want %q", got, longSpeaker)
	}
}

// In the narrowest window, an event sound row shows a chosen file's long
// name in full, and the built-in sound after switching back.
func TestGTKSoundRowShowsTheWholeName(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	ev := effects.Events[0]
	st.SetSoundEvents(map[string]string{string(ev): effects.FileChoice(filepath.Join(t.TempDir(), longSound))})
	var row *adw.ComboRow
	onMain(func() {
		pw := adw.NewPreferencesDialog()
		row = soundEventRow(st, effects.NewPlayer(audiotest.Opener{}), func() *gtk.Window { return nil },
			weakref.New(pw), t.TempDir(), ev)
	})
	rowsIn360(t, row)
	waitShown(t, row, longSound)

	onMain(func() { row.SetSelected(1) })
	var first string
	onMain(func() { first = builtinLabel(effects.Builtins[0]) })
	waitShown(t, row, first)
}
