package connection

import (
	"log/slog"
	"slices"
	"time"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/secrets"
)

// forgotten is a saved connection forgotten in the Server Manager while
// its toast offers Undo: the entry is out of the setting at once, its
// password and avatar stay until the toast goes or Murmel ends.
type forgotten struct {
	entry settings.ServerEntry
	index int  // its place in the setting
	done  bool // undone or finished
}

// forgetLater takes e out of the saved connections and keeps its password
// and avatar until undoForget or finishForgetting.
func (c *Controller) forgetLater(e settings.ServerEntry) *forgotten {
	stored := c.settings.Servers()
	f := &forgotten{entry: e, index: serverIndex(stored, e.Host, e.Port, e.Username)}
	c.setServers(removeServer(stored, e.Host, e.Port, e.Username))
	c.forgetting = append(c.forgetting, f)
	return f
}

// undoForget puts f's entry back at its place; false when that is no
// longer possible (finished, or the account was saved again meanwhile).
func (c *Controller) undoForget(f *forgotten) bool {
	if f.done {
		return false
	}
	c.settle(f)
	stored := c.settings.Servers()
	if serverIndex(stored, f.entry.Host, f.entry.Port, f.entry.Username) >= 0 {
		return false
	}
	c.setServers(insertServer(stored, f.index, f.entry))
	return true
}

// finishForgetting removes f's password and avatar, unless the account
// was saved again meanwhile; report gets the text of a problem with the
// password store, and what tries again if that may help.
func (c *Controller) finishForgetting(f *forgotten, report func(text string, retry func())) {
	if f.done {
		return
	}
	c.settle(f)
	c.finishRemoving(f, report)
}

// finishRemoving is finishForgetting for f already settled; main loop only.
func (c *Controller) finishRemoving(f *forgotten, report func(text string, retry func())) {
	if !c.dropAvatar(f) {
		return
	}
	key := accountOf(f.entry)
	c.remove(func() {
		err := c.deletePasswords(key)
		text := passwordProblem(err, true)
		if text == "" {
			return
		}
		slog.Info("keyring delete failed", "err", err)
		var retry func()
		if removeRetryable(err) {
			retry = func() { c.finishRemoving(f, report) }
		}
		report(text, retry)
	})
}

// remove runs a removal of passwords, or another change to those saved, off
// the main loop; Murmel waits for it before it ends (FinishForgetting).
func (c *Controller) remove(removal func()) {
	c.removals.Add(1)
	go func() {
		defer c.removals.Done()
		removal()
	}()
}

// finishWait is how long the end of Murmel waits for passwords still being
// removed: long enough for a slow store or to answer an unlock prompt, but
// Murmel ends when it does not answer.
var finishWait = 30 * time.Second

// FinishForgetting removes the passwords and avatars still waiting for
// the end of an Undo toast, and waits for the removals still running, at
// most finishWait; for the end of Murmel, after the main loop.
func (c *Controller) FinishForgetting() {
	for _, f := range slices.Clone(c.forgetting) {
		c.settle(f)
		if !c.dropAvatar(f) {
			continue
		}
		key := accountOf(f.entry)
		c.remove(func() {
			if err := c.deletePasswords(key); passwordProblem(err, true) != "" {
				slog.Info("keyring delete failed", "err", err)
			}
		})
	}
	done := make(chan struct{})
	go func() {
		c.removals.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(finishWait):
		slog.Warn("passwords: Murmel ends while some are still being removed")
	}
}

// deletePasswords removes everything kept for the account key: its server
// password and its channel passwords. Both are tried, unless the keyring
// stays locked; the first problem is returned. Not on the main loop.
func (c *Controller) deletePasswords(key secrets.Key) error {
	if err := c.passwords.Unlock(); err != nil {
		return err
	}
	err := c.passwords.Delete(key)
	if cerr := c.passwords.SaveChannels(key, nil); err == nil {
		err = cerr
	}
	return err
}

// settle marks f done and drops it from the waiting ones.
func (c *Controller) settle(f *forgotten) {
	f.done = true
	c.forgetting = slices.DeleteFunc(c.forgetting, func(g *forgotten) bool { return g == f })
}

// dropAvatar removes f's avatar; false (and nothing removed) when the
// account is saved again.
func (c *Controller) dropAvatar(f *forgotten) bool {
	e := f.entry
	if serverIndex(c.settings.Servers(), e.Host, e.Port, e.Username) >= 0 {
		return false
	}
	if err := c.avatarStore().Save(avatarpick.AccountKey(e.Host, e.Port, e.Username), nil); err != nil {
		slog.Info("avatar not removed", "err", err)
	}
	return true
}
