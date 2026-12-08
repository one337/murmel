package connection

import (
	"slices"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// conflictShown reports what the form and the bar show about a conflict.
type conflictShown struct {
	barTitle, barSubtitle string
	saveSensitive         bool
	buttonsOwnLine        bool
	switchActive          bool
	switchSensitive       bool
	switchSubtitle        string
	note                  string // "" when hidden
	hostError, portError  bool
	userError             bool
}

func (x *managerFixture) conflictShown() conflictShown {
	var c conflictShown
	onMain(func() {
		b, f := x.f.bar, x.f
		c = conflictShown{
			barTitle: b.row.Title(), barSubtitle: b.row.Subtitle(),
			saveSensitive:  b.saveBtn.IsSensitive(),
			buttonsOwnLine: b.btnRow.IsVisible() && b.buttons.IsAncestor(b.btnRow),
			switchActive:   f.saveRow.Active(), switchSensitive: f.saveRow.IsSensitive(),
			switchSubtitle: f.saveRow.Subtitle(),
			hostError:      f.host.HasCSSClass("error"), portError: f.port.HasCSSClass("error"),
			userError: f.user.HasCSSClass("error"),
		}
		if f.conflictNote.IsVisible() {
			c.note = f.conflictNote.Text()
		}
	})
	return c
}

// Changing the edited connection to the address and username of another
// one: Save is not possible, the bar and the form say why, and Connect
// connects once without saving.
func TestGTKConflictWhileEditing(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editB)
	onMain(func() {
		x.f.port.SetValue(3)
		x.f.user.SetText("c")
	})
	got := x.conflictShown()
	want := conflictShown{
		barTitle: "Can’t save", barSubtitle: "You can connect, but your changes won’t be saved.",
		saveSensitive: false, buttonsOwnLine: true,
		switchActive: false, switchSensitive: false,
		switchSubtitle: "Not possible: address and username are already saved",
		note:           "Another saved connection already uses this address and username: c@127.0.0.1:3.",
		// The port and the username were changed into C's; the address
		// was B's already.
		hostError: false, portError: true, userError: true,
	}
	if got != want {
		t.Errorf("conflict shown as\n%+v\nwant\n%+v", got, want)
	}
	x.click(connectButton)
	onMain(func() {})
	if s := x.servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("saved %+v after Connect, want unchanged", s)
	}
}

// A new connection with a saved address and username cannot be saved
// either; New is not offered (there is nothing to leave).
func TestGTKConflictForANewConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	onMain(func() {
		x.f.host.SetText(editA.Host)
		x.f.port.SetValue(float64(editA.Port))
		x.f.user.SetText(editA.Username)
	})
	got := x.conflictShown()
	if got.barTitle != "Can’t save" || got.barSubtitle != "You can connect, but the connection won’t be saved." ||
		got.saveSensitive || got.switchActive || !strings.HasSuffix(got.note, ": a@127.0.0.1:1.") ||
		!got.hostError || !got.portError || !got.userError {
		t.Errorf("conflict shown as %+v", got)
	}
	onMain(func() {
		if x.f.bar.newBtn.IsVisible() {
			t.Error("New offered for a new connection")
		}
	})
}

// Once the conflict is gone, everything is as before it, also a Save
// Connection switch the user had turned off.
func TestGTKConflictGoneRestoresTheForm(t *testing.T) {
	needGTK(t)
	for _, before := range []bool{true, false} {
		x := openManager(t)
		x.choose(t, editB)
		onMain(func() {
			x.f.saveRow.SetActive(before)
			x.f.port.SetValue(3)
			x.f.user.SetText("c")
		})
		onMain(func() { x.f.user.SetText("b") })
		got := x.conflictShown()
		if got.barTitle != "Editing “Bee”" || !got.saveSensitive || got.buttonsOwnLine ||
			got.switchActive != before || !got.switchSensitive || strings.HasPrefix(got.switchSubtitle, "Not possible") ||
			got.note != "" || got.hostError || got.portError || got.userError {
			t.Errorf("switch on before %v: after the conflict %+v", before, got)
		}
	}
}

// The edited connection itself is no conflict, nor is choosing it again.
func TestGTKNoConflictWithTheEditedConnection(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.choose(t, editC)
	x.choose(t, editB)
	if got := x.conflictShown(); got.barTitle != "Editing “Bee”" || !got.saveSensitive || got.note != "" {
		t.Errorf("shown as %+v", got)
	}
}

// A narrow dialog shows the conflict's explanation too (two lines).
func TestGTKConflictInANarrowManager(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	onMain(func() { x.dialog.SetContentWidth(360) })
	waitFrames(t, x.dialog)
	x.choose(t, editB)
	onMain(func() {
		x.f.port.SetValue(3)
		x.f.user.SetText("c")
	})
	if got := x.conflictShown(); got.barSubtitle == "" || !got.buttonsOwnLine {
		t.Errorf("narrow conflict shown as %+v", got)
	}
}

// A mumble:// link to a saved account edits that entry: no conflict, and
// connecting keeps the entry in its place.
func TestGTKLinkToASavedConnectionEditsIt(t *testing.T) {
	needGTK(t)
	c, _ := newPasswordTestController(t)
	c.settings.SetServers([]settings.ServerEntry{editA, editB, editC})
	var x managerFixture
	x.c = c
	onMain(func() {
		x.dialog, x.f, x.s = c.newConnectDialog(ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: editB.Username})
		x.dialog.Present(c.win)
	})
	if got := x.conflictShown(); got.barTitle != "Editing “Bee”" || got.note != "" || !got.switchActive {
		t.Errorf("link shown as %+v", got)
	}
	x.click(connectButton)
	eventually(t, "the entry kept in its place", func() bool {
		return slices.Equal(c.settings.Servers(), []settings.ServerEntry{editA, editB, editC})
	})
}

// Only the changed field shows as wrong when it alone makes the conflict.
func TestGTKConflictMarksTheChangedField(t *testing.T) {
	needGTK(t)
	b2 := settings.ServerEntry{Name: "bea@127.0.0.1:2", Host: "127.0.0.1", Port: 2, Username: "bea"}
	x := openManager(t, editA, editB, b2)
	x.choose(t, editB)
	onMain(func() { x.f.user.SetText("bea") })
	if got := x.conflictShown(); got.hostError || got.portError || !got.userError || got.barTitle != "Can’t save" {
		t.Errorf("username changed into another's: %+v", got)
	}
}
