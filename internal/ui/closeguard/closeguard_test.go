package closeguard

import (
	"os"
	"runtime"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/testguard"
)

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	testguard.Check()
	if os.Getenv("MURMEL_GTK_TESTS") == "" || !gtk.InitCheck() {
		os.Exit(m.Run())
	}
	adw.Init()
	loop := glib.NewMainLoop(nil, false)
	code := 0
	go func() {
		code = m.Run()
		glib.IdleAdd(func() bool { loop.Quit(); return false })
	}()
	loop.Run()
	os.Exit(code)
}

func needGTK(t *testing.T) {
	t.Helper()
	if os.Getenv("MURMEL_GTK_TESTS") == "" {
		t.Skip("needs GTK and a display: run with MURMEL_GTK_TESTS=1 under xvfb-run (tools/verify.sh)")
	}
}

func onMain(f func()) {
	done := make(chan struct{})
	glib.IdleAdd(func() bool { f(); close(done); return false })
	<-done
}

// A guard asks only while its dialog has unsaved input, and goes when the
// dialog closes: closing later no longer asks, and no guard is left over.
func TestGTKGuardGoesWithItsDialog(t *testing.T) {
	needGTK(t)
	unsaved, asked := true, 0
	var win *adw.Window
	var d *adw.Dialog
	onMain(func() {
		win = adw.NewWindow()
		win.Present()
		d = adw.NewDialog()
		d.SetChild(gtk.NewLabel("input"))
		d.Present(win)
		Set(d, Guard{Unsaved: func() bool { return unsaved }, Ask: func(done func(bool)) { asked++; done(false) }})
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	var closedBack []bool
	onMain(func() {
		if !Unsaved(d) {
			t.Error("Unsaved false with unsaved input")
		}
		Settle(d, func(closed bool) { closedBack = append(closedBack, closed) })
		unsaved = false
		if Unsaved(d) {
			t.Error("Unsaved true without unsaved input")
		}
		Settle(d, func(closed bool) { closedBack = append(closedBack, closed) })
	})
	if asked != 1 || len(closedBack) != 2 || closedBack[0] || !closedBack[1] {
		t.Fatalf("asked %d times, told %v; want asked once, told [false true]", asked, closedBack)
	}
	onMain(func() {
		if len(guards) != 0 {
			t.Errorf("%d guards left after the dialog closed", len(guards))
		}
		unsaved = true
		if Unsaved(d) {
			t.Error("a closed dialog still counts as unsaved")
		}
	})
}
