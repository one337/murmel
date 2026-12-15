package connection

import (
	"fmt"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/searchprovider"
)

// SearchShown is the connection the user interface shows, for the GNOME
// Shell search (ok false: none). Main loop only.
func (c *Controller) SearchShown() (searchprovider.Shown, bool) {
	host, port, user, ok := c.shownConnection()
	if !ok {
		return searchprovider.Shown{}, false
	}
	return searchprovider.Shown{Host: host, Port: port, Username: user, Name: c.shownName(host, port, user)}, true
}

// ConnectFromSearch connects to the saved connection e, chosen in the GNOME
// Shell search. The connection already shown stays as it is. While
// connected to another server it asks first: Enter in the overview chooses
// the first result, which must not end a conversation unasked.
func (c *Controller) ConnectFromSearch(e settings.ServerEntry) {
	host, port, user, ok := c.shownConnection()
	switch {
	case !ok:
		c.connectSaved(e)
	case sameAccount(e, host, port, user):
	default:
		c.confirmSwitch(e, c.shownName(host, port, user))
	}
}

// confirmSwitch asks whether to leave the server called shown for the
// saved connection e. A newer question replaces an open one.
func (c *Controller) confirmSwitch(e settings.ServerEntry, shown string) {
	if c.switchAlert != nil {
		c.switchAlert.ForceClose()
	}
	target, _ := rowTitles(e)
	alert := adw.NewAlertDialog(i18n.Tr("Switch Server?"),
		// TRANSLATORS: The first %s is the server chosen in the GNOME search,
		// the second the server Murmel is connected to.
		fmt.Sprintf(i18n.Tr("Connecting to “%s” ends the connection to “%s”."), target, shown))
	alert.AddResponse("cancel", i18n.Tr("Cancel"))
	alert.AddResponse("switch", i18n.Tr("Switch"))
	alert.SetResponseAppearance("switch", adw.ResponseDestructive)
	alert.SetDefaultResponse("cancel")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(response string) {
		if c.switchAlert == alert {
			c.switchAlert = nil
		}
		if response == "switch" {
			c.connectSaved(e)
		}
	})
	c.switchAlert = alert
	alert.Present(c.win)
}
