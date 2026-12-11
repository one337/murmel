package connection

import (
	"net"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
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
		x.dialog, x.f, x.s = c.newConnectDialog(ui.ConnectRequest{})
		x.dialog.Present(c.win)
	})
	return x
}

// choose activates the row of e, as a click on it does.
func (x *managerFixture) choose(t *testing.T, e settings.ServerEntry) {
	t.Helper()
	onMain(func() {
		r := x.s.rowFor(accountOf(e))
		if r == nil {
			t.Errorf("no row for %s", e.Name)
			return
		}
		r.row.Activate()
	})
}

func (x *managerFixture) click(b func(x *managerFixture) *gtk.Button) {
	onMain(func() { b(x).Emit("clicked") })
}

func saveButton(x *managerFixture) *gtk.Button { return x.f.bar.saveBtn }
func newButton(x *managerFixture) *gtk.Button  { return x.f.bar.newBtn }
func connectButton(x *managerFixture) *gtk.Button {
	return x.dialog.DefaultWidget().(*gtk.Button)
}

func (x *managerFixture) servers() []settings.ServerEntry { return x.c.settings.Servers() }

// Save changes the chosen connection in its place, without connecting;
// the form goes on editing it.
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
		if r == nil || r.row.Title() != "Bee West" || !r.row.HasCSSClass("editing") ||
			!gtk.TestAccessibleHasProperty(r.row, gtk.AccessiblePropertyDescription) {
			t.Error("the changed row is not shown as the one being edited")
		}
		if x.s.rowFor(accountOf(editB)) != nil {
			t.Error("the row of the old address is still there")
		}
		if got := x.f.bar.row.Title(); got != "Editing “Bee West”" {
			t.Errorf("bar says %q", got)
		}
	})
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
		if got := x.f.bar.row.Title(); got != "Editing “Bee”" {
			t.Errorf("bar says %q, want B still being edited", got)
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

// Without a chosen connection, Save adds a new one at the end, with its
// password stored at once; the form then edits it.
func TestGTKSaveAddsANewConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	onMain(func() {
		if got := x.f.bar.row.Title(); got != "New connection" {
			t.Errorf("bar says %q", got)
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
		if got := x.f.bar.row.Title(); got != "Editing “d@127.0.0.1:5”" {
			t.Errorf("bar says %q", got)
		}
		if r := x.s.rowFor(accountOf(d)); r == nil || !r.row.HasCSSClass("editing") {
			t.Error("the new row is not shown as the one being edited")
		}
	})
}

// New ends editing: the form is empty, no row is marked, the bar says New
// connection.
func TestGTKNewEndsEditing(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	x.click(newButton)
	onMain(func() {
		if x.f.host.Text() != "" || x.f.label.Text() != "" || x.f.user.Text() != "" {
			t.Error("the form still holds B")
		}
		if x.f.bar.row.Title() != "New connection" || x.f.bar.newBtn.IsVisible() {
			t.Error("the bar does not say New connection")
		}
		for _, r := range x.s.rows {
			if r.row.HasCSSClass("editing") {
				t.Errorf("row %s still marked", r.entry.Name)
			}
		}
	})
}

// Forgetting the connection being edited ends editing; the form keeps
// what it shows.
func TestGTKForgetTheEditedConnectionEndsEditing(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	onMain(func() {
		if r := x.s.rowFor(accountOf(editB)); r != nil {
			rowMenu(r).ActivateAction("saved.forget", nil)
		}
	})
	eventually(t, "B forgotten", func() bool { return len(x.servers()) == 2 })
	onMain(func() {
		if x.f.bar.row.Title() != "New connection" || x.f.hasEditing {
			t.Error("still editing a forgotten connection")
		}
		if x.f.host.Text() != editB.Host {
			t.Error("the form lost what it showed")
		}
	})
}

// Connect while editing changes the connection in its place, unless Save
// Connection is off: then it connects once and leaves the entry as it was.
func TestGTKConnectWhileEditingReplacesInPlace(t *testing.T) {
	needGTK(t)
	for _, keep := range []bool{true, false} {
		x := openManager(t)
		x.choose(t, editB)
		onMain(func() {
			x.f.label.SetText("Bee West")
			x.f.port.SetValue(4)
			x.f.saveRow.SetActive(keep)
		})
		x.click(connectButton)
		want := []settings.ServerEntry{editA, editB, editC}
		if keep {
			changed := editB
			changed.Label, changed.Port, changed.Name = "Bee West", 4, "b@127.0.0.1:4"
			want[1] = changed
			eventually(t, "B changed in its place", func() bool { return slices.Equal(x.servers(), want) })
			continue
		}
		onMain(func() {}) // let the click run
		if s := x.servers(); !slices.Equal(s, want) {
			t.Errorf("Save Connection off: saved %+v, want unchanged", s)
		}
	}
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

// The narrow dialog keeps the bar to one line (the explanation only for
// screen readers) and shows Cancel as an ×.
func TestGTKNarrowManager(t *testing.T) {
	needGTK(t)
	catchWarnings(t, "does not have a minimum size")
	x := openManager(t)
	x.choose(t, editB)
	check := func(narrow bool) {
		t.Helper()
		var cancelText, cancelIcon *gtk.Button
		walkButtons(x.dialog.Child(), func(b *gtk.Button) {
			switch {
			case b.Label() == "Cancel":
				cancelText = b
			case b.IconName() == "window-close-symbolic":
				cancelIcon = b
			}
		})
		if cancelText == nil || cancelIcon == nil {
			t.Error("Cancel buttons not found")
			return
		}
		if cancelText.IsVisible() == narrow || cancelIcon.IsVisible() != narrow {
			t.Errorf("narrow %v: text Cancel %v, × %v", narrow, cancelText.IsVisible(), cancelIcon.IsVisible())
		}
		if sub := x.f.bar.row.Subtitle(); (sub == "") != narrow {
			t.Errorf("narrow %v: bar subtitle %q", narrow, sub)
		}
		b := x.f.bar
		// Screen readers hear the whole title, also while it shows
		// shortened: the row has its own label, not that of the title.
		if !gtk.TestAccessibleHasProperty(b.row, gtk.AccessiblePropertyLabel) ||
			gtk.TestAccessibleHasRelation(b.row, gtk.AccessibleRelationLabelledBy) {
			t.Errorf("narrow %v: the bar is not named by its whole title", narrow)
		}
		// Narrow, only the name (the row shortens it); wide the whole
		// title. The pencil stays left of the text in both.
		want := "Editing “Bee”"
		if narrow {
			want = "Bee"
		}
		if got := b.row.Title(); got != want {
			t.Errorf("narrow %v: bar title %q, want %q", narrow, got, want)
		}
		if p, ok := b.icon.ComputePoint(b.row, graphene.NewPointAlloc()); !ok || p.X() > 40 {
			t.Errorf("narrow %v: pencil not at the start of the bar (x %v)", narrow, p.X())
		}
	}
	setWidth := func(w int) {
		onMain(func() { x.dialog.SetContentWidth(w) })
		waitFrames(t, x.dialog)
	}
	setWidth(360)
	onMain(func() { check(true) })
	setWidth(connectDialogWidth)
	onMain(func() { check(false) })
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
	onMain(func() {
		dialog, form, l := s.ctrl.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(s.ctrl.win)
		f, list = form, l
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
	save := func(change func()) {
		onMain(func() {
			r := list.rowFor(accountOf(s.st.Servers()[1]))
			r.row.Activate()
			change()
			f.bar.saveBtn.Emit("clicked")
		})
	}
	save(func() { f.label.SetText("Home") })
	eventually(t, "the label saved", func() bool { return s.st.Servers()[1].Label == "Home" })
	if !marked() {
		t.Error("the mark went with a changed label")
	}
	save(func() { f.password.SetText("new-secret") })
	onMain(func() {
		rowMenu(list.rowFor(accountOf(s.st.Servers()[1]))).ActivateAction("saved.up", nil)
	})
	eventually(t, "moved up", func() bool { return s.st.Servers()[0].Username == "Tester" })
	if !marked() {
		t.Error("the mark went with a changed password or place")
	}
	onMain(func() {
		r := list.rowFor(accountOf(s.st.Servers()[0]))
		r.row.Activate()
		f.user.SetText("Renamed")
		f.bar.saveBtn.Emit("clicked")
	})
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

// The row being edited looks like the others apart from its highlight (no
// extra icon moving its status); screen readers hear that it is being
// edited, and only while it is.
func TestGTKEditedRowLooksLikeTheOthers(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	icons := func(r *savedRow) []string {
		var names []string
		walkImages(r.row, func(img *gtk.Image) {
			if img.IsVisible() && img.IconName() != "" {
				names = append(names, img.IconName())
			}
		})
		return names
	}
	onMain(func() {
		edited, other := x.s.rowFor(accountOf(editB)), x.s.rowFor(accountOf(editC))
		if got, want := icons(edited), icons(other); !slices.Equal(got, want) {
			t.Errorf("edited row shows icons %q, the others %q", got, want)
		}
		if !gtk.TestAccessibleHasProperty(edited.row, gtk.AccessiblePropertyDescription) ||
			gtk.TestAccessibleHasRelation(edited.row, gtk.AccessibleRelationDescribedBy) {
			t.Error("screen readers do not hear that the row is being edited")
		}
		if gtk.TestAccessibleHasProperty(other.row, gtk.AccessiblePropertyDescription) {
			t.Error("a row not being edited says it is")
		}
	})
	x.click(newButton)
	onMain(func() {
		if gtk.TestAccessibleHasProperty(x.s.rowFor(accountOf(editB)).row, gtk.AccessiblePropertyDescription) {
			t.Error("the row still says it is being edited after New")
		}
	})
}

// walkImages calls fn for every image below w.
func walkImages(w gtk.Widgetter, fn func(*gtk.Image)) {
	if w == nil {
		return
	}
	if img, ok := w.(*gtk.Image); ok {
		fn(img)
	}
	for child := gtk.BaseWidget(w).FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		walkImages(child, fn)
	}
}
