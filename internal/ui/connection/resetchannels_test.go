package connection

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/secrets"
)

// answerReset waits for the question whether to delete the damaged channel
// passwords and presses button.
func answerReset(t *testing.T, win *adw.Window, button string) {
	t.Helper()
	var alert *adw.AlertDialog
	question := func() bool {
		onMain(func() {
			alert, _ = win.VisibleDialog().Cast().(*adw.AlertDialog)
			if alert != nil && !alert.Mapped() {
				alert = nil
			}
		})
		return alert != nil
	}
	eventually(t, "the question", question)
	onMain(func() {
		if got := alert.Heading(); got != "Reset Channel Passwords?" {
			t.Errorf("asks %q", got)
		}
		if alert.DefaultResponse() != "cancel" || alert.CloseResponse() != "cancel" {
			t.Errorf("Enter answers %q, Escape %q", alert.DefaultResponse(), alert.CloseResponse())
		}
	})
	eventually(t, "the question to be answered with "+button, func() bool { // it takes no answer while it comes in
		if !question() {
			return true
		}
		onMain(func() {
			if b := promptButton(alert, button); b != nil {
				b.Activate()
			} else {
				t.Errorf("no button %q", button)
			}
		})
		return false
	})
}

// damagedB is a Server Manager editing B, whose channel passwords are
// damaged.
func damagedB(t *testing.T) *managerFixture {
	t.Helper()
	x := savedChannels(t)
	x.m.damaged = accountOf(editB)
	x.choose(t, editB)
	x.waitDamaged(t)
	return x
}

func (x *managerFixture) waitDamaged(t *testing.T) {
	t.Helper()
	eventually(t, "the notice", func() (ok bool) {
		title := x.notice()
		onMain(func() { ok = x.f.notice.button.Mapped() && x.f.notice.button.Label() == "Reset" })
		return ok && title == "Couldn't Read Channel Passwords"
	})
}

func (x *managerFixture) window() *adw.Window { return x.c.win.(*adw.Window) }

// Damaged channel passwords are deleted after a question, and nothing else:
// the server password, a typed one and other connections stay.
func TestGTKResetDamagedChannelPasswords(t *testing.T) {
	needGTK(t)
	x := damagedB(t)
	onMain(func() { x.f.password.SetText("typed") })
	x.pressNotice()
	answerReset(t, x.window(), "Cancel")
	settle(t)
	x.waitDamaged(t)
	x.keeps(t, accountOf(editB), "server-b", "channel-b")

	x.pressNotice()
	answerReset(t, x.window(), "Reset")
	x.waitChannelsRow(t, "None saved")
	x.keeps(t, accountOf(editB), "server-b")
	x.untouchedA(t)
	if got := x.notice(); got != "" {
		t.Errorf("still says %q", got)
	}
	settle(t)
	if !x.focusIn(x.f.password) {
		t.Error("the focus is not at the password")
	}
	onMain(func() {
		if got := x.f.password.Text(); got != "typed" {
			t.Errorf("the form holds %q", got)
		}
	})
}

// Nothing is deleted while the keyring stays locked; Retry does it.
func TestGTKResetWhileLocked(t *testing.T) {
	needGTK(t)
	x := damagedB(t)
	x.m.lock(false)
	x.pressNotice()
	answerReset(t, x.window(), "Reset")
	x.dialogSays(t, "Password not deleted: keyring locked")
	x.keeps(t, accountOf(editB), "server-b", "channel-b")
	x.waitDamaged(t)
	x.m.lock(true)
	x.press(t, "Retry")
	x.waitChannelsRow(t, "None saved")
	x.keeps(t, accountOf(editB), "server-b")
	x.untouchedA(t)
}

// A password file next to the keyring that cannot be changed is told, and
// Retry deletes once it can.
func TestGTKResetWithTheFileFailing(t *testing.T) {
	needGTK(t)
	x := damagedB(t)
	fails := func(err error) { x.m.mu.Lock(); x.m.channelsErr = err; x.m.mu.Unlock() }
	fails(&secrets.FileError{})
	x.pressNotice()
	answerReset(t, x.window(), "Reset")
	x.dialogSays(t, "Password not deleted: file error")
	x.waitDamaged(t)
	fails(nil)
	x.press(t, "Retry")
	x.waitChannelsRow(t, "None saved")
	x.keeps(t, accountOf(editB), "server-b")
	x.untouchedA(t)
}

// Channel passwords that can be read again by the time of the answer stay.
func TestGTKResetKeepsWhatCanBeRead(t *testing.T) {
	needGTK(t)
	x := damagedB(t)
	x.m.mu.Lock()
	x.m.damaged = secrets.Key{}
	x.m.mu.Unlock()
	x.pressNotice()
	answerReset(t, x.window(), "Reset")
	x.waitChannelsRow(t, "1 saved")
	x.keeps(t, accountOf(editB), "server-b", "channel-b")
}

// The page with the saved passwords offers the same, and then shows the
// server password; one can add channel passwords again.
func TestGTKResetOnThePage(t *testing.T) {
	needGTK(t)
	x := closedPasswords(t, chpw("one", "VIP"))
	x.m.damaged = accountOf(pwEntry)
	x.open()
	x.waitShown(t)
	x.says(t, "The keyring holds damaged data for this connection.", "Reset")
	answerReset(t, x.window(), "Reset")
	x.waitRows(t, 1, "Server Password"+dots)
	x.waitRows(t, 0, "Server Password"+dots, "Channel VIP"+dots)
	eventually(t, "the focus at the connection", func() bool {
		return (&managerFixture{dialog: x.dialog}).focusIn(x.p.sections[1].list)
	})
	if pw, _ := x.m.stored(accountOf(pwEntry)); pw != "server-b" || x.m.channelsOf(accountOf(pwEntry)) != nil {
		t.Errorf("kept are %q and %q", pw, x.m.channelsOf(accountOf(pwEntry)))
	}
}

// Screen readers hear with the button what it is about.
func TestGTKResetOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKResetOverATSPI") {
		return
	}
	damagedB(t)
	root := atspitest.Root(t)
	eventually(t, "the button described", func() bool {
		for _, n := range root.Find("button", "Reset") {
			if n.Description() == "Couldn't Read Channel Passwords. The keyring holds damaged data for this connection." {
				return true
			}
		}
		return false
	})
}
