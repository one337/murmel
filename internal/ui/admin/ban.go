package admin

import (
	"fmt"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/closeguard"
)

// ShowBan presents a confirmation dialog for banning a user. On confirmation
// it emits bus.UserBanRequested. Called on the main loop.
func ShowBan(parent gtk.Widgetter, b *bus.Bus, user bus.UserRef, name string) {
	reasonEntry := adw.NewEntryRow()
	reasonEntry.SetTitle(i18n.Tr("Reason (optional)"))

	list := gtk.NewListBox()
	list.SetSelectionMode(gtk.SelectionNone)
	list.AddCSSClass("boxed-list")
	list.Append(reasonEntry)

	alert := adw.NewAlertDialog(
		fmt.Sprintf(i18n.Tr("Ban %s?"), name),
		i18n.Tr("The user will be permanently banned from the server."),
	)
	alert.SetExtraChild(list)
	alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	// TRANSLATORS: Button: ban the user from the server.
	alert.AddResponse("ban", i18n.Tr("_Ban"))
	alert.SetResponseAppearance("ban", adw.ResponseDestructive)
	alert.SetDefaultResponse("cancel")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(response string) {
		if response == "ban" {
			b.Emit(bus.UserBanRequested{UserRef: user, Reason: reasonEntry.Text()})
		}
	})
	closeguard.CloseWithout(alert, b, user, closeguard.Texts{
		// TRANSLATORS: One-line notification; keep it under about 40 characters.
		Ended: i18n.Tr("Not banned: connection ended"),
		// TRANSLATORS: One-line notification; keep it under about 40 characters.
		Gone: i18n.Tr("Not banned: user has left"),
	})
	alert.Present(parent)
}
