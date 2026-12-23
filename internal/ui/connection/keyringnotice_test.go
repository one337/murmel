package connection

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/secrets"
)

// The form says why the saved passwords do not show, below a password field
// that keeps its name. Its button reads them again, unlocking the keyring
// where it is locked.
func TestGTKFormReadsPasswordsAgain(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name, notice, button string
		fail, mend           func(m *memStore)
		asked                int
	}{
		{"locked", "Keyring Locked", "Unlock",
			func(m *memStore) { m.lock(false) }, func(m *memStore) { m.lock(true) }, 2},
		{"no access", "Couldn't Read Passwords", "Try Again",
			func(m *memStore) { m.setFor(secrets.InKeyring, errOther) }, func(m *memStore) { m.setFor(secrets.InKeyring, nil) }, 0},
	} {
		x := savedChannels(t)
		x.c.lastDial = &dialParams{account: accountOf(editB), refused: true}
		tt.fail(x.m)
		x.choose(t, editB)
		says := func(when string) {
			t.Helper()
			eventually(t, tt.name+", "+when+": the notice", func() (ok bool) {
				title := x.notice()
				onMain(func() {
					ok = title == tt.notice && x.f.notice.button.Mapped() && !x.f.notice.busy && x.f.notice.button.Label() == tt.button
				})
				return ok
			})
			onMain(func() {
				if x.f.password.Title() != "Server Password" || x.f.password.HasCSSClass("warning") || x.f.channels.IsVisible() || x.f.pwField.known() {
					t.Errorf("%s, %s: field %q, channel passwords %v, known %v", tt.name, when, x.f.password.Title(), x.f.channels.IsVisible(), x.f.pwField.known())
				}
			})
		}
		says("opened")
		reads := x.m.lookupCount()
		onMain(func() { // impatient, but asked once
			x.f.notice.button.Emit("clicked")
			x.f.notice.button.Emit("clicked")
		})
		if tt.name == "locked" {
			eventually(t, "the prompt", func() bool { return x.m.askedCount() == 1 })
		} else {
			eventually(t, "another read", func() bool { return x.m.lookupCount() == reads+1 })
		}
		says("still so")
		tt.mend(x.m)
		onMain(func() { x.f.notice.button.GrabFocus() })
		x.pressNotice()
		x.waitChannelsRow(t, "1 saved")
		eventually(t, "the focus in the password field", func() bool { return x.focusIn(x.f.password) })
		onMain(func() {
			if x.f.password.Text() != "server-b" || x.f.notice.row.IsVisible() || !x.f.pwField.known() || x.f.pwField.typed {
				t.Errorf("%s: the form holds %q", tt.name, x.f.password.Text())
			}
		})
		if n := x.m.askedCount(); n != tt.asked {
			t.Errorf("%s: asked to unlock %d times, want %d", tt.name, n, tt.asked)
		}
		if x.c.keyringRefused() {
			t.Errorf("%s: the connection does not look into the open keyring", tt.name)
		}
		x.untouchedA(t)
	}
}

// A password typed while the saved one could not be read stays when the
// keyring is unlocked, and saving replaces the saved one; the notice stays
// until then. Nothing typed is no password to delete.
func TestGTKTypedPasswordStaysWhenUnlocked(t *testing.T) {
	needGTK(t)
	x := lockedB(t)
	onMain(func() { x.f.password.SetText("typed") })
	if x.notice() != "Keyring Locked" {
		t.Error("typing hides that the keyring is locked")
	}
	x.m.lock(true)
	eventually(t, "the notice on screen", func() (ok bool) { onMain(func() { ok = x.f.notice.button.Mapped() }); return ok })
	x.pressNotice()
	x.waitChannelsRow(t, "1 saved")
	onMain(func() {
		if got := x.f.password.Text(); got != "typed" || !x.f.pwField.typed {
			t.Errorf("the form holds %q", got)
		}
	})
	x.keeps(t, accountOf(editB), "server-b", "channel-b")
	x.click(saveButton)
	eventually(t, "the typed password saved", func() bool { pw, _ := x.m.stored(accountOf(editB)); return pw == "typed" })
	x.keeps(t, accountOf(editB), "typed", "channel-b")
	x.untouchedA(t)
}

// Damaged channel passwords do not hide the server password, and a new one
// neither replaces nor deletes them.
func TestGTKServerPasswordBesideDamagedOnes(t *testing.T) {
	needGTK(t)
	x := savedChannels(t)
	x.m.damaged = accountOf(editB)
	x.choose(t, editB)
	eventually(t, "the notice", func() bool { return x.notice() == "Couldn't Read Passwords" })
	onMain(func() {
		if got := x.f.password.Text(); got != "server-b" || x.f.notice.button.IsVisible() {
			t.Errorf("the form holds %q, the notice has a button: %v", got, x.f.notice.button.IsVisible())
		}
		x.f.password.SetText("typed")
	})
	x.click(saveButton)
	eventually(t, "the typed password saved", func() bool { pw, _ := x.m.stored(accountOf(editB)); return pw == "typed" })
	x.keeps(t, accountOf(editB), "typed", "channel-b")
}

// The notice goes with the connection it is about.
func TestGTKNoticeGoesWithItsConnection(t *testing.T) {
	needGTK(t)
	x := lockedB(t)
	onMain(func() { x.mgr.nav.Pop() })
	x.clickNew()
	if got := x.notice(); got != "" {
		t.Errorf("a new connection says %q", got)
	}
}

// The notice's button stands beside the text, and below it where there is no
// room for both, on the page as in the form. The labels are as long as in
// other languages.
func TestGTKNoticeButtonGoesBelowTheText(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		width int
		below bool
	}{{1000, false}, {360, true}} {
		for err, label := range map[error]string{errRefused: "Entsperren …", errOther: "Erneut versuchen"} {
			x := closedPasswords(t)
			x.m.setFor(secrets.InKeyring, err)
			onMain(func() { x.window().SetDefaultSize(tt.width, 700) })
			x.open()
			x.says(t, whyUnreadable(err).title, "")
			y := &managerFixture{c: x.c, m: x.m}
			where := func(what string, d *adw.Dialog) {
				eventually(t, what, func() (ok bool) {
					onMain(func() {
						b := findButton(d.Child(), whyUnreadable(err).button)
						if b != nil {
							b.SetLabel(label)
						} else {
							b = findButton(d.Child(), label)
						}
						l := labelOf(d.Child(), whyUnreadable(err).text)
						if b == nil || l == nil || !b.Mapped() || b.Width() == 0 || l.Width() == 0 {
							return
						}
						bounds, ok1 := b.ComputeBounds(l)
						ok = ok1 && (int(bounds.Y()) >= l.Height()) == tt.below && l.Layout().LineCount() <= 3
					})
					return ok
				})
			}
			where("the page's button", x.dialog)
			onMain(func() { x.dialog.ForceClose() })
			y.openRequest(ui.ConnectRequest{})
			y.choose(t, editA)
			where("the form's button", y.dialog)
		}
	}
}

// Screen readers hear with the button why it is there.
func TestGTKNoticeOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKNoticeOverATSPI") {
		return
	}
	lockedB(t)
	root := atspitest.Root(t)
	eventually(t, "the button described", func() bool {
		for _, n := range root.Find("button", "Unlock") {
			if n.Description() == "Keyring Locked. Unlock it to see your saved passwords." {
				return true
			}
		}
		return false
	})
}
