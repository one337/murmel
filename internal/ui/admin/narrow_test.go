package admin

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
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

// editorIn opens the channel editor in a window of the given width.
func editorIn(t *testing.T, width int) *adw.Dialog {
	t.Helper()
	b := bus.New(nil)
	t.Cleanup(b.Close)
	var win *adw.Window
	var d *adw.Dialog
	onMain(func() {
		win = adw.NewWindow()
		// The test display may be smaller than the window: the size
		// request holds the window at this width all the same.
		win.SetSizeRequest(width, 700)
		win.Present()
		_, d = newChannelEditor(b, bus.ChannelInfo{ID: 5, Name: "Lobby"}, PageGeneral)
		d.Present(win)
	})
	t.Cleanup(func() { onMain(func() { d.ForceClose(); win.Destroy() }) })
	return d
}

// inHeader returns the widget of the GType name in d's header bar (the
// switcher bar at the bottom has a switcher of its own).
func inHeader(d *adw.Dialog, typ string) gtk.Widgetter {
	if hdr := findType(d, "AdwHeaderBar"); hdr != nil {
		return findType(hdr, typ)
	}
	return nil
}

// waitLabels waits until the labels on screen inside the widget that part
// returns include all of want and none of them is cut.
func waitLabels(t *testing.T, typ string, part func() gtk.Widgetter, want []string) {
	t.Helper()
	var shown, cut []string
	deadline := time.Now().Add(5 * time.Second)
	for {
		onMain(func() {
			shown, cut = nil, nil
			if w := part(); w != nil {
				shown, cut = labelsOnScreen(w)
			}
		})
		all := true
		for _, s := range want {
			all = all && slices.Contains(shown, s)
		}
		if all && len(cut) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s shows %q, cut %q; want all of %q in full", typ, shown, cut, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func pageTitles() []string {
	return []string{i18n.Tr("General"), i18n.Tr("Description"), i18n.Tr("Groups"), i18n.Tr("Permissions")}
}

// In the narrowest window, the channel editor switches its pages at the
// bottom, every page title in full, and its header names the dialog and
// the channel.
func TestGTKChannelEditorNarrow(t *testing.T) {
	needGTK(t)
	d := editorIn(t, 360)
	waitLabels(t, "AdwViewSwitcherBar", func() gtk.Widgetter { return findType(d, "AdwViewSwitcherBar") }, pageTitles())
	waitLabels(t, "AdwWindowTitle", func() gtk.Widgetter { return inHeader(d, "AdwWindowTitle") },
		[]string{i18n.Tr("Edit Channel"), "Lobby"})
	onMain(func() {
		if s := inHeader(d, "AdwViewSwitcher"); s != nil {
			t.Error("the switcher in the header is still there")
		}
	})
}

// Wide, the pages switch in the header as before, every title in full,
// and there is no switcher at the bottom.
func TestGTKChannelEditorWide(t *testing.T) {
	needGTK(t)
	d := editorIn(t, 1000)
	waitLabels(t, "AdwViewSwitcher", func() gtk.Widgetter { return inHeader(d, "AdwViewSwitcher") }, pageTitles())
	onMain(func() {
		if bar := findType(d, "AdwViewSwitcherBar"); bar == nil || coreglib.BaseObject(bar).Cast().(*adw.ViewSwitcherBar).Reveal() {
			t.Error("the switcher at the bottom shows (or is missing)")
		}
		if w := inHeader(d, "AdwWindowTitle"); w != nil {
			t.Error("the narrow title is in the header")
		}
	})
}
