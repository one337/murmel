package prefs

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/testguard"
	"github.com/one337/murmel/internal/ui/secrets/secretstest"
)

// The leak tests need GTK and a display. tools/verify.sh runs them under
// xvfb-run with MURMEL_GTK_TESTS=1 in a throwaway HOME; without it they
// are skipped, so a plain `go test` never opens a display.

var gtkReady bool

// GTK must run on the main thread: TestMain keeps it there and runs the
// GLib main loop while the tests run on other goroutines.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	testguard.Check()
	cleanup := secretstest.Isolate()
	audiotest.Install()
	code := runTests(m)
	cleanup()
	os.Exit(audiotest.Done(code))
}

func runTests(m *testing.M) int {
	if os.Getenv("MURMEL_GTK_TESTS") == "" || !gtk.InitCheck() {
		return m.Run()
	}
	adw.Init()
	gtkReady = true
	bus.SetMainLoop(func(f func() bool) { glib.IdleAdd(f) })
	loop := glib.NewMainLoop(nil, false)
	code := 0
	go func() {
		code = m.Run()
		glib.IdleAdd(func() bool { loop.Quit(); return false })
	}()
	loop.Run()
	return code
}

// needGTK skips a test without GTK and a display, except in CI, where a
// GTK test that cannot run is a failure.
func needGTK(t *testing.T) {
	t.Helper()
	if gtkReady {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatal("GTK test cannot run in CI: GTK did not start (tools/verify.sh runs it under xvfb-run with MURMEL_GTK_TESTS=1)")
	}
	t.Skip("needs GTK and a display: run with MURMEL_GTK_TESTS=1 under xvfb-run (tools/verify.sh)")
}

func onMain(f func()) {
	done := make(chan struct{})
	glib.IdleAdd(func() bool { f(); close(done); return false })
	<-done
}

// leakWatch counts the watched GObjects finalized and holds the watched
// Go structs weakly.
type leakWatch struct {
	objects int
	// log, when set, is what the log package writes to; watched says from
	// where in it an object's address (as gotk4 logs it) means the object.
	log       *syncBuffer
	watched   map[string]int
	finalized atomic.Int32
	structs   []func() bool // reports whether a struct is still alive
}

func (w *leakWatch) object(o coreglib.Objector) {
	w.objects++
	if w.log != nil {
		if w.watched == nil {
			w.watched = map[string]int{}
		}
		address := fmt.Sprintf("%#x", coreglib.BaseObject(o).Native())
		if _, again := w.watched[address]; !again {
			w.watched[address] = len(w.log.String())
		}
	}
	coreglib.WeakRefObject(o, func() { w.finalized.Add(1) })
}

func watchStruct[T any](w *leakWatch, p *T) {
	if p == nil {
		return
	}
	wp := weak.Make(p)
	w.structs = append(w.structs, func() bool { return wp.Value() != nil })
}

// leakDeadline is how long a leak check waits for everything it watches
// to be freed. Without a leak that takes a few collections; the limit
// leaves room for slow, loaded machines and only runs out when something
// stays alive.
const leakDeadline = 30 * time.Second

// check collects with main-loop turns in between (gotk4 releases nested
// widgets one level per collection, on the main loop) until every watched
// struct and dialog is freed, and fails with what is still alive once
// leakDeadline has passed.
func (w *leakWatch) check(t *testing.T, what string) {
	t.Helper()
	start := time.Now()
	for {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
		onMain(func() {})
		structs := 0
		for _, alive := range w.structs {
			if alive() {
				structs++
			}
		}
		objects := w.objects - int(w.finalized.Load())
		if structs == 0 && objects == 0 {
			return
		}
		if time.Since(start) >= leakDeadline {
			left := fmt.Sprintf("%d of %d dialogs not finalized", objects, w.objects)
			if len(w.structs) > 0 {
				left = fmt.Sprintf("%d of %d owner structs still held, %s", structs, len(w.structs), left)
			}
			t.Fatalf("%s: after %v %s", what, leakDeadline, left)
		}
	}
}

func testWindow(t *testing.T) *adw.Window {
	t.Helper()
	var win *adw.Window
	onMain(func() {
		win = adw.NewWindow()
		win.SetDefaultSize(900, 700)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	return win
}

const cycles = 50

// Opening and closing Preferences 50 times frees every dialog; the
// certificate list of the Identity page goes with its dialog.
func TestGTKPreferencesAreFreed(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Generate("qa", ""); err != nil {
		t.Fatal(err)
	}
	st := settings.NewMemory()
	b := bus.New(nil)
	win := testWindow(t)

	var w leakWatch
	for range cycles {
		var d, dc *adw.PreferencesDialog
		onMain(func() {
			pw := New(st, mgr, fixedPasswords{}, nil, audiotest.Opener{}, b, nil)
			w.object(pw.PreferencesDialog)
			pw.Present(win)
			d = pw.PreferencesDialog
		})
		onMain(func() { d.ForceClose() })
		// The Identity page's certificate list, in a dialog of its own.
		onMain(func() {
			pw := adw.NewPreferencesDialog()
			page, c := identityPage(st, mgr, pw)
			pw.Add(page)
			watchStruct(&w, c)
			w.object(pw)
			pw.Present(win)
			dc = pw
		})
		onMain(func() { dc.ForceClose() })
		d, dc = nil, nil
	}
	w.check(t, "preferences")
}

// collect runs garbage collections with main-loop turns in between.
func collect() {
	for range 12 {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
		onMain(func() {})
	}
}

// onNotify still reaches its row after the Go side collected everything
// it could: the row lives on in the window, the test keeps no reference.
func TestGTKOnNotifyWorksAfterGC(t *testing.T) {
	needGTK(t)
	var win *adw.Window
	var got atomic.Int32
	onMain(func() {
		win = adw.NewWindow()
		row := adw.NewSwitchRow()
		onNotify(row, "active", func(row *adw.SwitchRow) {
			if row.Active() {
				got.Add(1)
			}
		})
		list := gtk.NewListBox()
		list.Append(row)
		win.SetContent(list)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	collect()
	onMain(func() {
		list := coreglib.BaseObject(win.Content()).Cast().(*gtk.ListBox)
		r := coreglib.BaseObject(list.RowAtIndex(0)).Cast().(*adw.SwitchRow)
		r.SetActive(true)
	})
	if got.Load() != 1 {
		t.Fatalf("the notify callback ran %d times after GC, want 1", got.Load())
	}
}

// Preferences opened through Show and closed are freed without their
// destroy signal reaching Go handlers that gotk4 has already released
// ("cannot be resurrected for generated closure").
func TestGTKClosedPreferencesGoQuietly(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	var buf syncBuffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	st := settings.NewMemory()
	b := bus.New(nil)
	win := testWindow(t)

	w := leakWatch{log: &buf}
	for range 5 {
		var pw *Window
		onMain(func() {
			pw = Show(win, st, mgr, fixedPasswords{}, nil, audiotest.Opener{}, b, nil)
			w.object(pw.PreferencesDialog)
		})
		onMain(func() { pw.ForceClose() })
		pw = nil
	}
	w.check(t, "preferences")
	if late := w.lateSignals(); len(late) > 0 {
		t.Fatalf("%d signals reached released Go handlers:\n%s", len(late), strings.Join(late, "\n"))
	}
}

// lateSignals are the lines of the log that tell of a signal of one of the
// watched objects that reached released Go handlers. Other tests' dialogs
// that were never closed are freed at any time and log the same; a watched
// object can even have the address of one freed just before, so a line
// counts only after the object was watched.
func (w *leakWatch) lateSignals() []string {
	var out []string
	log := w.log.String()
	for address, from := range w.watched {
		for line := range strings.SplitSeq(log[from:], "\n") {
			if strings.Contains(line, "object "+address+" cannot be resurrected") {
				out = append(out, line)
			}
		}
	}
	return out
}

// syncBuffer is a bytes.Buffer safe for the log package's concurrent use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
