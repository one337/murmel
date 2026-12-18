package gfileio

import (
	"context"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/imageformat"
)

// ChooseFolder asks for a folder in a dialog over owner's window and calls
// done with its path: "" when the user cancels or the folder has no path on
// this computer.
func ChooseFolder(owner gtk.Widgetter, title string, done func(path string)) {
	fd := gtk.NewFileDialog()
	fd.SetTitle(title)
	fd.SetModal(true)
	fd.SelectFolder(context.Background(), WindowOf(owner), func(res gio.AsyncResulter) {
		folder, err := fd.SelectFolderFinish(res)
		if err != nil || folder == nil {
			done("")
			return
		}
		done(folder.Path())
	})
}

// OpenImage asks for an image file (in a format Murmel opens here) in a dialog over owner's window and
// passes the chosen file to done; done is not called when the user
// cancels.
func OpenImage(owner gtk.Widgetter, title string, done func(*gio.File)) {
	filter := imageFilter()
	filters := gio.NewListStore(gtk.GTypeFileFilter)
	filters.Append(filter.Object)
	fd := gtk.NewFileDialog()
	fd.SetTitle(title)
	fd.SetModal(true)
	fd.SetFilters(filters)
	fd.SetDefaultFilter(filter)
	fd.Open(context.Background(), WindowOf(owner), func(res gio.AsyncResulter) {
		file, err := fd.OpenFinish(res)
		if err != nil || file == nil {
			return
		}
		done(file)
	})
}

// imageFilter shows the image files Murmel opens here.
func imageFilter() *gtk.FileFilter {
	filter := gtk.NewFileFilter()
	filter.SetName(i18n.Tr("Images"))
	for _, mime := range imageformat.MIMETypes() {
		filter.AddMIMEType(mime)
	}
	return filter
}
