package connection

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/clicktest"
)

// focusIn reports whether the keyboard focus is on w or inside it.
func (x *managerFixture) focusIn(w gtk.Widgetter) (ok bool) {
	onMain(func() {
		if f := gtk.BaseWidget(x.dialog).Root().Focus(); f != nil {
			ok = sameWidget(f, w) || gtk.BaseWidget(f).IsAncestor(w)
		}
	})
	return ok
}

// With saved connections the Server Manager opens on their list, which
// scrolls only with the page; without any, and for a link, on the form,
// which then closes the dialog instead of going back. The focus is where
// one goes on.
func TestGTKManagerStartPage(t *testing.T) {
	needGTK(t)
	link := ui.ConnectRequest{Host: "127.0.0.1", Port: 9, Username: "x"}
	for _, tt := range []struct {
		name    string
		req     ui.ConnectRequest
		entries []settings.ServerEntry
		page    string
	}{
		{"saved", ui.ConnectRequest{}, []settings.ServerEntry{editA, editB}, listPageTag},
		{"none saved", ui.ConnectRequest{}, nil, formPageTag},
		{"link", link, []settings.ServerEntry{editA, editB}, formPageTag},
	} {
		x := openManagerFor(t, tt.req, tt.entries...)
		if got := x.shows(); got != tt.page {
			t.Errorf("%s: page %q, want %q", tt.name, got, tt.page)
		}
		var focus gtk.Widgetter = x.f.host
		if tt.page == listPageTag {
			focus = x.mgr.newRow
		}
		eventually(t, tt.name+": the focus where one goes on", func() bool { return x.focusIn(focus) })
		onMain(func() {
			if got := x.mgr.formClose.Visible(); got != (tt.page == formPageTag) {
				t.Errorf("%s: the form has a button to close: %v", tt.name, got)
			}
			for w := x.s.list.Parent(); w != nil && !sameWidget(w, x.s.scroll); w = gtk.BaseWidget(w).Parent() {
				if _, ok := w.(*gtk.ScrolledWindow); ok {
					t.Errorf("%s: the list scrolls in itself", tt.name)
				}
			}
		})
	}
}

// New Connection and Edit… open the form with the focus in the address;
// one can go back from there, and Enter presses its button only while it
// shows.
func TestGTKManagerFormAndBack(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	for _, open := range []func(){x.clickNew, func() { x.choose(t, editB) }} {
		if x.formShown().enter != "" {
			t.Error("Enter presses a button of the form while the list shows")
		}
		open()
		if got := x.shows(); got != formPageTag {
			t.Fatalf("page %q, want the form", got)
		}
		eventually(t, "the focus in the address", func() bool { return x.focusIn(x.f.host) })
		if got := x.formShown().enter; got != "Connect" {
			t.Errorf("Enter presses %q", got)
		}
		onMain(func() {
			if x.mgr.formClose.Visible() {
				t.Error("a button to close beside the one to go back")
			}
			if !x.mgr.nav.Pop() {
				t.Error("no way back from the form")
			}
		})
	}
	if got := x.shows(); got != listPageTag {
		t.Errorf("page %q after going back", got)
	}
}

// Where the window has the room, the form shows whole, without scrolling,
// also when it is opened from a short list.
func TestGTKFormShowsWhole(t *testing.T) {
	needGTK(t)
	x := openManager(t, editA)
	onMain(func() { x.c.win.(*adw.Window).SetDefaultSize(900, 1000) })
	x.clickNew()
	eventually(t, "the whole form", func() (ok bool) {
		onMain(func() {
			_, natural, _, _ := x.mgr.formPage.Measure(gtk.OrientationVertical, x.mgr.formPage.Width())
			ok = natural > 400 && x.mgr.formPage.Height() >= natural
		})
		return ok
	})
}

// Where the form opens with an address, the cursor stands behind it and
// nothing is selected, so that typing does not replace it.
func TestGTKAddressIsNotSelected(t *testing.T) {
	needGTK(t)
	link := ui.ConnectRequest{Host: "one.localhost", Port: 9, Username: "x"}
	saved := ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: editB.Username}
	for _, tt := range []struct {
		name string
		open func() *managerFixture
	}{
		{"edit", func() *managerFixture { x := openManager(t); x.choose(t, editB); return x }},
		{"edit again", func() *managerFixture {
			x := openManager(t)
			x.choose(t, editA)
			onMain(func() { x.mgr.nav.Pop() })
			x.choose(t, editB)
			return x
		}},
		{"link", func() *managerFixture { return openManagerFor(t, link, editB) }},
		{"link to a saved one", func() *managerFixture { return openManagerFor(t, saved, editB) }},
	} {
		x := tt.open()
		eventually(t, tt.name+": the focus in the address", func() bool { return x.focusIn(x.f.host) })
		time.Sleep(300 * time.Millisecond) // the page has come in
		onMain(func() {
			was := x.f.host.Text()
			if from, to, selected := x.f.host.SelectionBounds(); selected || x.f.host.Position() != len(was) {
				t.Errorf("%s: %d to %d selected, cursor at %d in %q", tt.name, from, to, x.f.host.Position(), was)
			}
			x.f.host.Delegate().Emit("insert-at-cursor", ".x") // as typing does
			if got := x.f.host.Text(); got != was+".x" {
				t.Errorf("%s: %q after typing, was %q", tt.name, got, was)
			}
		})
	}
}

// Connecting leaves the saved connections in the user's order: from the
// list, after editing, and by a link, each accepted by a server.
func TestGTKConnectingKeepsTheOrder(t *testing.T) {
	needGTK(t)
	for _, how := range []string{"list", "edit", "password", "link"} {
		m := startMurmur(t)
		e := testerAt(m, "Middle")
		want := []settings.ServerEntry{editA, e, editC}
		s := quickSession(t, want...)
		s.trust(t, m)
		x := &managerFixture{c: s.ctrl}
		onMain(func() {
			req := ui.ConnectRequest{}
			if how == "link" {
				req = ui.ConnectRequest{Host: e.Host, Port: e.Port, Username: e.Username}
			}
			x.dialog, x.mgr = s.ctrl.newManager(req)
			x.f, x.s = x.mgr.form, x.mgr.list
			x.dialog.Present(s.ctrl.win)
		})
		switch how {
		case "list":
			onMain(func() { x.s.rowFor(accountOf(e)).row.Activate() })
		case "edit", "password":
			x.choose(t, e)
			if how == "password" { // stored with the connection once accepted
				onMain(func() { x.f.password.SetText("secret") })
			}
			fallthrough
		case "link":
			x.click(connectButton)
		}
		c := m.next(t)
		c.waitSynced(t)
		s.waitConnected(t)
		// The accepted connection is stored a moment after it is shown.
		time.Sleep(200 * time.Millisecond)
		if got := x.servers(); !slices.Equal(got, want) {
			t.Errorf("%s: saved order %+v", how, got)
		}
		onMain(func() {
			_, again := s.ctrl.newManager(ui.ConnectRequest{})
			var got []settings.ServerEntry
			for _, r := range again.list.rows {
				got = append(got, r.entry)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: the list shows %+v", how, got)
			}
		})
	}
}

// The title of an empty username field names the one used then.
func TestGTKUsernameTitle(t *testing.T) {
	needGTK(t)
	x := openManagerFor(t, ui.ConnectRequest{})
	for _, tt := range [][2]string{{"", "Username (empty: “Murmel”)"}, {"a", "Username"}, {"", "Username (empty: “Murmel”)"}} {
		onMain(func() {
			x.f.user.SetText(tt[0])
			if got := x.f.user.Title(); got != tt[1] {
				t.Errorf("username %q: title %q, want %q", tt[0], got, tt[1])
			}
		})
	}
	if got := x.formShown().savedAs; got != "Will be saved as Murmel@address" {
		t.Errorf("without an address: %q", got)
	}
}

// The first connection saved: the list shows, with nothing to go back to,
// and the form opened from there has a way back.
func TestGTKFirstConnectionSavedShowsTheList(t *testing.T) {
	needGTK(t)
	x := openManagerFor(t, ui.ConnectRequest{})
	onMain(func() {
		x.f.host.SetText(editA.Host)
		x.f.port.SetValue(1)
		x.f.user.SetText("a")
	})
	x.click(saveButton)
	eventually(t, "the list", func() bool { return x.shows() == listPageTag })
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA}) {
		t.Errorf("saved %+v", s)
	}
	onMain(func() {
		if x.mgr.nav.Pop() {
			t.Error("a page behind the list")
		}
	})
	x.clickNew()
	onMain(func() {
		if x.f.host.Text() != "" || x.mgr.formClose.Visible() {
			t.Error("the form is not ready for another connection")
		}
	})
}

// A connection edited from the start page has no list to go back to: the
// dialog closes once it is saved.
func TestGTKSavingTheOnlyConnectionShownCloses(t *testing.T) {
	needGTK(t)
	c, _ := newPasswordTestController(t)
	c.settings.SetServers([]settings.ServerEntry{editA, editB})
	closed := false
	onMain(func() {
		f := c.editSaved(editB)
		d := c.win.(*adw.Window).VisibleDialog()
		d.ConnectClosed(func() { closed = true })
		if f.editing != editB || !f.hasEditing {
			t.Errorf("edits %+v", f.editing)
		}
		f.label.SetText("Bea")
		if b := findButton(d.Child(), "Save"); b != nil {
			b.Emit("clicked")
		} else {
			t.Error("no Save button")
		}
	})
	eventually(t, "the dialog closed", func() (ok bool) { onMain(func() { ok = closed }); return ok })
	if s := c.settings.Servers(); len(s) != 2 || s[1].Label != "Bea" {
		t.Errorf("saved %+v", s)
	}
}

// Someone who goes on to another connection while one is being saved stays
// there.
func TestGTKSavingDoesNotLeaveAnotherConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	onMain(func() {
		x.f.label.SetText("Bea")
		x.mgr.plain.Emit("clicked")
		x.mgr.nav.Pop()
		x.mgr.newRow.Activate()
	})
	eventually(t, "B saved", func() bool { return x.servers()[1].Label == "Bea" })
	onMain(func() {})
	if got := x.shows(); got != formPageTag {
		t.Errorf("page %q, want the form for the new connection", got)
	}
}

// A click on a saved connection connects to it; one on its handle, which
// drags it, does nothing.
func TestGTKClickOnASavedConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	started := make(chan struct{}, 4)
	bus.SubscribeCtx(t.Context(), x.c.appBus, func(bus.ConnectionStarting) { started <- struct{}{} })
	row := func() *adw.ActionRow { return x.s.rowFor(accountOf(editB)).row }
	clickOn(t, "the handle", func() gtk.Widgetter { return findImage(row(), "list-drag-handle-symbolic") })
	waitFrames(t, x.dialog)
	time.Sleep(200 * time.Millisecond) // longer than a click takes to connect
	select {
	case <-started:
		t.Fatal("a click on the handle connects")
	default:
	}
	clickOn(t, "the name", func() gtk.Widgetter { return labelOf(row(), "Bee") })
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("a click on the row does not connect")
	}
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("the list changed: %+v", s)
	}
}

// standsStill waits until the widget stands still on screen and returns its
// middle there.
func standsStill(t *testing.T, name string, widget func() gtk.Widgetter) (px, py int) {
	t.Helper()
	eventually(t, name+" on screen", func() (ok bool) {
		onMain(func() {
			var nx, ny int
			nx, ny, ok = clicktest.Center(widget())
			ok = ok && nx == px && ny == py
			px, py = nx, ny
		})
		time.Sleep(50 * time.Millisecond)
		return ok
	})
	return px, py
}

// clickOn clicks the widget once it stands still on screen.
func clickOn(t *testing.T, name string, widget func() gtk.Widgetter) {
	t.Helper()
	if err := clicktest.Click(standsStill(t, name, widget)); err != nil {
		t.Fatal(err)
	}
}

// findImage returns the image below w that shows the icon name.
func findImage(w gtk.Widgetter, name string) *gtk.Image {
	if i, ok := w.(*gtk.Image); ok && i.IconName() == name {
		return i
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if i := findImage(c, name); i != nil {
			return i
		}
	}
	return nil
}

// A link's page says so; a connection to change after a failure is called
// what it is.
func TestGTKLinkTitle(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name string
		open func(*Controller, ui.ConnectRequest)
		user string
		want string
	}{
		{"link", (*Controller).OnConnectRequest, "x", "Open Link"},
		{"link to a saved one", (*Controller).OnConnectRequest, "b", "Bee"},
		{"failed", (*Controller).changeConnection, "x", "New Connection"},
	} {
		c, _ := newPasswordTestController(t)
		c.settings.SetServers([]settings.ServerEntry{editB})
		onMain(func() {
			tt.open(c, ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: tt.user})
			d := c.win.(*adw.Window).VisibleDialog()
			if d == nil || formTitle(d.Child()) != tt.want {
				t.Errorf("%s: no title %q", tt.name, tt.want)
			}
		})
	}
}

// formTitle is the title of the Server Manager's form in w, "" unless the
// form is the page that shows.
func formTitle(w gtk.Widgetter) string {
	if nav, ok := w.(*adw.NavigationView); ok {
		if nav.VisiblePageTag() != formPageTag {
			return ""
		}
		return nav.VisiblePage().Title()
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if t := formTitle(c); t != "" {
			return t
		}
	}
	return ""
}
