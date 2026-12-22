package connection

import (
	"slices"
	"testing"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// formShown is what the form's page shows about saving.
type formShown struct {
	title            string
	plain, suggested string // the buttons' labels
	plainOn, suggOn  bool
	enter            string // the button Enter presses
	note, savedAs    string // "" when hidden
	marked           bool   // a field shows as wrong
}

func (x *managerFixture) formShown() formShown {
	var s formShown
	onMain(func() {
		m, f := x.mgr, x.mgr.form
		s = formShown{
			title: m.formPage.Title(),
			plain: m.plain.Label(), suggested: m.suggested.Label(),
			plainOn: m.plain.IsSensitive(), suggOn: m.suggested.IsSensitive(),
			marked: f.host.HasCSSClass("error") || f.port.HasCSSClass("error") || f.user.HasCSSClass("error"),
		}
		switch {
		case x.dialog.DefaultWidget() == nil:
		case sameWidget(x.dialog.DefaultWidget(), m.plain):
			s.enter = s.plain
		case sameWidget(x.dialog.DefaultWidget(), m.suggested):
			s.enter = s.suggested
		}
		if f.conflictNote.IsVisible() {
			s.note = f.conflictNote.Text()
		}
		if m.savedAs.IsVisible() {
			s.savedAs = m.savedAs.Text()
		}
	})
	return s
}

// openManagerFor opens the Server Manager for req, as a link does.
func openManagerFor(t *testing.T, req ui.ConnectRequest, entries ...settings.ServerEntry) *managerFixture {
	t.Helper()
	c, m := newPasswordTestController(t)
	c.settings.SetServers(entries)
	x := &managerFixture{c: c, m: m}
	onMain(func() {
		x.dialog, x.mgr = c.newManager(req)
		x.f, x.s = x.mgr.form, x.mgr.list
		x.dialog.Present(c.win)
	})
	return x
}

const alreadyC = "Already saved: c@127.0.0.1:3. You can connect, but nothing will be saved."

// Changing the edited connection to the address and username of another
// one: a plain note says so, Save is not possible, and Connect connects
// without saving. Once that is over, everything is as before.
func TestGTKConflictWhileEditing(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	before := formShown{title: "Bee", plain: "Save", suggested: "Connect", plainOn: true, suggOn: true, enter: "Connect",
		savedAs: "Will be saved as b@127.0.0.1:2"}
	if got := x.formShown(); got != before {
		t.Errorf("editing shows\n%+v\nwant\n%+v", got, before)
	}
	conflict := func() {
		onMain(func() {
			x.f.port.SetValue(3)
			x.f.user.SetText("c")
		})
	}
	conflict()
	want := before
	want.plainOn, want.note, want.savedAs = false, alreadyC, ""
	if got := x.formShown(); got != want {
		t.Errorf("conflict shows\n%+v\nwant\n%+v", got, want)
	}
	onMain(func() {
		x.f.port.SetValue(2)
		x.f.user.SetText("b")
	})
	if got := x.formShown(); got != before {
		t.Errorf("after the conflict\n%+v\nwant\n%+v", got, before)
	}
	conflict()
	x.click(connectButton)
	onMain(func() {})
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("saved %+v after Connect, want unchanged", s)
	}
}

// A new connection with a saved address and username cannot be saved
// either; that goes for the name filled in as well.
func TestGTKConflictForANewConnection(t *testing.T) {
	needGTK(t)
	unnamed := settings.ServerEntry{Name: "Murmel@127.0.0.1:3", Host: "127.0.0.1", Port: 3, Username: "Murmel"}
	x := openManager(t, editA, editC, unnamed)
	x.clickNew()
	onMain(func() {
		x.f.host.SetText(editC.Host)
		x.f.port.SetValue(float64(editC.Port))
		x.f.user.SetText(editC.Username)
	})
	if got := x.formShown(); got.note != alreadyC || got.plainOn || !got.suggOn || got.marked || got.title != "New Connection" {
		t.Errorf("conflict shown as %+v", got)
	}
	onMain(func() { x.f.user.SetText("Murmel") })
	if got := x.formShown(); got.note != "Already saved: Murmel@127.0.0.1:3. You can connect, but nothing will be saved." || got.plainOn {
		t.Errorf("conflict with the name filled in shown as %+v", got)
	}
}

// Connecting with a new connection that has a saved one's address and
// username leaves that one as it is, with its label and password.
func TestGTKConflictLeavesTheSavedConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	if err := x.m.Save(accountOf(editB), "bee-secret"); err != nil {
		t.Fatal(err)
	}
	x.clickNew()
	onMain(func() {
		x.f.host.SetText(editB.Host)
		x.f.port.SetValue(float64(editB.Port))
		x.f.user.SetText(editB.Username)
		x.f.password.SetText("another")
	})
	x.click(connectButton)
	onMain(func() {})
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("saved %+v, want unchanged", s)
	}
	if pw, _ := x.m.stored(accountOf(editB)); pw != "bee-secret" {
		t.Errorf("password %q, want it unchanged", pw)
	}
}

// The edited connection itself is no conflict, nor is choosing it again.
func TestGTKNoConflictWithTheEditedConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editC)
	onMain(func() { x.mgr.nav.Pop() })
	x.choose(t, editB)
	if got := x.formShown(); got.title != "Bee" || !got.plainOn || got.note != "" {
		t.Errorf("shown as %+v", got)
	}
}

// A mumble:// link to a saved account edits that entry: no conflict, and
// connecting keeps the entry in its place.
func TestGTKLinkToASavedConnectionEditsIt(t *testing.T) {
	needGTK(t)
	x := openManagerFor(t, ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: editB.Username}, editA, editB, editC)
	if got := x.formShown(); got.title != "Bee" || got.note != "" || got.plain != "Save" || got.suggested != "Connect" {
		t.Errorf("link shown as %+v", got)
	}
	x.click(connectButton)
	eventually(t, "the entry kept in its place", func() bool {
		return slices.Equal(x.servers(), []settings.ServerEntry{editA, editB, editC})
	})
}

// For a link to a server that is not saved, one can connect only, or save
// as well; Enter does the latter. Where the link's address and username
// are changed into saved ones, only connecting is left.
func TestGTKLinkOffersBothWays(t *testing.T) {
	needGTK(t)
	req := ui.ConnectRequest{Host: "127.0.0.1", Port: 9, Username: "x"}
	linked := settings.ServerEntry{Name: "x@127.0.0.1:9", Host: "127.0.0.1", Port: 9, Username: "x"}
	x := openManagerFor(t, req, editA)
	want := formShown{title: "New Connection", plain: "Connect Only", suggested: "Save and Connect", plainOn: true, suggOn: true,
		enter: "Save and Connect", savedAs: "Will be saved as x@127.0.0.1:9"}
	if got := x.formShown(); got != want {
		t.Errorf("link shows\n%+v\nwant\n%+v", got, want)
	}
	onMain(func() {
		x.f.port.SetValue(1)
		x.f.user.SetText("a")
	})
	if got := x.formShown(); !got.plainOn || got.suggOn || got.enter != "Connect Only" || got.note == "" || got.savedAs != "" {
		t.Errorf("conflict shown as %+v", got)
	}

	x = openManagerFor(t, req, editA)
	x.click(saveButton) // Connect Only
	onMain(func() {})
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA}) {
		t.Errorf("Connect Only saved %+v", s)
	}
	x = openManagerFor(t, req, editA)
	x.click(connectButton) // Save and Connect
	eventually(t, "the link saved", func() bool { return slices.Equal(x.servers(), []settings.ServerEntry{editA, linked}) })
}
