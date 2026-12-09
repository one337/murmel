package connection

import (
	"errors"
	"sync"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/secrets"
)

// passwordProblem returns what to tell the user after saving a password
// (or, with removing, removing one) failed with err; "" when there is
// nothing to tell: it worked, or there is no keyring, which the dialogs
// already say.
func passwordProblem(err error, removing bool) string {
	if err == nil || errors.Is(err, secrets.ErrNoKeyring) {
		return ""
	}
	var fileErr *secrets.FileError
	if errors.As(err, &fileErr) {
		if removing {
			// TRANSLATORS: One-line notification; keep it under about 40 characters.
			return i18n.Tr("Password not deleted: file error")
		}
		// TRANSLATORS: One-line notification; keep it under about 40 characters.
		return i18n.Tr("Password not saved: file error")
	}
	switch secrets.KindOf(err) {
	case secrets.Refused:
		if removing {
			// TRANSLATORS: One-line notification; keep it under about 40 characters.
			return i18n.Tr("Password not deleted: keyring locked")
		}
		// TRANSLATORS: One-line notification; keep it under about 40 characters.
		return i18n.Tr("Password not saved: keyring locked")
	case secrets.Gone:
		if removing {
			// TRANSLATORS: One-line notification; keep it under about 40 characters.
			return i18n.Tr("Password not deleted: no keyring")
		}
		// TRANSLATORS: One-line notification; keep it under about 40 characters.
		return i18n.Tr("Password not saved: no keyring")
	}
	if removing {
		// TRANSLATORS: One-line notification; keep it under about 40 characters.
		return i18n.Tr("Password not deleted: keyring error")
	}
	// TRANSLATORS: One-line notification; keep it under about 40 characters.
	return i18n.Tr("Password not saved: keyring error")
}

// unreadableTitle names in the password field why looking up the saved
// password failed with err; "" when there is nothing to say: it worked, or
// there is no keyring. A locked keyring, a cancelled unlock prompt and a
// password file that cannot be read leave the password unread; any other
// keyring failure is named as an error of the keyring.
func unreadableTitle(err error) string {
	if err == nil || errors.Is(err, secrets.ErrNoKeyring) {
		return ""
	}
	var fileErr *secrets.FileError
	if errors.As(err, &fileErr) || secrets.KindOf(err) == secrets.Refused {
		return i18n.Tr("Couldn't read password")
	}
	return i18n.Tr("Keyring error")
}

// announce asks screen readers to say msg. Without an accessibility bus
// GTK falls back to a context that cannot announce and crashes when asked
// to (GTK 4.24), so it is only asked where a screen reader can listen.
func announce(w announcer, msg string) {
	ctx := w.AtContext()
	if ctx == nil || coreglib.BaseObject(ctx).Type().Name() == "GtkTestATContext" {
		return
	}
	w.Announce(msg, gtk.AccessibleAnnouncementPriorityMedium)
}

// announcer is a widget screen readers can be told something about.
type announcer interface {
	AtContext() gtk.ATContexter
	Announce(message string, priority gtk.AccessibleAnnouncementPriority)
}

// noticeLeftPasswords says once per start, as soon as it is known, that
// passwords are still in the unencrypted file although there is a keyring.
func (c *Controller) noticeLeftPasswords() {
	var once sync.Once
	check := func() {
		if c.passwords.State() == secrets.InKeyring && c.passwords.File().Exists {
			once.Do(func() {
				c.appBus.Emit(bus.PasswordProblem{Text: i18n.Tr("Unencrypted passwords found"), Preferences: true})
			})
		}
	}
	bus.SubscribeCtx(c.appCtx, c.appBus, func(bus.PasswordStorageChanged) { check() })
	check()
}
