package connection

import (
	"slices"
	"testing"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/secrets"
)

// channelsOf lists the channel passwords stored for k.
func (m *memStore) channelsOf(k secrets.Key) (out []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.channels[k] {
		out = append(out, p.Password)
	}
	return out
}

// savedChannels is a Server Manager with B, which has a server password and
// channel passwords; so has A.
func savedChannels(t *testing.T) *managerFixture {
	t.Helper()
	x := openManager(t)
	for _, e := range []settings.ServerEntry{editA, editB} {
		if err := x.m.Save(accountOf(e), "server-"+e.Username); err != nil {
			t.Fatal(err)
		}
		if err := x.m.SaveChannels(accountOf(e), []secrets.ChannelPassword{{Password: "channel-" + e.Username, Channels: []string{"VIP"}}}); err != nil {
			t.Fatal(err)
		}
	}
	return x
}

// withChannels is savedChannels editing B.
func withChannels(t *testing.T) *managerFixture {
	t.Helper()
	x := savedChannels(t)
	x.choose(t, editB)
	eventually(t, "the stored password in the form", func() (ok bool) {
		onMain(func() { ok = x.f.password.Text() == "server-b" })
		return ok
	})
	return x
}

// untouchedA fails unless A has the passwords it had.
func (x *managerFixture) untouchedA(t *testing.T) {
	t.Helper()
	if pw, _ := x.m.stored(accountOf(editA)); pw != "server-a" || !slices.Equal(x.m.channelsOf(accountOf(editA)), []string{"channel-a"}) {
		t.Errorf("another connection has server password %q and channels %q", pw, x.m.channelsOf(accountOf(editA)))
	}
}

// The channel passwords go along when the edited connection gets another
// username, joining what that account had, and leave the old account; the
// server password is what it was or what was typed.
func TestGTKEditMovesChannelPasswords(t *testing.T) {
	needGTK(t)
	for _, typed := range []string{"", "typed"} {
		x := withChannels(t)
		moved := accountOf(editB)
		moved.Username = "bea"
		if err := x.m.SaveChannels(moved, []secrets.ChannelPassword{{Password: "before"}}); err != nil {
			t.Fatal(err)
		}
		want := "server-b"
		onMain(func() {
			x.f.user.SetText("bea")
			if typed != "" {
				x.f.password.SetText(typed)
				want = typed
			}
		})
		x.click(saveButton)
		eventually(t, "the passwords moved", func() bool {
			pw, _ := x.m.stored(moved)
			_, old := x.m.stored(accountOf(editB))
			return pw == want && !old && slices.Equal(x.m.channelsOf(moved), []string{"before", "channel-b"}) &&
				x.m.channelsOf(accountOf(editB)) == nil
		})
		x.untouchedA(t)
	}
}

// An edit that leaves the account as it is, also one that removes the
// server password, leaves the channel passwords.
func TestGTKEditKeepsChannelPasswords(t *testing.T) {
	needGTK(t)
	for _, password := range []string{"server-b", "", "other"} {
		x := withChannels(t)
		onMain(func() {
			x.f.label.SetText("Bea")
			x.f.password.SetText(password)
		})
		x.click(saveButton)
		eventually(t, "B saved", func() bool { return x.servers()[1].Label == "Bea" })
		if pw, _ := x.m.stored(accountOf(editB)); pw != password {
			t.Errorf("server password %q, want %q", pw, password)
		}
		if got := x.m.channelsOf(accountOf(editB)); !slices.Equal(got, []string{"channel-b"}) {
			t.Errorf("with server password %q: channel passwords %q", password, got)
		}
		x.untouchedA(t)
	}
}

// When one kind of password cannot be written under the new account,
// nothing changes: list, server password and channel passwords.
func TestGTKEditFailureKeepsBothKinds(t *testing.T) {
	needGTK(t)
	for name, broken := range map[string]func(*memStore){
		"channel passwords": func(m *memStore) { m.channelsErr = errRefused },
		"server password":   func(m *memStore) { m.saveErr = errRefused },
	} {
		x := withChannels(t)
		x.m.mu.Lock()
		broken(x.m)
		x.m.mu.Unlock()
		onMain(func() { x.f.user.SetText("bea") })
		x.click(saveButton)
		eventually(t, name+": the problem shown", func() (ok bool) {
			onMain(func() { ok = hasLabel(x.dialog.Child(), passwordProblem(errRefused, false)) })
			return ok
		})
		moved := accountOf(editB)
		moved.Username = "bea"
		if pw, there := x.m.stored(moved); there || x.m.channelsOf(moved) != nil {
			t.Errorf("%s: left under the new account: %q %q", name, pw, x.m.channelsOf(moved))
		}
		if pw, _ := x.m.stored(accountOf(editB)); pw != "server-b" || !slices.Equal(x.m.channelsOf(accountOf(editB)), []string{"channel-b"}) {
			t.Errorf("%s: B has %q %q", name, pw, x.m.channelsOf(accountOf(editB)))
		}
		if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
			t.Errorf("%s: saved %+v", name, s)
		}
		x.untouchedA(t)
	}
}

// Forgetting a connection removes its channel passwords with its server
// password: both stay while Undo is offered, and go with the toast or at
// the end of Murmel, also when removing one of them fails.
func TestGTKForgetRemovesChannelPasswords(t *testing.T) {
	needGTK(t)
	key := accountOf(editB)
	for _, end := range []string{"toast", "quit", "undo"} {
		x := withChannels(t)
		onMain(func() {
			x.mgr.nav.Pop()
			rowMenu(x.s.rowFor(key)).ActivateAction("saved.forget", nil)
		})
		if pw, _ := x.m.stored(key); pw != "server-b" || !slices.Equal(x.m.channelsOf(key), []string{"channel-b"}) {
			t.Errorf("%s: gone before the end of Undo: %q %q", end, pw, x.m.channelsOf(key))
		}
		switch end {
		case "toast":
			onMain(func() { closeToast(x.dialog) })
		case "quit":
			onMain(x.c.FinishForgetting)
		case "undo":
			var undo func()
			onMain(func() {
				if b := findButton(x.dialog.Child(), "Undo"); b != nil {
					undo = func() { b.Emit("clicked") }
				}
			})
			if undo == nil {
				t.Fatal("no Undo")
			}
			onMain(undo)
			eventually(t, "B back", func() bool { return len(x.servers()) == 3 })
			if pw, _ := x.m.stored(key); pw != "server-b" || !slices.Equal(x.m.channelsOf(key), []string{"channel-b"}) {
				t.Errorf("after Undo: %q %q", pw, x.m.channelsOf(key))
			}
			continue
		}
		eventually(t, end+": both kinds removed", func() bool {
			_, there := x.m.stored(key)
			return !there && x.m.channelsOf(key) == nil
		})
		x.untouchedA(t)
	}
}
