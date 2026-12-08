package prefs

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
)

// findType returns the first widget of the GType name inside w.
func findType(w gtk.Widgetter, name string) gtk.Widgetter {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if coreglib.BaseObject(c).TypeFromInstance().Name() == name {
			return c
		}
		if f := findType(c, name); f != nil {
			return f
		}
	}
	return nil
}

// labelsOnScreen returns the texts of the non-empty labels inside w that
// are on screen, and of those the ones cut with an ellipsis.
func labelsOnScreen(w gtk.Widgetter) (shown, cut []string) {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l, ok := coreglib.BaseObject(c).Cast().(*gtk.Label); ok && l.Mapped() && l.Width() > 0 && l.Text() != "" {
			shown = append(shown, l.Text())
			if l.Layout().IsEllipsized() {
				cut = append(cut, l.Text())
			}
		}
		s, k := labelsOnScreen(c)
		shown, cut = append(shown, s...), append(cut, k...)
	}
	return shown, cut
}

// In the narrowest window, the page switcher at the bottom of Preferences
// shows every page's title in full.
func TestGTKPageTitlesFitTheNarrowWindow(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	var win *adw.Window
	var pw *Window
	onMain(func() {
		win = adw.NewWindow()
		win.SetDefaultSize(360, 760)
		win.Present()
		pw = New(settings.NewMemory(), mgr, fixedPasswords{}, nil, audiotest.Opener{}, bus.New(nil), nil)
		pw.Present(win)
	})
	t.Cleanup(func() { onMain(func() { pw.ForceClose(); win.Destroy() }) })

	titles := []string{i18n.Tr("Identity"), i18n.Tr("Input"), i18n.Tr("Output"), i18n.Tr("Chat"), i18n.Tr("General")}
	var shown, cut []string
	deadline := time.Now().Add(5 * time.Second)
	for {
		onMain(func() {
			shown, cut = nil, nil
			if bar := findType(pw, "AdwViewSwitcherBar"); bar != nil {
				shown, cut = labelsOnScreen(bar)
			}
		})
		all := true
		for _, title := range titles {
			all = all && slices.Contains(shown, title)
		}
		if all && len(cut) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("page switcher at the bottom shows %q, cut %q; want all of %q in full", shown, cut, titles)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
