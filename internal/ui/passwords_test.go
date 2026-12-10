package ui

import (
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// A password problem stays 10 seconds, or until dismissed while a dialog
// covers the window.
func TestGTKPasswordProblemToastTimeout(t *testing.T) {
	needGTK(t)
	onMain(func() {
		if got := passwordProblemToast(bus.PasswordProblem{Text: "x"}, false).Timeout(); got != 10 {
			t.Errorf("without a dialog: timeout %d", got)
		}
		if got := passwordProblemToast(bus.PasswordProblem{Text: "x"}, true).Timeout(); got != 0 {
			t.Errorf("with a dialog: timeout %d", got)
		}
	})
}

// The window shows a reported password problem as a toast.
func TestGTKPasswordProblemIsShown(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	const text = "Password not saved: test"
	b.Emit(bus.PasswordProblem{Text: text})
	waitMain(t, "the toast", func() bool { return hasLabel(app.window.toasts, text) })
	onMain(func() {
		if toastButton(app.window.toasts, "Retry") != nil {
			t.Error("a problem without a retry offers Retry")
		}
	})
}

// A password problem with a retry offers it as the toast's Retry button.
func TestGTKPasswordProblemRetry(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	var retried atomic.Int32
	b.Emit(bus.PasswordProblem{Text: "Password not saved: test", Retry: func() { retried.Add(1) }})
	var button *gtk.Button
	waitMain(t, "the Retry button", func() bool {
		button = toastButton(app.window.toasts, "Retry")
		return button != nil
	})
	onMain(func() { button.Activate() })
	waitMain(t, "the retry", func() bool { return retried.Load() == 1 })
}

// The audio notifications offer Preferences, opening the page of the
// device without sound.
func TestGTKAudioProblemOpensItsPreferencesPage(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	pages := make(chan string, 2)
	onMain(func() { app.OnPreferences(func(page string) { pages <- page }) })
	last := ""
	for _, c := range []struct {
		output     bool
		text, page string
	}{
		{false, "No audio from the microphone", PrefsInputPage},
		{true, "No audio on the output device", PrefsOutputPage},
	} {
		if last != "" {
			waitMain(t, "the previous toast gone", func() bool { return !hasLabel(app.window.toasts, last) })
		}
		b.Emit(bus.AudioDeviceProblem{Output: c.output})
		var button *gtk.Button
		waitMain(t, c.text, func() bool {
			button = toastButton(app.window.toasts, "Preferences")
			return hasLabel(app.window.toasts, c.text) && button != nil
		})
		onMain(func() { button.Activate() })
		select {
		case got := <-pages:
			if got != c.page {
				t.Errorf("%s: opened page %q, want %q", c.text, got, c.page)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the preferences were not opened", c.text)
		}
		last = c.text
	}
}

// app.preferences opens the preferences on their first page,
// app.preferences-page on the page it names.
func TestGTKPreferencesActions(t *testing.T) {
	needGTK(t)
	app, _ := testApp(t)
	var pages []string
	onMain(func() {
		app.OnPreferences(func(page string) { pages = append(pages, page) })
		app.ActivateAction("preferences", nil)
		app.ActivateAction("preferences-page", glib.NewVariantString(PrefsGeneralPage))
	})
	if len(pages) != 2 || pages[0] != "" || pages[1] != PrefsGeneralPage {
		t.Errorf("pages %q", pages)
	}
}

// toastButton returns the button labelled label on a toast shown below w,
// or nil.
func toastButton(w gtk.Widgetter, label string) *gtk.Button {
	if coreglib.BaseObject(w).Type().Name() == "AdwToastWidget" {
		return findButton(w, label)
	}
	for child := gtk.BaseWidget(w).FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if b := toastButton(child, label); b != nil {
			return b
		}
	}
	return nil
}

// hasLabel reports whether a label below w shows text.
func hasLabel(w gtk.Widgetter, text string) bool {
	if l, ok := w.(*gtk.Label); ok && l.Label() == text {
		return true
	}
	for child := gtk.BaseWidget(w).FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if hasLabel(child, text) {
			return true
		}
	}
	return false
}
