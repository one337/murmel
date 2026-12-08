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
// When the form's address and username belong to another saved
// connection, it says that Save is not possible (in both widths with the
// explanation, the buttons on a line of their own).
type editBar struct {
	box     *gtk.ListBox
	row     *adw.ActionRow
	icon    *gtk.Image
	buttons *gtk.Box // New and Save: a suffix of row, or alone in btnRow
	btnRow  *gtk.ListBoxRow
	newBtn  *gtk.Button
	saveBtn *gtk.Button

	editing  bool
	name     string // of the connection being edited
	conflict bool
	narrow   bool
	stacked  bool // buttons in btnRow
}

func newEditBar() *editBar {
	b := &editBar{row: adw.NewActionRow(), box: gtk.NewListBox()}
	b.row.SetUseMarkup(false) // the name is the user's text
	b.icon = gtk.NewImageFromIconName("list-add-symbolic")
	b.row.AddPrefix(b.icon)
	b.newBtn = gtk.NewButtonWithLabel(i18n.Tr("New"))
	b.newBtn.SetVAlign(gtk.AlignCenter)
	b.saveBtn = gtk.NewButtonWithLabel(i18n.Tr("Save"))
	b.saveBtn.SetVAlign(gtk.AlignCenter)
	b.buttons = gtk.NewBox(gtk.OrientationHorizontal, 6)
	b.buttons.Append(b.newBtn)
	b.buttons.Append(b.saveBtn)
	b.row.AddSuffix(b.buttons)
	b.btnRow = gtk.NewListBoxRow()
	b.btnRow.SetActivatable(false)
	b.btnRow.SetSelectable(false)
	b.btnRow.SetVisible(false)
	b.box.SetSelectionMode(gtk.SelectionNone)
	b.box.AddCSSClass("boxed-list")
	b.box.AddCSSClass("edit-bar")
	b.box.Append(b.row)
	b.box.Append(b.btnRow)
	b.box.SetMarginStart(18)
	b.box.SetMarginEnd(18)
	b.box.SetMarginTop(6)
	b.box.SetMarginBottom(6)
	b.render()
	return b
}

// showEditing says that the form edits the saved connection called name.
func (b *editBar) showEditing(name string) {
	b.editing, b.name = true, name
	b.render()
}

// showNew says that the form holds a new connection.
func (b *editBar) showNew() {
	b.editing, b.name = false, ""
	b.render()
}

// setConflict says whether Save is not possible because the form's
// address and username belong to another saved connection.
func (b *editBar) setConflict(on bool) {
	b.conflict = on
	b.render()
}

// setNarrow switches between one line (narrow) and the explanation as a
// subtitle (wide).
func (b *editBar) setNarrow(narrow bool) {
	b.narrow = narrow
	b.render()
}

func (b *editBar) render() {
	var title, explain, icon string
	switch {
	case b.conflict && b.editing:
		title, explain = i18n.Tr("Can’t save"), i18n.Tr("You can connect, but your changes won’t be saved.")
	case b.conflict:
		title, explain = i18n.Tr("Can’t save"), i18n.Tr("You can connect, but the connection won’t be saved.")
	case b.editing:
		// TRANSLATORS: %s is the name of the saved connection being edited.
		title, explain = fmt.Sprintf(i18n.Tr("Editing “%s”"), b.name), i18n.Tr("Save and Connect apply your changes")
	default:
		title, explain = i18n.Tr("New connection"), i18n.Tr("Save adds it to your saved connections")
	}
	switch {
	case b.conflict:
		icon = "dialog-warning-symbolic"
		b.icon.AddCSSClass("warning")
	case b.editing:
		icon = "document-edit-symbolic"
		b.icon.RemoveCSSClass("warning")
	default:
		icon = "list-add-symbolic"
		b.icon.RemoveCSSClass("warning")
	}
	// Narrow, an edited connection shows only its name (shortened like any
	// title); screen readers still hear the whole title.
	if b.narrow && b.editing && !b.conflict {
		b.row.SetTitle(b.name)
	} else {
		b.row.SetTitle(title)
	}
	b.icon.SetFromIconName(icon)
	// The row names itself by its title label, which narrow holds only the
	// name: name it by the whole title instead.
	b.row.ResetRelation(gtk.AccessibleRelationLabelledBy)
	b.row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(title), *coreglib.NewValue(explain)})
	if b.conflict {
		b.row.SetTitleLines(0)
		b.row.SetSubtitleLines(0)
		b.row.SetSubtitle(explain)
	} else {
		b.row.SetTitleLines(1)
		if b.narrow {
			b.row.SetSubtitle("")
		} else {
			b.row.SetSubtitle(explain)
		}
	}
	b.newBtn.SetVisible(b.editing)
	b.saveBtn.SetSensitive(!b.conflict)
	b.stack(b.conflict)
}

// stack puts the buttons on a line of their own (on) or at the end of the
// row.
func (b *editBar) stack(on bool) {
	if on == b.stacked {
		return
	}
	b.stacked = on
	if on {
		b.row.Remove(b.buttons)
		b.buttons.SetHAlign(gtk.AlignEnd)
		b.buttons.SetMarginTop(6)
		b.buttons.SetMarginBottom(8)
		b.buttons.SetMarginEnd(12)
		b.btnRow.SetChild(b.buttons)
		b.btnRow.SetVisible(true)
		return
	}
	b.btnRow.SetChild(nil)
	b.btnRow.SetVisible(false)
	b.buttons.SetHAlign(gtk.AlignFill)
	b.buttons.SetMarginTop(0)
	b.buttons.SetMarginBottom(0)
	b.buttons.SetMarginEnd(0)
	b.row.AddSuffix(b.buttons)
}
