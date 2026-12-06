package channeltree

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/leonelquinteros/gotext"

	"github.com/one337/murmel/internal/bus"
)

// valueText is the value a volume slider shows next to it. It runs on the
// main loop, so it reports a missing value with Error, not Fatal.
func valueText(t *testing.T, scale *gtk.Scale) string {
	t.Helper()
	l, ok := find[*gtk.Label](scale)
	if !ok {
		t.Error("the slider shows no value")
		return ""
	}
	return l.Text()
}

// "Reset Volume" is greyed out while the slider is at 100 % and sets it
// back to 100 % otherwise.
func TestGTKVolumeControlReset(t *testing.T) {
	needGTK(t)
	onMain(func() {
		var got []float64
		section := gio.NewMenu()
		group := gio.NewSimpleActionGroup()
		w := addVolumeControl(section, group, "v", "Volume", 0, 1, func(v float64) { got = append(got, v) })
		scale, _ := find[*gtk.Scale](w)
		reset := group.LookupAction("v-reset")
		if reset == nil {
			t.Error("no reset action")
			return
		}
		if n := section.NItems(); n != 2 {
			t.Errorf("the section has %d items, want the slider and the reset entry", n)
			return
		}
		if a := section.ItemAttributeValue(1, "action", nil); a == nil || a.String() != "ctx.v-reset" {
			t.Errorf("the second entry runs %v, want ctx.v-reset", a)
		}
		if reset.Enabled() {
			t.Error("reset is offered at 100 %")
		}
		scale.SetValue(50)
		if !reset.Enabled() {
			t.Error("reset is greyed out at 50 %")
		}
		reset.Activate(nil)
		if scale.Value() != 100 || reset.Enabled() {
			t.Errorf("after reset: slider at %.0f, reset offered %v; want 100 and greyed out", scale.Value(), reset.Enabled())
		}
		if len(got) != 2 || got[0] != 0.5 || got[1] != 1 {
			t.Errorf("the slider set %v, want [0.5 1]", got)
		}

		addVolumeControl(gio.NewMenu(), group, "w", "Volume", 0, 0.5, func(float64) {})
		if w := group.LookupAction("w-reset"); w == nil || !w.Enabled() {
			t.Error("reset is greyed out for a volume of 50 %")
		}
	})
}

// A volume above the slider's range puts the slider at its right end and
// is shown as it is, until the slider moves.
func TestGTKVolumeSliderShowsVolumeAboveItsRange(t *testing.T) {
	needGTK(t)
	onMain(func() {
		var got []float64
		_, scale := volumeSlider("Volume", 0, 3.16, func(v float64, _ bool) { got = append(got, v) })
		if scale.Value() != 200 {
			t.Errorf("slider at %.0f, want its right end", scale.Value())
		}
		if s := valueText(t, scale); s != "316%" {
			t.Errorf("the slider shows %q, want 316%%", s)
		}
		if len(got) != 0 {
			t.Errorf("showing the slider set %v, want nothing", got)
		}
		scale.SetValue(150)
		if s := valueText(t, scale); s != "150%" {
			t.Errorf("after moving the slider shows %q, want 150%%", s)
		}
		if len(got) != 1 || got[0] != 1.5 {
			t.Errorf("moving the slider set %v, want [1.5]", got)
		}
		_, inRange := volumeSlider("Volume", 0, 0.7, func(float64, bool) {})
		if s := valueText(t, inRange); s != "70%" {
			t.Errorf("a volume of 70 %% shows %q", s)
		}
	})
}

// In the user menu, "Reset Volume" is greyed out at 100 % and otherwise
// sets the user's volume back to 100 %.
func TestGTKUserMenuResetsVolume(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := focusTree(t, 5, 40)
	volume := record[bus.UserLocalAudioRequested](t, b)
	pop := openUserMenu(t, tree, 20)
	onMain(func() {
		scale, _ := find[*gtk.Scale](pop)
		if entrySensitive(t, pop, "Reset Volume") {
			t.Error("reset is not greyed out at 100 %")
		}
		scale.SetValue(50)
		if !entrySensitive(t, pop, "Reset Volume") {
			t.Error("reset is greyed out at 50 %")
		}
		if !pop.ActivateAction("ctx.local-volume-reset", nil) {
			t.Error("the user menu has no reset entry")
		}
		if scale.Value() != 100 {
			t.Errorf("after reset the slider is at %.0f, want 100", scale.Value())
		}
	})
	got := volume(2)
	if len(got) != 2 || got[0].Volume != 0.5 || got[1].Volume != 1 || got[1].Session != 20 {
		t.Errorf("the menu requested %+v, want 50 %% then 100 %% for user 20", got)
	}
	onMain(func() { pop.Popdown() })
}

// The value next to a volume slider, which screen readers read too, comes
// from the translation: "50%" in English, "50 %" in German (po/de.po).
func TestVolumeTextIsTranslated(t *testing.T) {
	if _, err := exec.LookPath("msgfmt"); err != nil {
		t.Skip("msgfmt not installed")
	}
	lib, lang, dom := gotext.GetLibrary(), gotext.GetLanguage(), gotext.GetDomain()
	t.Cleanup(func() { gotext.Configure(lib, lang, dom) })

	gotext.Configure("", "en", "murmel")
	if got := volumeText(50); got != "50%" {
		t.Errorf("English: %q, want 50%%", got)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "de", "LC_MESSAGES"), 0o755); err != nil {
		t.Fatal(err)
	}
	mo := filepath.Join(dir, "de", "LC_MESSAGES", "murmel.mo")
	if out, err := exec.Command("msgfmt", "--check", "-o", mo, "../../../po/de.po").CombinedOutput(); err != nil {
		t.Fatalf("msgfmt: %v\n%s", err, out)
	}
	gotext.Configure(dir, "de", "murmel")
	if got := volumeText(49.6); got != "50 %" {
		t.Errorf("German: %q, want 50 %%", got)
	}
}
