package connection

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// dialogPage is a page of a dialog: a header bar over groups of rows. The
// page's further bars go to its view.
type dialogPage struct {
	*adw.NavigationPage
	view   *adw.ToolbarView
	scroll *gtk.ScrolledWindow
}

// newDialogPage builds a page with start (or nothing) at the start of its header bar
// and groups below each other, which scroll when the screen is too small.
func newDialogPage(title string, start gtk.Widgetter, groups ...gtk.Widgetter) dialogPage {
	box := gtk.NewBox(gtk.OrientationVertical, 18)
	box.SetMarginTop(12)
	box.SetMarginBottom(18)
	box.SetMarginStart(18)
	box.SetMarginEnd(18)
	for _, g := range groups {
		box.Append(g)
	}
	scroll := gtk.NewScrolledWindow()
	scroll.SetChild(box)
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)

	hdr := adw.NewHeaderBar()
	hdr.SetShowStartTitleButtons(false)
	hdr.SetShowEndTitleButtons(false)
	if start != nil {
		hdr.PackStart(start)
	}
	view := adw.NewToolbarView()
	view.AddTopBar(hdr)
	view.SetContent(scroll)
	return dialogPage{NavigationPage: adw.NewNavigationPage(view, title), view: view, scroll: scroll}
}

// newCloseButton closes the dialog; it stands where the back button stands
// on a page one can go back from.
func newCloseButton(dialog weakref.Ref[*adw.Dialog]) *gtk.Button {
	b := gtk.NewButtonFromIconName("window-close-symbolic")
	b.SetTooltipText(i18n.Tr("Close"))
	b.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Close"))})
	b.ConnectClicked(func() { dialog.Do(func(d *adw.Dialog) { d.Close() }) })
	return b
}
