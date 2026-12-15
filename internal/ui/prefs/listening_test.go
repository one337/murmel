package prefs

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
)

// listeningRows returns the two rows of the Listening In group; ok is
// false (and the test failed) when they are not there. It runs on the
// main loop, so it does not stop the test.
func listeningRows(t *testing.T, group *adw.PreferencesGroup) (mode *adw.ComboRow, amount *adw.SpinRow, ok bool) {
	t.Helper()
	mode, ok1 := group.Row(0).(*adw.ComboRow)
	amount, ok2 := group.Row(1).(*adw.SpinRow)
	if !ok1 || !ok2 {
		t.Error("the group does not hold the selection of when and the amount")
	}
	return mode, amount, ok1 && ok2
}

// The group starts at Off and 50 %, with the amount greyed out; choosing
// a mode stores it and makes the amount usable, Off greys it out again.
// The amount goes from 10 to 100 % in steps of 10 and is stored as is.
func TestGTKListeningGroup(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	onMain(func() {
		group := listeningGroup(st)
		if got := group.Title(); got != "Listening In" {
			t.Errorf("heading %q", got)
		}
		mode, amount, ok := listeningRows(t, group)
		if !ok {
			return
		}
		if got := mode.Selected(); got != 0 {
			t.Errorf("starts at choice %d, want 0 (off, the default)", got)
		}
		if n := mode.Model().NItems(); n != 3 {
			t.Errorf("%d choices, want 3", n)
		}
		if !mode.UseSubtitle() {
			t.Error("the choice is not shown below the title")
		}
		if got := amount.Value(); got != 50 {
			t.Errorf("amount starts at %v, want 50", got)
		}
		if amount.Sensitive() {
			t.Error("the amount can be changed while the mode is off")
		}
		adj := amount.Adjustment()
		if adj.Lower() != 10 || adj.Upper() != 100 || adj.StepIncrement() != 10 {
			t.Errorf("amount %v to %v in steps of %v, want 10 to 100 in steps of 10",
				adj.Lower(), adj.Upper(), adj.StepIncrement())
		}

		for i, want := range []string{"talk", "always", "off", "talk"} {
			idx := map[string]uint{"off": 0, "talk": 1, "always": 2}[want]
			mode.SetSelected(idx)
			if got := st.ListenerAttenuation(); got != want {
				t.Errorf("step %d: choice %d stored as %q, want %q", i, idx, got, want)
			}
			if got := amount.Sensitive(); got != (want != "off") {
				t.Errorf("step %d: mode %q, amount sensitive %v", i, want, got)
			}
		}

		spins := allOfType(amount, "GtkSpinButton")
		if len(spins) != 1 {
			t.Errorf("%d spin buttons in the row, want 1", len(spins))
			return
		}
		// What the Up key does.
		coreglib.BaseObject(spins[0]).Emit("change-value", gtk.ScrollStepUp)
		if got := st.ListenerAttenuationPercent(); got != 60 {
			t.Errorf("one step up from 50 stored as %d, want 60", got)
		}
		amount.SetValue(100)
		if got := st.ListenerAttenuationPercent(); got != 100 {
			t.Errorf("100 stored as %d", got)
		}
		amount.SetText("37")
		amount.Update()
		if got := st.ListenerAttenuationPercent(); got != 40 {
			t.Errorf("37 typed in, stored as %d, want 40", got)
		}
	})
}

// A new group shows the stored values: mode, amount and whether the
// amount can be changed.
func TestGTKListeningGroupShowsStoredValues(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetListenerAttenuation("always")
	st.SetListenerAttenuationPercent(80)
	onMain(func() {
		mode, amount, ok := listeningRows(t, listeningGroup(st))
		if !ok {
			return
		}
		if got := mode.Selected(); got != 2 {
			t.Errorf("stored always shown as choice %d, want 2", got)
		}
		if got := amount.Value(); got != 80 {
			t.Errorf("stored 80 %% shown as %v", got)
		}
		if !amount.Sensitive() {
			t.Error("the amount is greyed out although the mode is always")
		}
	})
}

// The group sits on the Output page, right after Reception.
func TestGTKListeningGroupOnOutputPage(t *testing.T) {
	needGTK(t)
	onMain(func() {
		page, _ := audioOutputPage(settings.NewMemory())
		var titles []string
		for _, w := range allOfType(page, "AdwPreferencesGroup") {
			titles = append(titles, coreglib.BaseObject(w).Cast().(*adw.PreferencesGroup).Title())
		}
		if n := len(titles); n < 2 || titles[n-2] != "Reception" || titles[n-1] != "Listening In" {
			t.Errorf("groups %q, want Listening In last, after Reception", titles)
		}
	})
}
