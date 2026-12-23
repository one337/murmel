package connection

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/secrets"
)

// lockedB is a Server Manager editing B with the keyring locked, so that
// B's passwords could not be read.
func lockedB(t *testing.T) *managerFixture {
	t.Helper()
	x := savedChannels(t)
	x.m.lock(false)
	x.choose(t, editB)
	eventually(t, "the form says that the password is unread", func() (ok bool) {
		ok = x.notice() == "Keyring Locked"
		return ok
	})
	return x
}

// notice is the title of the form's notice about unread passwords ("": it
// does not show).
func (x *managerFixture) notice() (title string) {
	onMain(func() {
		if x.f.notice.row.IsVisible() {
			title = x.f.notice.title.Text()
		}
	})
	return title
}

// pressNotice presses the button of the form's notice.
func (x *managerFixture) pressNotice() { onMain(func() { x.f.notice.button.Activate() }) }

// keeps fails unless the account k has the server password and channel
// passwords given ("" and none: nothing at all).
func (x *managerFixture) keeps(t *testing.T, k secrets.Key, server string, channels ...string) {
	t.Helper()
	pw, ok := x.m.stored(k)
	if got := x.m.channelsOf(k); pw != server || ok != (server != "") || !slices.Equal(got, channels) {
		t.Errorf("%s has server password %q and channel passwords %q, want %q and %q", k.Username, pw, got, server, channels)
	}
}

func (x *managerFixture) dialogSays(t *testing.T, text string) {
	t.Helper()
	eventually(t, "the dialog says "+text, func() (ok bool) {
		onMain(func() { ok = hasLabel(x.dialog.Child(), text) })
		return ok
	})
}

// Renaming with a keyring that stays locked stores nothing and says why.
// Unlocked at the next try, both kinds of password go along; none is lost
// or left with the old account.
func TestGTKRenameWithLockedKeyring(t *testing.T) {
	needGTK(t)
	x := lockedB(t)
	onMain(func() { x.f.user.SetText("bea") })
	x.click(saveButton)
	x.dialogSays(t, passwordProblem(errRefused, false))
	renamed := accountOf(editB)
	renamed.Username = "bea"
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("saved %+v, want the list unchanged", s)
	}
	x.keeps(t, accountOf(editB), "server-b", "channel-b")
	x.keeps(t, renamed, "")
	if n := x.m.askedCount(); n != 1 {
		t.Errorf("asked to unlock %d times, want once", n)
	}

	x.m.lock(true)
	var retry *gtk.Button
	eventually(t, "Retry in the dialog", func() bool {
		onMain(func() { retry = findButton(x.dialog.Child(), "Retry") })
		return retry != nil
	})
	onMain(func() { retry.Emit("clicked") })
	eventually(t, "B renamed and its old passwords gone", func() bool {
		_, old := x.m.stored(accountOf(editB))
		s := x.servers()
		return len(s) == 3 && s[1].Username == "bea" && !old && x.m.channelsOf(accountOf(editB)) == nil
	})
	x.keeps(t, renamed, "server-b", "channel-b")
	x.untouchedA(t)
}

// The keyring unlocked right away (the first prompt was refused when the
// form opened): the passwords go along at once.
func TestGTKRenameUnlocksTheKeyring(t *testing.T) {
	needGTK(t)
	x := lockedB(t)
	x.m.lock(true)
	onMain(func() { x.f.user.SetText("bea") })
	x.click(saveButton)
	renamed := accountOf(editB)
	renamed.Username = "bea"
	eventually(t, "the passwords moved", func() bool {
		_, old := x.m.stored(accountOf(editB))
		return !old && x.m.channelsOf(accountOf(editB)) == nil
	})
	x.keeps(t, renamed, "server-b", "channel-b")
	x.untouchedA(t)
}

// An edit that keeps the account is stored with the keyring locked: it does
// not touch the passwords, nor ask to unlock.
func TestGTKRelabelWithLockedKeyring(t *testing.T) {
	needGTK(t)
	x := lockedB(t)
	onMain(func() { x.f.label.SetText("Bea") })
	x.click(saveButton)
	eventually(t, "B relabelled", func() bool { return x.servers()[1].Label == "Bea" })
	if n := x.m.askedCount(); n != 0 {
		t.Errorf("asked to unlock %d times", n)
	}
	x.keeps(t, accountOf(editB), "server-b", "channel-b")
}

// A connection forgotten while the keyring stays locked keeps its
// passwords, and the user hears of it: in the dialog, or in the window when
// the dialog was closed meanwhile. The user is asked once.
func TestGTKForgetWithLockedKeyring(t *testing.T) {
	needGTK(t)
	for _, closed := range []bool{false, true} {
		x := savedChannels(t)
		problems := make(chan bus.PasswordProblem, 4)
		bus.Subscribe(x.c.appBus, func(ev bus.PasswordProblem) { problems <- ev })
		onMain(func() { rowMenu(x.s.rowFor(accountOf(editB))).ActivateAction("saved.forget", nil) })
		x.m.lock(false)
		want := passwordProblem(errRefused, true)
		if closed {
			onMain(func() { x.dialog.Close() })
			select {
			case ev := <-problems:
				if ev.Text != want {
					t.Errorf("the window says %q, want %q", ev.Text, want)
				}
			case <-time.After(5 * time.Second):
				t.Error("nothing is said after the dialog closed")
			}
		} else {
			onMain(func() {
				if !closeToast(x.dialog) {
					t.Error("no toast offering Undo")
				}
			})
			x.dialogSays(t, want)
		}
		x.keeps(t, accountOf(editB), "server-b", "channel-b")
		if n := x.m.askedCount(); n != 1 {
			t.Errorf("dialog closed %v: asked to unlock %d times, want once", closed, n)
		}
	}
}

// Saving a connection without a password does not ask to unlock a keyring
// that need not hold one; unlocked, an old password goes.
func TestSaveWithoutPasswordDoesNotAskToUnlock(t *testing.T) {
	m := &memStore{}
	if err := m.Save(testKey, "old"); err != nil {
		t.Fatal(err)
	}
	m.lock(true)
	c := &Controller{settings: settings.NewMemory(), passwords: m}
	c.saveServer(testEntry, "")
	eventually(t, "the store asked for a password", func() bool { return m.lookupCount() == 1 })
	time.Sleep(100 * time.Millisecond)
	if pw, _ := m.stored(testKey); pw != "old" || m.askedCount() != 0 {
		t.Errorf("password %q, asked to unlock %d times", pw, m.askedCount())
	}
	if err := m.Unlock(); err != nil {
		t.Fatal(err)
	}
	c.saveServer(testEntry, "")
	eventually(t, "the old password removed", func() bool { _, ok := m.stored(testKey); return !ok })
}
