package ui

import (
	"testing"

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
}

// A problem that can be dealt with in the preferences offers a button
// that opens them on the page with the passwords; other problems have no
// button.
func TestGTKPasswordProblemPreferencesButton(t *testing.T) {
	needGTK(t)
	onMain(func() {
		toast := passwordProblemToast(bus.PasswordProblem{Text: "x", Preferences: true}, false)
		target := toast.ActionTargetValue()
		if toast.ButtonLabel() != "Preferences" || toast.ActionName() != "app.preferences-page" ||
			target == nil || target.String() != PrefsGeneralPage {
			t.Errorf("with preferences: button %q, action %q, target %v", toast.ButtonLabel(), toast.ActionName(), target)
		}
		toast = passwordProblemToast(bus.PasswordProblem{Text: "x"}, false)
		if toast.ButtonLabel() != "" || toast.ActionName() != "" {
			t.Errorf("without preferences: button %q, action %q", toast.ButtonLabel(), toast.ActionName())
		}
	})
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
