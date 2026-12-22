package connection

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/secrets"
)

// channelsRow is what the form's row about channel passwords says ("-": it
// does not show).
func (x *managerFixture) channelsRow() (text string) {
	onMain(func() {
		if text = "-"; x.f.channels.IsVisible() {
			text = x.f.channels.Subtitle()
		}
	})
	return text
}

func (x *managerFixture) waitChannelsRow(t *testing.T, want string) {
	t.Helper()
	eventually(t, "the row to say "+want, func() bool { return x.channelsRow() == want })
}

// The form of a saved connection says how many channel passwords are kept
// for it; there are none to keep for a new one or without a keyring.
func TestGTKChannelPasswordsRow(t *testing.T) {
	needGTK(t)
	x := savedChannels(t)
	x.choose(t, editB)
	x.waitChannelsRow(t, "1 saved")
	onMain(func() { x.mgr.nav.Pop() })
	x.choose(t, editC)
	x.waitChannelsRow(t, "None saved")
	onMain(func() { x.mgr.nav.Pop() })
	x.clickNew()
	if got := x.channelsRow(); got != "-" {
		t.Errorf("a new connection: %q", got)
	}
	onMain(func() { x.mgr.nav.Pop() })
	x.m.setFor(secrets.NoKeyring, secrets.ErrNoKeyring)
	x.choose(t, editB)
	if got := x.channelsRow(); got != "-" {
		t.Errorf("without a keyring: %q", got)
	}
}

// A keyring the user did not unlock for the server password is not read for
// the channel passwords as well.
func TestGTKChannelPasswordsRowWhileLocked(t *testing.T) {
	needGTK(t)
	x := lockedB(t)
	x.m.mu.Lock()
	reads := x.m.reads
	x.m.mu.Unlock()
	if got := x.channelsRow(); got != "" || reads != 0 {
		t.Errorf("the row says %q, read %d times", got, reads)
	}
}

// Screen readers hear how many there are, and that a password is hidden
// instead of its dots.
func TestGTKPasswordRowsOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKPasswordRowsOverATSPI") {
		return
	}
	x := savedChannels(t)
	x.choose(t, editB)
	x.waitChannelsRow(t, "1 saved")
	root := atspitest.Root(t)
	says := func(name, want string) {
		t.Helper()
		eventually(t, name+" to be described as "+want, func() bool {
			return slices.ContainsFunc(root.Find("list item", name), func(n atspitest.Node) bool { return n.Description() == want })
		})
	}
	says("Channel Passwords", "1 saved")
	y := x.openPasswordsFromForm(t)
	says("Channel VIP", "Hidden")
	y.press(t, y.p.sections[1].rows[1], "Show password")
	says("Channel VIP", "channel-b")
}

// openPasswordsFromForm presses the row and returns the page that opens.
func (x *managerFixture) openPasswordsFromForm(t *testing.T) *passwordFixture {
	t.Helper()
	var p *passwordPage
	onMain(func() {
		x.f.openPasswords = func() { p = x.mgr.openPasswords() }
		gtk.BaseWidget(x.f.channels).Activate()
	})
	if p == nil {
		t.Fatal("the row does nothing")
	}
	y := &passwordFixture{c: x.c, m: x.m, dialog: x.dialog, p: p}
	y.waitShown(t)
	return y
}

// The row opens the saved passwords at the edited connection. What changes
// there shows in the form, but a typed password stays.
func TestGTKChannelPasswordsRowOpensThePage(t *testing.T) {
	needGTK(t)
	for _, typed := range []bool{false, true} {
		entries := []settings.ServerEntry{editA}
		for port := range 12 { // enough to scroll
			entries = append(entries, settings.ServerEntry{Name: "x", Host: "127.0.0.1", Port: 100 + port, Username: "x"})
		}
		x := openManager(t, append(entries, editB, editC)...)
		for _, e := range []settings.ServerEntry{editA, editB} {
			_ = x.m.Save(accountOf(e), "server-"+e.Username)
			_ = x.m.SaveChannels(accountOf(e), []secrets.ChannelPassword{chpw("channel-"+e.Username, "VIP")})
		}
		x.choose(t, editB)
		x.waitChannelsRow(t, "1 saved")
		if typed {
			onMain(func() { x.f.password.SetText("typed") })
		}
		y := x.openPasswordsFromForm(t)
		b := y.p.sections[13]
		eventually(t, "the focus at the edited connection", func() bool { return x.focusIn(b.list) })
		onMain(func() {
			bounds, ok := b.group.ComputeBounds(y.p.scroll)
			if !ok || bounds.Y() < 0 || int(bounds.Y())+b.group.Height() > y.p.scroll.Height() {
				t.Errorf("it is not whole on the page: %v, from %v, %d high", ok, bounds.Y(), b.group.Height())
			}
		})
		y.press(t, b.rows[1], "Delete password")
		y.waitRows(t, 13, "Server Password"+dots)
		y.answer(t, b.rows[0].row, "new", "", "Save")
		eventually(t, "the new password", func() bool { pw, _ := x.m.stored(accountOf(editB)); return pw == "new" })
		onMain(func() { x.mgr.nav.Pop() })
		x.waitChannelsRow(t, "None saved")
		want := "new"
		if typed {
			want = "typed"
		}
		eventually(t, "the form's password "+want, func() (ok bool) {
			onMain(func() { ok = x.f.password.Text() == want && x.f.pwField.typed == typed })
			return ok
		})
		if x.shows() != formPageTag {
			t.Error("the form does not show again")
		}
		x.untouchedA(t)
	}
}

// Unlocked on the page, the form knows the passwords as well.
func TestGTKUnlockOnThePageFillsTheForm(t *testing.T) {
	needGTK(t)
	x := lockedB(t)
	x.m.lock(true)
	onMain(func() { gtk.BaseWidget(x.f.channels).Activate() })
	onMain(func() {
		if got := x.mgr.nav.VisiblePage().Title(); got != "Saved Passwords" {
			t.Errorf("the page %q opens", got)
		}
	})
	x.waitChannelsRow(t, "1 saved")
	onMain(func() {
		if x.f.password.Text() != "server-b" || x.f.password.Title() != "Server Password" || x.f.refused {
			t.Errorf("the form holds %q, titled %q, refused %v", x.f.password.Text(), x.f.password.Title(), x.f.refused)
		}
	})
}

// A link to a saved connection keeps the password it brought.
func TestGTKPageKeepsTheLinksPassword(t *testing.T) {
	needGTK(t)
	x := openManagerFor(t, ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: "b", Password: "link"}, editA, editB)
	_ = x.m.Save(accountOf(editB), "server-b")
	eventually(t, "the form", func() (ok bool) { onMain(func() { ok = x.f.channels.Mapped() }); return ok })
	x.openPasswordsFromForm(t)
	x.waitChannelsRow(t, "None saved")
	onMain(func() {
		if got := x.f.password.Text(); got != "link" {
			t.Errorf("the form holds %q", got)
		}
	})
}
