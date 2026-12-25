package richtext

import (
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/rowmenu"
	"github.com/one337/murmel/internal/ui/weakref"
)

// menuInset is how far from the table's corner its menu opens for the
// keyboard, in pixels.
const menuInset = 12

// copyable adds Copy Table to the context menus of the texts in a table,
// and a menu with it to the rest of the table.
func (b *builder) copyable(table *gtk.ScrolledWindow, texts []Selectable, t *Table) {
	ref := weakref.New(table)
	copyIt := gio.NewSimpleAction("copy", nil)
	clean := b.opt.CopyTable
	copyIt.ConnectActivate(func(*glib.Variant) {
		ref.Do(func(w *gtk.ScrolledWindow) { w.Clipboard().SetContent(tableContent(clean(t.html), t.html)) })
	})
	group := gio.NewSimpleActionGroup()
	group.AddAction(copyIt)
	table.InsertActionGroup("table", group)

	section := gio.NewMenu()
	section.Append(i18n.Tr("Copy Table"), "table.copy")
	menu := gio.NewMenu()
	menu.AppendSection("", section)
	for _, l := range texts {
		switch l := l.(type) {
		case *gtk.Label:
			l.SetExtraMenu(menu)
		case *listText:
			l.table = section
			l.setMenu()
		}
	}
	popup := func(x, y float64) {
		ref.Do(func(w *gtk.ScrolledWindow) {
			pop := gtk.NewPopoverMenuFromModel(menu)
			pop.SetHasArrow(false)
			pop.SetHAlign(gtk.AlignStart)
			rowmenu.PopupAt(w, pop, gdk.NewRectangle(int(x), int(y), 1, 1))
		})
	}
	rowmenu.Attach(table, popup)
	// With the focus on the table; a text in it opens its own menu.
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if !rowmenu.IsMenuKey(keyval, state) {
			return false
		}
		popup(menuInset, menuInset)
		return true
	})
	table.AddController(keys)
}

// tableContent offers a table as HTML, for spreadsheets and the like, and
// the one in source as text.
func tableContent(html, source string) *gdk.ContentProvider {
	text := gdk.NewContentProviderForValue(coreglib.NewValue(strings.Trim(PlainText(source), "\n")))
	if html == "" {
		return text
	}
	// Without this some programs take it for another character set; web
	// browsers add it too.
	const charset = `<meta http-equiv="content-type" content="text/html; charset=utf-8">`
	return gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		gdk.NewContentProviderForBytes("text/html", glib.NewBytes([]byte(charset+html))), text})
}
