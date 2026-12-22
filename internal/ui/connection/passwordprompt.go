package connection

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// passwordPrompt is a dialog that asks for a password. Its group holds the
// field; a prompt adds its further rows there.
type passwordPrompt struct {
	alert *adw.AlertDialog
	group *adw.PreferencesGroup
	entry *adw.PasswordEntryRow
}

// response is a button of a dialog: what it answers, and its label.
type response struct{ id, label string }

// newPasswordPrompt builds a prompt with a Cancel button and the button
// accept, which needs a password; Enter presses it. The buttons in between
// are ways on without a password: Enter presses the first of them while
// the field is empty.
func newPasswordPrompt(heading, body string, accept response, between ...response) *passwordPrompt {
	p := &passwordPrompt{
		alert: adw.NewAlertDialog(heading, body),
		group: adw.NewPreferencesGroup(),
		entry: adw.NewPasswordEntryRow(),
	}
	p.entry.SetTitle(i18n.Tr("Password"))
	p.entry.SetActivatesDefault(true)
	p.group.Add(p.entry)

	p.alert.SetExtraChild(p.group)
	p.alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	for _, r := range between {
		p.alert.AddResponse(r.id, r.label)
	}
	p.alert.AddResponse(accept.id, accept.label)
	p.alert.SetResponseAppearance(accept.id, adw.ResponseSuggested)
	p.alert.SetCloseResponse("cancel")

	whenEmpty := accept.id
	if len(between) > 0 {
		whenEmpty = between[0].id
	}
	p.alert.SetResponseEnabled(accept.id, false)
	p.alert.SetDefaultResponse(whenEmpty)
	entryRef, alertRef := weakref.New(p.entry), weakref.New(p.alert)
	p.entry.ConnectChanged(func() {
		entry, ok1 := entryRef.Get()
		alert, ok2 := alertRef.Get()
		if !ok1 || !ok2 {
			return
		}
		filled := entry.Text() != ""
		alert.SetResponseEnabled(accept.id, filled)
		if filled {
			alert.SetDefaultResponse(accept.id)
		} else {
			alert.SetDefaultResponse(whenEmpty)
		}
	})
	return p
}
