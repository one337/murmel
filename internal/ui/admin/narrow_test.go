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
	_, d := editorOn(t, width, PageGeneral)
	return d
}

// editorOn opens the channel editor on page in a window of the given
// width.
func editorOn(t *testing.T, width int, page string) (*channelEditor, *adw.Dialog) {
	t.Helper()
	b := bus.New(nil)
	t.Cleanup(b.Close)
	info := bus.ChannelInfo{ID: 5, Name: "Lobby", Description: "<b>Welcome</b>", Serial: 5}
	b.Emit(bus.ChannelAdded{Channel: info})
	waitFor(t, "the channel", func() bool { return info.Ref().Known(b.State()) })
	var win *adw.Window
	var e *channelEditor
	var d *adw.Dialog
	onMain(func() {
		win = adw.NewWindow()
		// The test display may be smaller than the window: the size
		// request holds the window at this width all the same.
		win.SetSizeRequest(width, 700)
		win.Present()
		e, d = newChannelEditor(b, info, page)
		d.Present(win)
	})
	t.Cleanup(func() {
		onMain(func() {
			if d.Parent() != nil {
				d.ForceClose()
			}
			win.Destroy()
		})
	})
	return e, d
}

// headerButtons returns the buttons in d's header bar that are on screen.
func headerButtons(d *adw.Dialog) []*gtk.Button {
	var found []*gtk.Button
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if b, ok := coreglib.BaseObject(c).Cast().(*gtk.Button); ok && b.Mapped() {
				found = append(found, b)
			}
			walk(c)
		}
	}
	if hdr := findType(d, "AdwHeaderBar"); hdr != nil {
		walk(hdr)
	}
	return found
}

// waitFor waits until cond (run on the main loop) holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ok bool
		onMain(func() { ok = cond() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 5 s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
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

// In the narrowest window nothing of the channel editor is cut: its
// content is no wider than the dialog, Save lies inside it, Cancel is an
// icon named Cancel that closes the dialog, and the description page
// shows editor and preview one at a time with a switcher.
func TestGTKChannelEditorNarrowFits(t *testing.T) {
	needGTK(t)
	e, d := editorOn(t, 360, PageDescription)
	waitLabels(t, "AdwInlineViewSwitcher", func() gtk.Widgetter { return findType(d, "AdwInlineViewSwitcher") },
		[]string{i18n.Tr("Edit"), i18n.Tr("Preview")})
	var cancel *gtk.Button
	onMain(func() {
		width := d.Width()
		if tv := findType(d, "AdwToolbarView"); tv != nil {
			if min, _, _, _ := gtk.BaseWidget(tv).Measure(gtk.OrientationHorizontal, -1); min > width {
				t.Errorf("content needs %d px, the dialog is %d px", min, width)
			}
		}
		save := false
		for _, b := range headerButtons(d) {
			bounds, ok := b.ComputeBounds(d)
			if !ok || bounds.X() < 0 || int(bounds.X()+bounds.Width()) > width {
				t.Errorf("header button %q %q not inside the dialog (%v, width %d)", b.Label(), b.IconName(), bounds, width)
			}
			switch {
			case b.Label() == i18n.Tr("Cancel"):
				t.Error("Cancel shows as text")
			case b.Label() == i18n.Tr("Save"):
				save = true
			case b.IconName() == "window-close-symbolic":
				cancel = b
			}
		}
		if !save {
			t.Error("no Save button on screen")
		}
		// Breakpoints need a minimum size; it must fit the narrowest window.
		if w, h := d.SizeRequest(); w <= 0 || h <= 0 || w > 360 {
			t.Errorf("dialog minimum size %d × %d, want one set and at most 360 px wide", w, h)
		}
		if e.desc == nil || e.desc.layout.LayoutName() != "narrow" {
			t.Error("the description page is not in its narrow layout")
		}
	})
	if cancel == nil {
		t.Fatal("no Cancel icon on screen")
	}
	onMain(func() {
		if cancel.TooltipText() != i18n.Tr("Cancel") || !gtk.TestAccessibleHasProperty(cancel, gtk.AccessiblePropertyLabel) {
			t.Errorf("Cancel icon: tooltip %q, accessible label set %v", cancel.TooltipText(),
				gtk.TestAccessibleHasProperty(cancel, gtk.AccessiblePropertyLabel))
		}
		cancel.Emit("clicked")
	})
	waitFor(t, "dialog closed by the Cancel icon", func() bool { return d.Parent() == nil })
}

// Wide, Cancel is text and the description page shows editor and
// preview side by side.
func TestGTKChannelEditorWideDescription(t *testing.T) {
	needGTK(t)
	e, d := editorOn(t, 1000, PageDescription)
	waitFor(t, "wide description page", func() bool {
		return e.desc != nil && e.desc.layout.LayoutName() == "wide" && findType(d, "AdwInlineViewSwitcher") == nil &&
			e.desc.ed.View().Mapped() && len(headerButtons(d)) > 0
	})
	onMain(func() {
		text, icon := false, false
		for _, b := range headerButtons(d) {
			text = text || b.Label() == i18n.Tr("Cancel")
			icon = icon || b.IconName() == "window-close-symbolic"
		}
		if !text || icon {
			t.Errorf("Cancel as text %v, as icon %v; want text only", text, icon)
		}
		if !e.desc.ed.View().Mapped() || !e.desc.preview.Mapped() {
			t.Errorf("editor shown %v, preview shown %v; want both", e.desc.ed.View().Mapped(), e.desc.preview.Mapped())
		}
	})
}
