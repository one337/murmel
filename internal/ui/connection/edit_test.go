package connection

import (
	"net"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/secrets"
)

// Saved connections on ports nobody listens on: connecting fails at once.
var (
	editA = settings.ServerEntry{Name: "a@127.0.0.1:1", Host: "127.0.0.1", Port: 1, Username: "a"}
	editB = settings.ServerEntry{Name: "b@127.0.0.1:2", Host: "127.0.0.1", Port: 2, Username: "b", Label: "Bee"}
	editC = settings.ServerEntry{Name: "c@127.0.0.1:3", Host: "127.0.0.1", Port: 3, Username: "c"}
)

func TestReplaceServer(t *testing.T) {
	list := []settings.ServerEntry{editA, editB, editC}
	moved := editB
	moved.Port, moved.Name = 4, "b@127.0.0.1:4"
	got, ok := replaceServer(list, accountOf(editB), moved)
	if !ok || !slices.Equal(got, []settings.ServerEntry{editA, moved, editC}) {
		t.Errorf("replaced: %v %+v, want B in its place", ok, got)
	}
	if !slices.Equal(list, []settings.ServerEntry{editA, editB, editC}) {
		t.Error("the given list was changed")
	}
	taken := editB
	taken.Host, taken.Port, taken.Username = editC.Host, editC.Port, editC.Username
	if _, ok := replaceServer(list, accountOf(editB), taken); ok {
		t.Error("replaced with another saved entry's account")
	}
	if _, ok := replaceServer(list, secrets.Key{Host: "gone.invalid", Port: 1, Username: "x"}, moved); ok {
		t.Error("replaced an entry that is not saved")
	}
}

// managerFixture is an open Server Manager on a controller whose saved
// connections are A, B and C.
type managerFixture struct {
	c      *Controller
	m      *memStore
	dialog *adw.Dialog
	mgr    *manager
	f      *connectForm
	s      *savedList
}

func openManager(t *testing.T, entries ...settings.ServerEntry) *managerFixture {
	t.Helper()
	c, m := newPasswordTestController(t)
	if len(entries) == 0 {
		entries = []settings.ServerEntry{editA, editB, editC}
	}
	c.settings.SetServers(entries)
	x := &managerFixture{c: c, m: m}
	onMain(func() {
		x.dialog, x.mgr = c.newManager(ui.ConnectRequest{})
		x.f, x.s = x.mgr.form, x.mgr.list
		x.dialog.Present(c.win)
	})
	return x
}

// choose opens the form for e with "Edit…" in the menu of its row.
func (x *managerFixture) choose(t *testing.T, e settings.ServerEntry) {
	t.Helper()
	onMain(func() {
		r := x.s.rowFor(accountOf(e))
		if r == nil {
			t.Errorf("no row for %s", e.Name)
			return
		}
		rowMenu(r).ActivateAction("saved.edit", nil)
	})
}

// shows is the tag of the page the dialog shows.
func (x *managerFixture) shows() (tag string) {
	onMain(func() { tag = x.mgr.nav.VisiblePageTag() })
	return tag
}

func (x *managerFixture) click(b func(x *managerFixture) *gtk.Button) {
	onMain(func() { b(x).Emit("clicked") })
}

func saveButton(x *managerFixture) *gtk.Button    { return x.mgr.plain }
func connectButton(x *managerFixture) *gtk.Button { return x.mgr.suggested }

// clickNew activates "New Connection" on the first page.
func (x *managerFixture) clickNew() { onMain(func() { x.mgr.newRow.Activate() }) }

func (x *managerFixture) servers() []settings.ServerEntry { return x.c.settings.Servers() }

// Save changes the edited connection in its place, without connecting, and
// the list shows again.
func TestGTKSaveReplacesInPlace(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	onMain(func() {
		x.f.label.SetText("Bee West")
		x.f.port.SetValue(4)
	})
	x.click(saveButton)
	want := editB
	want.Port, want.Name, want.Label = 4, "b@127.0.0.1:4", "Bee West"
	eventually(t, "B changed in its place", func() bool {
		return slices.Equal(x.servers(), []settings.ServerEntry{editA, want, editC})
	})
	onMain(func() {
		r := x.s.rowFor(accountOf(want))
		if r == nil || r.row.Title() != "Bee West" {
			t.Error("the row does not show the change")
		}
		if x.s.rowFor(accountOf(editB)) != nil {
			t.Error("the row of the old address is still there")
		}
	})
	if got := x.shows(); got != listPageTag {
		t.Errorf("page %q after saving, want the list", got)
	}
}

// With a changed address or name, the password and the avatar move to the
// new account: written there first, removed from the old one afterwards.
func TestGTKSaveMovesPasswordAndAvatar(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	avatars := x.c.avatarStore()
	if err := x.m.Save(accountOf(editB), "bee-secret"); err != nil {
		t.Fatal(err)
	}
	oldAvatar := avatarpick.AccountKey(editB.Host, editB.Port, editB.Username)
	if err := avatars.Save(oldAvatar, []byte("bee-picture")); err != nil {
		t.Fatal(err)
	}
	x.choose(t, editB)
	eventually(t, "the stored password in the form", func() bool {
		var pw string
		onMain(func() { pw = x.f.password.Text() })
		return pw == "bee-secret"
	})
	onMain(func() { x.f.user.SetText("bea") })
	x.click(saveButton)
	newKey := secrets.Key{Host: editB.Host, Port: editB.Port, Username: "bea"}
	eventually(t, "the password moved", func() bool {
		pw, _ := x.m.stored(newKey)
		_, old := x.m.stored(accountOf(editB))
		return pw == "bee-secret" && !old
	})
	if got := string(avatars.Load(avatarpick.AccountKey(newKey.Host, newKey.Port, newKey.Username))); got != "bee-picture" {
		t.Errorf("avatar of the new account %q", got)
	}
	if avatars.Load(oldAvatar) != nil {
		t.Error("the old account keeps its avatar")
	}
	if s := x.servers(); len(s) != 3 || s[1].Username != "bea" {
		t.Errorf("saved %+v, want B renamed in its place", s)
	}
}

// If the password cannot be written under the new account, nothing
// changes: the list, the old password and avatar stay, and the dialog says
// why.
func TestGTKSaveFailureKeepsEverything(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	avatars := x.c.avatarStore()
	if err := x.m.Save(accountOf(editB), "bee-secret"); err != nil {
		t.Fatal(err)
	}
	oldAvatar := avatarpick.AccountKey(editB.Host, editB.Port, editB.Username)
	if err := avatars.Save(oldAvatar, []byte("bee-picture")); err != nil {
		t.Fatal(err)
	}
	x.choose(t, editB)
	eventually(t, "the stored password in the form", func() bool {
		var pw string
		onMain(func() { pw = x.f.password.Text() })
		return pw == "bee-secret"
	})
	x.m.mu.Lock()
	x.m.saveErr = errRefused // only writing fails; reading and removing work
	x.m.mu.Unlock()
	onMain(func() { x.f.user.SetText("bea") })
	x.click(saveButton)
	want := passwordProblem(errRefused, false)
	eventually(t, "the problem shown in the dialog", func() bool {
		found := false
		onMain(func() { found = hasLabel(x.dialog.Child(), want) })
		return found
	})
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("saved %+v, want the list unchanged", s)
	}
	if pw, _ := x.m.stored(accountOf(editB)); pw != "bee-secret" {
		t.Errorf("old password %q, want it kept", pw)
	}
	if string(avatars.Load(oldAvatar)) != "bee-picture" {
		t.Error("the old avatar is gone")
	}
	if avatars.Load(avatarpick.AccountKey(editB.Host, editB.Port, "bea")) != nil {
		t.Error("an avatar was left under the new account")
	}
	onMain(func() {
		if x.mgr.nav.VisiblePageTag() != formPageTag || x.f.editing != editB || x.f.user.Text() != "bea" {
			t.Error("the form does not stay as it was")
		}
	})
}

// A save the keyring refused can be tried again from the dialog's
// notification: Retry stores the same edit once the keyring takes it.
func TestGTKSaveFailureCanBeRetried(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	if err := x.m.Save(accountOf(editB), "bee-secret"); err != nil {
		t.Fatal(err)
	}
	x.choose(t, editB)
	eventually(t, "the stored password in the form", func() bool {
		var pw string
		onMain(func() { pw = x.f.password.Text() })
		return pw == "bee-secret"
	})
	x.m.mu.Lock()
	x.m.saveErr = errRefused
	x.m.mu.Unlock()
	onMain(func() { x.f.user.SetText("bea") })
	x.click(saveButton)
	var retry *gtk.Button
	eventually(t, "Retry in the dialog", func() bool {
		onMain(func() { retry = findButton(x.dialog.Child(), "Retry") })
		return retry != nil
	})
	x.m.mu.Lock()
	x.m.saveErr = nil
	x.m.mu.Unlock()
	onMain(func() { retry.Emit("clicked") })
	newKey := secrets.Key{Host: editB.Host, Port: editB.Port, Username: "bea"}
	eventually(t, "the edit stored", func() bool {
		pw, _ := x.m.stored(newKey)
		s := x.servers()
		return pw == "bee-secret" && len(s) == 3 && s[1].Username == "bea"
	})
}

// Save adds a new connection at the end, with its password stored at once,
// and the list shows it.
func TestGTKSaveAddsANewConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.clickNew()
	onMain(func() {
		if got := x.mgr.formPage.Title(); got != "New Connection" {
			t.Errorf("page title %q", got)
		}
		x.f.host.SetText("127.0.0.1")
		x.f.port.SetValue(5)
		x.f.user.SetText("d")
		x.f.password.SetText("dee-secret")
	})
	x.click(saveButton)
	d := settings.ServerEntry{Name: "d@127.0.0.1:5", Host: "127.0.0.1", Port: 5, Username: "d"}
	eventually(t, "the new connection at the end", func() bool {
		return slices.Equal(x.servers(), []settings.ServerEntry{editA, editB, editC, d})
	})
	if pw, _ := x.m.stored(accountOf(d)); pw != "dee-secret" {
		t.Errorf("password %q, want it stored without connecting", pw)
	}
	onMain(func() {
		if x.mgr.nav.VisiblePageTag() != listPageTag || x.s.rowFor(accountOf(d)) == nil {
			t.Error("the list does not show the new connection")
		}
	})
}

// New after editing: the form is as new again, and saving adds a connection
// instead of changing the one edited before.
func TestGTKNewAfterEditing(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	onMain(func() { x.mgr.nav.Pop() })
	x.clickNew()
	onMain(func() {
		if x.f.host.Text() != "" || x.f.label.Text() != "" || x.f.user.Text() != "Murmel" || x.f.hasEditing {
			t.Error("the form still holds B")
		}
		if got := x.mgr.formPage.Title(); got != "New Connection" {
			t.Errorf("page title %q", got)
		}
	})
}

// Connect while editing changes the connection in its place.
func TestGTKConnectWhileEditingReplacesInPlace(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	onMain(func() {
		x.f.label.SetText("Bee West")
		x.f.port.SetValue(4)
	})
	x.click(connectButton)
	changed := editB
	changed.Label, changed.Port, changed.Name = "Bee West", 4, "b@127.0.0.1:4"
	eventually(t, "B changed in its place", func() bool {
		return slices.Equal(x.servers(), []settings.ServerEntry{editA, changed, editC})
	})
}

// Connect while editing reports a password the keyring refused to move to
// the changed account on the application bus, with a retry that moves it
// once the keyring takes it.
func TestGTKConnectWhileEditingOffersRetry(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	got := make(chan bus.PasswordProblem, 2)
	bus.Subscribe(x.c.appBus, func(ev bus.PasswordProblem) { got <- ev })
	if err := x.m.Save(accountOf(editB), "bee-secret"); err != nil {
		t.Fatal(err)
	}
	x.choose(t, editB)
	eventually(t, "the stored password in the form", func() bool {
		var pw string
		onMain(func() { pw = x.f.password.Text() })
		return pw == "bee-secret"
	})
	x.m.mu.Lock()
	x.m.saveErr = errRefused
	x.m.mu.Unlock()
	onMain(func() { x.f.user.SetText("bea") })
	x.click(connectButton)
	var ev bus.PasswordProblem
	select {
	case ev = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the refused save was not reported")
	}
	if ev.Retry == nil {
		t.Fatal("no retry offered")
	}
	x.m.mu.Lock()
	x.m.saveErr = nil
	x.m.mu.Unlock()
	onMain(ev.Retry)
	newKey := secrets.Key{Host: editB.Host, Port: editB.Port, Username: "bea"}
	eventually(t, "the edit stored", func() bool {
		pw, _ := x.m.stored(newKey)
		s := x.servers()
		return pw == "bee-secret" && len(s) == 3 && s[1].Username == "bea"
	})
}

// In the narrow dialog the user count of a row stands above its marks,
// also in rows added there, and the buttons for a link below each other;
// wide, all of them stand side by side.
func TestGTKNarrowManager(t *testing.T) {
	needGTK(t)
	catchWarnings(t, "does not have a minimum size")
	c, _ := newPasswordTestController(t)
	c.settings.SetServers([]settings.ServerEntry{editA, editB})
	x := &managerFixture{c: c}
	onMain(func() {
		x.dialog, x.mgr = c.newManager(ui.ConnectRequest{Host: "127.0.0.1", Port: 9, Username: "x"})
		x.f, x.s = x.mgr.form, x.mgr.list
		x.dialog.Present(c.win)
	})
	for i, w := range []int{360, managerWidthPx, 360} {
		onMain(func() { x.dialog.SetContentWidth(w) })
		waitFrames(t, x.dialog)
		want := gtk.OrientationHorizontal
		if w == 360 {
			want = gtk.OrientationVertical
		}
		onMain(func() {
			added := editC
			added.Port = 20 + i
			x.s.add(added)
			for _, r := range x.s.rows {
				if got := r.status.Orientation(); got != want {
					t.Errorf("%d px: %s's status %v, want %v", w, r.entry.Name, got, want)
				}
			}
			if got := x.mgr.buttons.Orientation(); got != want {
				t.Errorf("%d px: buttons %v, want %v", w, got, want)
			}
			first := sameWidget(x.mgr.buttons.FirstChild(), x.mgr.suggested)
			if first != (w == 360) {
				t.Errorf("%d px: Save and Connect first: %v", w, first)
			}
		})
	}
}

// waitFrames lets the dialog lay itself out again.
func waitFrames(t *testing.T, d *adw.Dialog) {
	t.Helper()
	done := make(chan struct{})
	n := 0
	onMain(func() {
		d.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			n++
			if n == 3 {
				close(done)
				return false
			}
			return true
		})
	})
	<-done
}

// The mark of the connected account stays when only its label, password or
// place change, and goes when its address or name changes; the automatic
// reconnect goes on with the connection as it was made.
func TestGTKEditingTheConnectedEntry(t *testing.T) {
	needGTK(t)
	s := newSession(t)
	s.fast()
	m := startMurmur(t)
	host, portStr, _ := net.SplitHostPort(m.addr())
	port, _ := strconv.Atoi(portStr)
	running := settings.ServerEntry{Name: savedName("Tester", host, port), Host: host, Port: port, Username: "Tester"}
	other := settings.ServerEntry{Name: "o@127.0.0.1:1", Host: "127.0.0.1", Port: 1, Username: "o"}
	s.st.SetServers([]settings.ServerEntry{other, running})
	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)

	var f *connectForm
	var list *savedList
	var mgr *manager
	onMain(func() {
		dialog, m := s.ctrl.newManager(ui.ConnectRequest{})
		dialog.Present(s.ctrl.win)
		f, list, mgr = m.form, m.list, m
	})
	// marked reports whether the entry of the running connection is the
	// only row with the mark; unmarked whether no row has it.
	marks := func() (onRunning, others int) {
		onMain(func() {
			for _, r := range list.rows {
				if !r.active.IsVisible() {
					continue
				}
				if r.entry.Host == host && r.entry.Port == port {
					onRunning++
				} else {
					others++
				}
			}
		})
		return onRunning, others
	}
	marked := func() bool { on, others := marks(); return on == 1 && others == 0 }
	unmarked := func() bool { on, others := marks(); return on == 0 && others == 0 }
	if !marked() {
		t.Fatal("the connected account is not marked")
	}
	save := func(at int, change func()) {
		t.Helper()
		// Saving goes back to the list a moment later.
		eventually(t, "the list", func() (ok bool) {
			onMain(func() { ok = mgr.nav.VisiblePageTag() == listPageTag })
			return ok
		})
		onMain(func() {
			r := list.rowFor(accountOf(s.st.Servers()[at]))
			rowMenu(r).ActivateAction("saved.edit", nil)
			change()
			mgr.plain.Emit("clicked")
		})
	}
	save(1, func() { f.label.SetText("Home") })
	eventually(t, "the label saved", func() bool { return s.st.Servers()[1].Label == "Home" })
	if !marked() {
		t.Error("the mark went with a changed label")
	}
	save(1, func() { f.password.SetText("new-secret") })
	onMain(func() {
		list.startMove(list.rowFor(accountOf(s.st.Servers()[1])))
		list.stepMove(-1)
		list.commitMove()
	})
	eventually(t, "moved up", func() bool { return s.st.Servers()[0].Username == "Tester" })
	if !marked() {
		t.Error("the mark went with a changed password or place")
	}
	save(0, func() { f.user.SetText("Renamed") })
	eventually(t, "the name saved", func() bool { return s.st.Servers()[0].Username == "Renamed" })
	if !unmarked() {
		t.Error("the mark stayed on an entry with another name")
	}

	c1.drop()
	c2 := m.next(t)
	c2.waitSynced(t)
	c2.mu.Lock()
	user := c2.username
	c2.mu.Unlock()
	if user != "Tester" {
		t.Errorf("reconnected as %q, want the running connection's name", user)
	}
}

// walkButtons calls fn for every button below w.
func walkButtons(w gtk.Widgetter, fn func(*gtk.Button)) {
	if w == nil {
		return
	}
	if b, ok := w.(*gtk.Button); ok {
		fn(b)
	}
	for child := gtk.BaseWidget(w).FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		walkButtons(child, fn)
	}
}

// sameWidget reports whether a and b are the same widget.
func sameWidget(a, b gtk.Widgetter) bool {
	return coreglib.BaseObject(a).Native() == coreglib.BaseObject(b).Native()
}
