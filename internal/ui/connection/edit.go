package connection

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/secrets"
)

// formEntry is the saved connection the form describes; ok is false while
// no address or username is typed.
func (f *connectForm) formEntry() (e settings.ServerEntry, ok bool) {
	h, user := strings.TrimSpace(f.host.Text()), f.username()
	if h == "" || user == "" {
		return e, false
	}
	p := f.formPort()
	return settings.ServerEntry{
		Name:       savedName(user, h, p),
		Host:       h,
		Port:       p,
		Username:   user,
		IdentityID: f.identityID(),
		Label:      strings.TrimSpace(f.label.Text()),
	}, true
}

// identityID is the chosen certificate, "" for none.
func (f *connectForm) identityID() string {
	if sel := int(f.identityRow.Selected()); sel > 0 && sel-1 < len(f.idList) {
		return f.idList[sel-1].ID
	}
	return ""
}

// pwAction is what storing an edit does with the password.
type pwAction int

const (
	pwKeep   pwAction = iota // leave it (or it is stored once the server accepts it)
	pwSet                    // store value under the new account
	pwRemove                 // remove it from the new account
	pwMove                   // carry the stored one over to the new account
)

// edit is a change to the saved connections: e goes in the place of the
// entry for old (hasOld false: at the end), with its passwords and avatar.
type edit struct {
	old    secrets.Key
	hasOld bool
	e      settings.ServerEntry

	pw      pwAction
	pwValue string

	// avatar is the avatar to store for e when setAvatar is true; without
	// it a changed account carries its avatar over.
	avatar    []byte
	setAvatar bool
}

func (d *edit) moved() bool { return d.hasOld && d.old != accountOf(d.e) }

// apply computes the saved list with the edit; ok is false when its
// account belongs to another saved entry or the edited entry is gone.
func (d *edit) apply(list []settings.ServerEntry) ([]settings.ServerEntry, bool) {
	if d.hasOld {
		return replaceServer(list, d.old, d.e)
	}
	if serverIndex(list, d.e.Host, d.e.Port, d.e.Username) >= 0 {
		return list, false
	}
	return append(list, withRegisteredName(list, d.e)), true
}

// storeEdit stores d: first the password and avatar under the new account,
// then the list, then it removes them from the old account. If writing the
// new ones fails, everything stays as it was and report gets the problem,
// with retry set when the keyring refused (it stores d again). done (main
// loop) learns whether the edit was stored. Main loop only.
func (c *Controller) storeEdit(d edit, report func(text string, retry func()), done func(ok bool)) {
	if _, ok := d.apply(c.settings.Servers()); !ok {
		done(false)
		return
	}
	newKey := accountOf(d.e)
	avatars := c.avatarStore()
	newAvatar := avatarpick.AccountKey(newKey.Host, newKey.Port, newKey.Username)
	oldAvatar := avatarpick.AccountKey(d.old.Host, d.old.Port, d.old.Username)
	writeAvatar := d.setAvatar || d.moved()
	before := avatars.Load(newAvatar)
	if writeAvatar {
		data := d.avatar
		if !d.setAvatar {
			data = avatars.Load(oldAvatar)
		}
		if err := avatars.Save(newAvatar, data); err != nil {
			slog.Info("avatar not saved", "err", err)
			// TRANSLATORS: One-line notification; keep it under about 40 characters.
			report(i18n.Tr("Avatar not saved"), nil)
			done(false)
			return
		}
	}
	undoAvatar := func() {
		if writeAvatar {
			if err := avatars.Save(newAvatar, before); err != nil {
				slog.Info("avatar not restored", "err", err)
			}
		}
	}
	go func() {
		err := c.writePassword(d, newKey)
		glib.IdleAdd(func() bool {
			if err != nil {
				slog.Info("keyring: edit not saved", "err", err)
				undoAvatar()
				text := passwordProblem(err, false)
				if text == "" {
					// TRANSLATORS: One-line notification; keep it under about 40 characters.
					text = i18n.Tr("Password not saved: keyring error")
				}
				var retry func()
				if saveRetryable(err) {
					retry = func() { c.storeEdit(d, report, done) }
				}
				report(text, retry)
				done(false)
				return false
			}
			list, ok := d.apply(c.settings.Servers())
			if !ok {
				undoAvatar()
				done(false)
				return false
			}
			c.setServers(list)
			if d.moved() {
				if err := avatars.Save(oldAvatar, nil); err != nil {
					slog.Info("avatar not removed", "err", err)
				}
				old := d.old
				c.remove(func() {
					if err := c.deletePasswords(old); err != nil {
						slog.Info("keyring: old password not removed", "err", err)
					}
				})
			}
			done(true)
			return false
		})
	}()
}

// writePassword writes the password of d under the new account (off the
// main loop: the keyring may take its time). Without a keyring there is no
// password to write.
//
// The channel passwords come first: should the server password then fail,
// they are taken back, and a stored server password has not changed.
//
// A changed account needs an unlocked keyring, whatever else changes: its
// passwords could not go along otherwise.
func (c *Controller) writePassword(d edit, newKey secrets.Key) error {
	if d.moved() {
		if err := c.passwords.Unlock(); err != nil {
			return err
		}
	}
	undo, err := c.moveChannels(d, newKey)
	if err == nil {
		if err = c.writePasswordTo(d, newKey); err != nil {
			undo()
		}
	}
	if errors.Is(err, secrets.ErrNoKeyring) {
		return nil
	}
	return err
}

// moveChannels adds the channel passwords of the edited account to those of
// a changed one; undo puts back what that had.
func (c *Controller) moveChannels(d edit, newKey secrets.Key) (undo func(), err error) {
	undo = func() {}
	if !d.moved() {
		return undo, nil
	}
	list, err := c.passwords.Channels(d.old)
	if err != nil || len(list) == 0 {
		return undo, err
	}
	before, err := c.passwords.Channels(newKey)
	if err != nil {
		return undo, err
	}
	if err := c.passwords.SaveChannels(newKey, secrets.MergeChannels(before, list)); err != nil {
		return undo, err
	}
	return func() {
		if err := c.passwords.SaveChannels(newKey, before); err != nil {
			slog.Info("keyring: channel passwords not taken back", "err", err)
		}
	}, nil
}

func (c *Controller) writePasswordTo(d edit, newKey secrets.Key) error {
	switch d.pw {
	case pwSet:
		return c.passwords.Save(newKey, d.pwValue)
	case pwRemove:
		return c.passwords.Delete(newKey)
	case pwMove:
		if !d.moved() {
			return nil
		}
		pw, err := c.passwords.Lookup(d.old)
		if err != nil || pw == "" {
			return err
		}
		return c.passwords.Save(newKey, pw)
	}
	return nil
}
