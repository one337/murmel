package connection

import (
	"errors"
	"log/slog"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/secrets"
	"github.com/one337/murmel/internal/ui/weakref"
)

// resetChannels deletes the channel passwords kept for the account key if
// they are damaged, so that new ones can be kept. Those that can be read
// again meanwhile stay. Not on the main loop.
func (c *Controller) resetChannels(key secrets.Key) error {
	c.channelsMu.Lock()
	defer c.channelsMu.Unlock()
	if err := c.passwords.Unlock(); err != nil {
		return err
	}
	if _, err := c.passwords.Channels(key); secrets.KindOf(err) != secrets.Damaged {
		return err
	}
	return c.passwords.SaveChannels(key, nil)
}

// askReset asks whether to delete the damaged channel passwords of the
// account key, and does so. Then done runs on the main loop. A problem shows
// in toasts, or in the window when they are gone; when the keyring refused or
// the password file failed, it can be tried again.
func (c *Controller) askReset(parent gtk.Widgetter, toasts weakref.Ref[*adw.ToastOverlay], key secrets.Key, done func()) {
	alert := adw.NewAlertDialog(i18n.Tr("Reset Channel Passwords?"),
		i18n.Tr("The saved channel passwords of this connection will be deleted. They are damaged and can no longer be read. The server password stays."))
	alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	// TRANSLATORS: Button: delete the damaged channel passwords of a
	// connection.
	alert.AddResponse("reset", i18n.Tr("_Reset"))
	alert.SetResponseAppearance("reset", adw.ResponseDestructive)
	alert.SetDefaultResponse("cancel")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(answer string) {
		if answer == "reset" {
			c.reset(toasts, key, done)
		}
	})
	alert.Present(parent)
}

// reset is askReset without asking.
func (c *Controller) reset(toasts weakref.Ref[*adw.ToastOverlay], key secrets.Key, done func()) {
	c.remove(func() {
		err := c.resetChannels(key)
		glib.IdleAdd(func() bool {
			if err == nil {
				slog.Info("keyring: damaged channel passwords deleted")
				done()
				return false
			}
			slog.Info("keyring: damaged channel passwords not deleted", "err", err)
			text := passwordProblem(err, true)
			if text == "" { // the keyring is gone meanwhile
				text = i18n.Tr("Password not deleted: no keyring")
			}
			o, ok := toasts.Get()
			if !ok {
				c.appBus.Emit(bus.PasswordProblem{Text: text})
				return false
			}
			toast := adw.NewToast(text)
			var fileErr *secrets.FileError
			if saveRetryable(err) || errors.As(err, &fileErr) {
				ui.OfferRetry(toast, func() { c.reset(toasts, key, done) })
			}
			o.AddToast(toast)
			return false
		})
	})
}
