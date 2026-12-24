package connection

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/secrets"
)

// rowMenu returns the popover of r's menu, where the menu's entries find
// their actions.
func rowMenu(r *savedRow) *gtk.Popover {
	var find func(w gtk.Widgetter) *gtk.MenuButton
	find = func(w gtk.Widgetter) *gtk.MenuButton {
		if b, ok := w.(*gtk.MenuButton); ok {
			return b
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if b := find(c); b != nil {
				return b
			}
		}
		return nil
	}
	if b := find(r.row); b != nil {
		return b.Popover()
	}
	return nil
}

// menuLabels lists the entries of r's menu, section by section.
func menuLabels(r *savedRow) [][]string {
	var menu *gtk.MenuButton
	var find func(w gtk.Widgetter)
	find = func(w gtk.Widgetter) {
		if b, ok := w.(*gtk.MenuButton); ok {
			menu = b
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			find(c)
		}
	}
	find(r.row)
	pm, ok := menu.Popover().Cast().(*gtk.PopoverMenu)
	if !ok {
		return nil
	}
	return entryLabels(pm)
}

// entryLabels lists the entries of pm, section by section.
func entryLabels(pm *gtk.PopoverMenu) [][]string {
	var out [][]string
	model := gio.BaseMenuModel(pm.MenuModel())
	for i := range model.NItems() {
		section := gio.BaseMenuModel(model.ItemLink(i, "section"))
		var labels []string
		for j := range section.NItems() {
			labels = append(labels, section.ItemAttributeValue(j, "label", nil).String())
		}
		out = append(out, labels)
	}
	return out
}

// closeToast closes the toast showing in the dialog with its own close
// button, as the user does; the toast's time running out ends it the same
// way. Main loop only.
func closeToast(dialog *adw.Dialog) bool {
	var toast gtk.Widgetter
	var find func(w gtk.Widgetter)
	find = func(w gtk.Widgetter) {
		if gtk.BaseWidget(w).CSSName() == "toast" {
			toast = w
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil && toast == nil; c = gtk.BaseWidget(c).NextSibling() {
			find(c)
		}
	}
	find(dialog.Child())
	if toast == nil {
		return false
	}
	var close *gtk.Button
	var button func(w gtk.Widgetter)
	button = func(w gtk.Widgetter) {
		if b, ok := w.(*gtk.Button); ok && b.IconName() == "window-close-symbolic" {
			close = b
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			button(c)
		}
	}
	button(toast)
	if close == nil {
		return false
	}
	close.Emit("clicked")
	return true
}

// forgetB opens the manager with A, B and C saved, gives B a password and
// an avatar and forgets B through its menu.
func forgetB(t *testing.T) (*managerFixture, *avatarpick.Store) {
	t.Helper()
	x := openManager(t)
	if err := x.m.Save(accountOf(editB), "bee-secret"); err != nil {
		t.Fatal(err)
	}
	avatars := x.c.avatarStore()
	if err := avatars.Save(avatarpick.AccountKey(editB.Host, editB.Port, editB.Username), []byte("bee")); err != nil {
		t.Fatal(err)
	}
	onMain(func() { rowMenu(x.s.rowFor(accountOf(editB))).ActivateAction("saved.forget", nil) })
	eventually(t, "B still in the list", func() bool { return slices.Equal(x.servers(), []settings.ServerEntry{editA, editC}) })
	return x, avatars
}

// keptB reports whether B's password and avatar are still there.
func keptB(x *managerFixture, avatars *avatarpick.Store) (password, avatar bool) {
	_, password = x.m.stored(accountOf(editB))
	avatar = avatars.Load(avatarpick.AccountKey(editB.Host, editB.Port, editB.Username)) != nil
	return password, avatar
}

// The menu of a saved connection starts with Connect; the other entries
// stay below it.
func TestGTKSavedMenuStartsWithConnect(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	var got [][]string
	onMain(func() { got = menuLabels(x.s.rowFor(accountOf(editB))) })
	want := [][]string{{"Connect", "Edit…", "Move…"}, {"Forget Connection"}}
	if len(got) != len(want) {
		t.Fatalf("menu %q, want %q", got, want)
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Fatalf("menu %q, want %q", got, want)
		}
	}
}

// Connect in the menu connects to the saved connection and closes the
// dialog; the list stays as it is.
func TestGTKSavedMenuConnectConnects(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	started := make(chan struct{}, 1)
	bus.SubscribeCtx(t.Context(), x.c.appBus, func(bus.ConnectionStarting) {
		select {
		case started <- struct{}{}:
		default:
		}
	})
	closed := false
	onMain(func() {
		x.dialog.ConnectClosed(func() { closed = true })
		rowMenu(x.s.rowFor(accountOf(editB))).ActivateAction("row.connect", nil)
	})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no connection started")
	}
	eventually(t, "the dialog stays open", func() bool { c := false; onMain(func() { c = closed }); return c })
	if !slices.Equal(x.servers(), []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("the list changed: %v", x.servers())
	}
}

// Screen readers get Connect as the only action of a saved connection's
// row, so their default action connects; nothing on the row forgets or
// moves it. Asked over AT-SPI itself.
func TestGTKSavedRowOffersOnlyConnectOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKSavedRowOffersOnlyConnectOverATSPI") {
		return
	}
	x := openManager(t)
	started := make(chan struct{}, 1)
	bus.SubscribeCtx(t.Context(), x.c.appBus, func(bus.ConnectionStarting) {
		select {
		case started <- struct{}{}:
		default:
		}
	})
	root := atspitest.Root(t)
	var row atspitest.Node
	eventually(t, "no row of B over AT-SPI", func() bool {
		rows := root.Find("list item", editB.Label)
		if len(rows) == 1 {
			row = rows[0]
		}
		return len(rows) == 1
	})
	if got := row.Actions(); !slices.Equal(got, []string{"row.connect"}) {
		t.Fatalf("the row offers %q, want only row.connect", got)
	}
	if err := row.DoAction(0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the default action started no connection")
	}
	if !slices.Equal(x.servers(), []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("the default action changed the list: %v", x.servers())
	}
}

// Forget takes the connection out of the list at once; its password and
// avatar stay while the toast offers Undo and go when the toast goes.
// (The toast's time runs only in an active window, which a test display
// without a window manager does not reliably give; its close button ends
// it the same way.)
func TestGTKForgetKeepsPasswordUntilTheToastGoes(t *testing.T) {
	needGTK(t)
	x, avatars := forgetB(t)
	time.Sleep(time.Second)
	if pw, av := keptB(x, avatars); !pw || !av {
		t.Fatalf("password kept %v, avatar kept %v while Undo is offered", pw, av)
	}
	closed := false
	onMain(func() { closed = closeToast(x.dialog) })
	if !closed {
		t.Fatal("no toast with a close button in the dialog")
	}
	eventually(t, "password or avatar still there after the toast", func() bool {
		pw, av := keptB(x, avatars)
		return !pw && !av
	})
}

// Undo puts the connection back in its place with its password and
// avatar, in the list and in the setting.
func TestGTKForgetUndoRestoresTheConnection(t *testing.T) {
	needGTK(t)
	x, avatars := forgetB(t)
	onMain(func() { findButton(x.dialog.Child(), "Undo").Emit("clicked") })
	eventually(t, "B not back in its place", func() bool {
		return slices.Equal(x.servers(), []settings.ServerEntry{editA, editB, editC})
	})
	onMain(func() {
		if i := x.s.index(x.s.rowFor(accountOf(editB))); i != 1 {
			t.Errorf("B's row at %d, want 1", i)
		}
	})
	onMain(func() { closeToast(x.dialog) }) // if still up: Undo has settled it
	time.Sleep(time.Second)
	if pw, av := keptB(x, avatars); !pw || !av {
		t.Errorf("after Undo: password kept %v, avatar kept %v", pw, av)
	}
}

// Closing the Server Manager ends the time for Undo: the password and
// avatar go with the dialog.
func TestGTKForgetFinishesWhenTheDialogCloses(t *testing.T) {
	needGTK(t)
	x, avatars := forgetB(t)
	onMain(func() { x.dialog.Close() })
	eventually(t, "password and avatar kept after the dialog closed", func() bool {
		pw, av := keptB(x, avatars)
		return !pw && !av
	})
}

// When Murmel ends while Undo is offered, the password and avatar go
// before it exits (FinishForgetting, as main calls it).
func TestGTKForgetFinishesWhenMurmelEnds(t *testing.T) {
	needGTK(t)
	x, avatars := forgetB(t)
	onMain(func() { x.c.FinishForgetting() })
	if pw, av := keptB(x, avatars); pw || av {
		t.Errorf("at the end: password kept %v, avatar kept %v", pw, av)
	}
}

// Murmel ending right after the dialog closed waits for the removal the
// dialog started, as long as the store takes.
func TestGTKForgetThenQuitWaitsForTheStore(t *testing.T) {
	needGTK(t)
	x, avatars := forgetB(t)
	slow := make(chan struct{})
	x.m.mu.Lock()
	x.m.slow = slow
	x.m.mu.Unlock()
	onMain(func() { x.dialog.Close() })
	go func() {
		time.Sleep(300 * time.Millisecond)
		close(slow)
	}()
	start := time.Now()
	onMain(func() { x.c.FinishForgetting() })
	if pw, av := keptB(x, avatars); pw || av || time.Since(start) < 250*time.Millisecond {
		t.Errorf("at the end after %v: password kept %v, avatar kept %v", time.Since(start), pw, av)
	}
}

// A store that does not answer keeps Murmel from ending no longer than
// finishWait.
func TestGTKForgetThenQuitWaitsNoLongerThanTheLimit(t *testing.T) {
	needGTK(t)
	wait := finishWait
	finishWait = 200 * time.Millisecond
	t.Cleanup(func() { finishWait = wait })
	x, _ := forgetB(t)
	slow := make(chan struct{})
	t.Cleanup(func() { close(slow) })
	x.m.mu.Lock()
	x.m.slow = slow
	x.m.mu.Unlock()
	onMain(func() { x.dialog.Close() })
	start := time.Now()
	onMain(func() { x.c.FinishForgetting() })
	if d := time.Since(start); d < 150*time.Millisecond || d > 3*time.Second {
		t.Errorf("FinishForgetting took %v with a limit of %v", d, finishWait)
	}
}

// An account saved again while Undo is offered keeps its new password
// when the toast goes.
func TestGTKForgetKeepsAnAccountSavedAgain(t *testing.T) {
	needGTK(t)
	x, _ := forgetB(t)
	onMain(func() { x.c.saveServer(editB, "new-bee-secret") })
	eventually(t, "the new password not stored", func() bool { pw, _ := x.m.stored(accountOf(editB)); return pw == "new-bee-secret" })
	onMain(func() {
		if !closeToast(x.dialog) {
			t.Error("no toast offering Undo")
		}
	})
	time.Sleep(time.Second)
	if pw, ok := x.m.stored(accountOf(editB)); !ok || pw != "new-bee-secret" {
		t.Errorf("the account saved again lost its password (%q, %v)", pw, ok)
	}
}

// When the passwords of a forgotten connection could not be removed, the
// notification offers Retry, in the dialog and, once it is closed, in the
// window: nothing else leads to them any more. An account saved again
// meanwhile keeps its new password.
func TestGTKForgetWithTheFileFailingOffersRetry(t *testing.T) {
	needGTK(t)
	fails := func(x *managerFixture, err error) { x.m.mu.Lock(); x.m.err = err; x.m.mu.Unlock() }
	const text = "Password not deleted: file error"

	x, avatars := forgetB(t)
	fails(x, &secrets.FileError{})
	onMain(func() { closeToast(x.dialog) })
	x.dialogSays(t, text)
	fails(x, nil)
	if pw, _ := keptB(x, avatars); !pw {
		t.Error("the password went although the file failed")
	}
	x.press(t, "Retry")
	eventually(t, "the password still there after Retry", func() bool { pw, _ := keptB(x, avatars); return !pw })

	x, avatars = forgetB(t)
	problems := make(chan bus.PasswordProblem, 4)
	bus.SubscribeCtx(t.Context(), x.c.appBus, func(ev bus.PasswordProblem) { problems <- ev })
	fails(x, &secrets.FileError{})
	onMain(func() { x.dialog.Close() })
	select {
	case ev := <-problems:
		if ev.Text != text || ev.Retry == nil {
			t.Fatalf("the window says %q, retry %v", ev.Text, ev.Retry != nil)
		}
		fails(x, nil)
		onMain(func() { x.c.saveServer(editB, "new-bee-secret") })
		eventually(t, "the new password not stored", func() bool { pw, _ := x.m.stored(accountOf(editB)); return pw == "new-bee-secret" })
		onMain(ev.Retry)
		onMain(func() { x.c.removals.Wait() })
		if pw, _ := x.m.stored(accountOf(editB)); pw != "new-bee-secret" {
			t.Errorf("Retry left the account saved again with %q", pw)
		}
		onMain(func() { x.c.setServers(removeServer(x.c.settings.Servers(), editB.Host, editB.Port, editB.Username)) })
		onMain(ev.Retry)
		eventually(t, "the password still there after Retry in the window", func() bool { pw, _ := keptB(x, avatars); return !pw })
	case <-time.After(5 * time.Second):
		t.Fatal("the window says nothing")
	}
}
