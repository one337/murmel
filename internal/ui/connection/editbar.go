package connection

import (
	"fmt"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

// editBar sits under the Server Manager's header bar, outside the
// scrolling form: it says which saved connection the form edits, or that
// it holds a new one, and carries New and Save. In a narrow dialog it
// keeps to one line; the explanation is then only told to screen readers.
type editBar struct {
	box     *gtk.ListBox
	row     *adw.ActionRow
	icon    *gtk.Image
	newBtn  *gtk.Button
	saveBtn *gtk.Button

	narrow  bool
	explain string
}

func newEditBar() *editBar {
	b := &editBar{row: adw.NewActionRow(), box: gtk.NewListBox()}
	b.row.SetUseMarkup(false) // the name is the user's text
	b.row.SetTitleLines(1)
	b.icon = gtk.NewImageFromIconName("list-add-symbolic")
	b.row.AddPrefix(b.icon)
	b.newBtn = gtk.NewButtonWithLabel(i18n.Tr("New"))
	b.newBtn.SetVAlign(gtk.AlignCenter)
	b.saveBtn = gtk.NewButtonWithLabel(i18n.Tr("Save"))
	b.saveBtn.SetVAlign(gtk.AlignCenter)
	b.row.AddSuffix(b.newBtn)
	b.row.AddSuffix(b.saveBtn)
	b.box.SetSelectionMode(gtk.SelectionNone)
	b.box.AddCSSClass("boxed-list")
	b.box.AddCSSClass("edit-bar")
	b.box.Append(b.row)
	b.box.SetMarginStart(18)
	b.box.SetMarginEnd(18)
	b.box.SetMarginTop(6)
	b.box.SetMarginBottom(6)
	b.showNew()
	return b
}

// showEditing says that the form edits the saved connection called name.
func (b *editBar) showEditing(name string) {
	// TRANSLATORS: %s is the name of the saved connection being edited.
	b.show(fmt.Sprintf(i18n.Tr("Editing “%s”"), name), i18n.Tr("Save and Connect apply your changes"), "document-edit-symbolic")
	b.newBtn.SetVisible(true)
}

// showNew says that the form holds a new connection.
func (b *editBar) showNew() {
	b.show(i18n.Tr("New connection"), i18n.Tr("Save adds it to your saved connections"), "list-add-symbolic")
	b.newBtn.SetVisible(false)
}

func (b *editBar) show(title, explain, icon string) {
	b.row.SetTitle(title)
	b.icon.SetFromIconName(icon)
	b.explain = explain
	b.row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(explain)})
	b.layout()
}

// setNarrow switches between one line (narrow) and the explanation as a
// subtitle (wide).
func (b *editBar) setNarrow(narrow bool) {
	b.narrow = narrow
	b.layout()
}

func (b *editBar) layout() {
	if b.narrow {
		b.row.SetSubtitle("")
		return
	}
	b.row.SetSubtitle(b.explain)
}
