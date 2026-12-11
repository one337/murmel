package prefs

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
)

// appearanceRows lists the titles of the rows in w, in their order.
func appearanceRows(w gtk.Widgetter) []string {
	var out []string
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		switch r := coreglib.BaseObject(w).Cast().(type) {
		case *adw.ComboRow:
			out = append(out, r.Title())
			return
		case *adw.SwitchRow:
			out = append(out, r.Title())
			return
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(w)
	return out
}

// switchIn finds the GtkSwitch in w.
func switchIn(w gtk.Widgetter) *gtk.Switch {
	if s, ok := coreglib.BaseObject(w).Cast().(*gtk.Switch); ok {
		return s
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if s := switchIn(c); s != nil {
			return s
		}
	}
	return nil
}

// The Tree Lines switch sits in Appearance below the user overview, starts
// off (the default) or as stored, and its switch turns the setting on and
// off.
func TestGTKTreeLinesRow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	var win *gtk.Window
	var sw *gtk.Switch
	onMain(func() {
		group := appearanceGroup(st)
		rows := appearanceRows(group)
		if len(rows) != 3 || rows[1] != "User Overview Beside Channel Names" || rows[2] != "Tree Lines" {
			t.Errorf("Appearance rows %q, want Tree Lines after the user overview", rows)
		}
		win = gtk.NewWindow()
		win.SetChild(group)
		win.Present()
		sw = switchIn(group)
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	if sw == nil {
		t.Fatal("the group has no switch")
	}
	onMain(func() {
		if sw.Active() {
			t.Error("starts on, want off (the default)")
		}
		sw.Emit("activate") // what a click on the switch runs
	})
	waitFor(t, "the setting on", func() bool { return st.TreeLines() && sw.Active() })
	onMain(func() { sw.Emit("activate") })
	waitFor(t, "the setting off", func() bool { return !st.TreeLines() && !sw.Active() })
	onMain(func() {
		st.SetTreeLines(true)
		if !treeLinesRow(st).Active() {
			t.Error("a new row starts off with the setting on")
		}
	})
}

// waitFor waits up to 5 s until cond (run on the main loop) holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		ok := false
		onMain(func() { ok = cond() })
		if ok {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
