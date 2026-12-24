package admin

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/i18n"
)

// saveQuestion is the question before a dialog closes with changes that are
// not saved; body says which. It answers "save", "discard" or "cancel".
func saveQuestion(body string, canSave bool) *adw.AlertDialog {
	q := adw.NewAlertDialog(i18n.Tr("Save Changes?"), body)
	// TRANSLATORS: Button of the question before closing a dialog with unsaved changes: back to the dialog, nothing lost. The underscore marks the access key; the three buttons need different keys.
	q.AddResponse("cancel", i18n.Tr("_Continue Editing"))
	// TRANSLATORS: Button of the question before closing a dialog with unsaved changes: close without saving. The underscore marks the access key; the three buttons need different keys.
	q.AddResponse("discard", i18n.Tr("_Discard"))
	// TRANSLATORS: Button of the question before closing a dialog with unsaved changes: save and close. The underscore marks the access key; the three buttons need different keys.
	q.AddResponse("save", i18n.Tr("_Save"))
	q.SetResponseAppearance("discard", adw.ResponseDestructive)
	q.SetResponseAppearance("save", adw.ResponseSuggested)
	q.SetResponseEnabled("save", canSave)
	q.SetDefaultResponse("cancel")
	q.SetCloseResponse("cancel")
	return q
}
