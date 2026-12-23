package connection

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// dialogPage is a page of a dialog: a header bar over groups of rows. The
// page's further bars go to its view.
type dialogPage struct {
	*adw.NavigationPage
	header *adw.HeaderBar
	view   *adw.ToolbarView
	scroll *gtk.ScrolledWindow
}

// newDialogPage builds a page with groups below each other, which scroll when
// the screen is too small. Its header bar has the system's close button and,
// on a page one can go back from, the back button.
func newDialogPage(title string, groups ...gtk.Widgetter) dialogPage {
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

	header := adw.NewHeaderBar()
	view := adw.NewToolbarView()
	view.AddTopBar(header)
	view.SetContent(scroll)
	return dialogPage{NavigationPage: adw.NewNavigationPage(view, title), header: header, view: view, scroll: scroll}
}
