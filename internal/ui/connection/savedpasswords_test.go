package connection

import (
	"slices"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/secrets"
)

// passwordFixture is the open dialog with the saved passwords.
type passwordFixture struct {
	c      *Controller
	m      *memStore
	dialog *adw.Dialog
	p      *passwordPage
}

// pwEntry has a label that is no markup.
var pwEntry = settings.ServerEntry{Name: "b@127.0.0.1:2", Host: "127.0.0.1", Port: 2, Username: "b", Label: "Bee & <Co>"}

func noted(note string, p secrets.ChannelPassword) secrets.ChannelPassword {
	p.Note = note
	return p
}

// openPasswords opens the dialog on the passwords of A (server and
// channel), pwEntry (server and channels) and C (none).
func openPasswords(t *testing.T, channels ...secrets.ChannelPassword) *passwordFixture {
	t.Helper()
	x := closedPasswords(t, channels...)
	x.open()
	x.waitShown(t)
	return x
}

func closedPasswords(t *testing.T, channels ...secrets.ChannelPassword) *passwordFixture {
	t.Helper()
	c, _ := newPasswordTestController(t)
	c.settings.SetServers([]settings.ServerEntry{editA, pwEntry, editC})
	m := &memStore{
		pw: map[secrets.Key]string{accountOf(editA): "server-a", accountOf(pwEntry): "server-b"},
		channels: map[secrets.Key][]secrets.ChannelPassword{
			accountOf(editA): {chpw("channel-a", "VIP")}, accountOf(pwEntry): channels,
		},
	}
	c.passwords = connPasswords{m, c}
	return &passwordFixture{c: c, m: m}
}

func (x *passwordFixture) open() {
	onMain(func() {
		x.dialog, x.p = x.c.newPasswordDialog()
		x.dialog.Present(x.c.win)
	})
}

func (x *passwordFixture) waitShown(t *testing.T) {
	t.Helper()
	eventually(t, "the passwords", func() (ok bool) {
		onMain(func() { ok = len(x.p.sections) > 0 && x.p.sections[0].list.Mapped() })
		return ok
	})
}

// rows are the rows of the section at i, as title|subtitle; one with a
// warning starts with "!".
func (x *passwordFixture) rows(i int) (rows []string) {
	onMain(func() {
		for c := x.p.sections[i].list.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			switch r := c.(type) {
			case *adw.ActionRow:
				text := r.Title() + "|" + r.Subtitle()
				if w := findImage(r, "dialog-warning-symbolic"); w != nil && w.Visible() {
					text = "!" + text
				}
				rows = append(rows, text)
			case *adw.ButtonRow:
				rows = append(rows, r.Title())
			}
		}
	})
	return rows
}

func (x *passwordFixture) waitRows(t *testing.T, i int, want ...string) {
	t.Helper()
	want = append(want, "Add Channel Password")
	var got []string
	for range 500 {
		if got = x.rows(i); slices.Equal(got, want) {
			return
		}
		waitFrames(t, x.dialog)
	}
	t.Fatalf("section %d shows\n%q, want\n%q", i, got, want)
}

// row is the row called title in the section of pwEntry.
func (x *passwordFixture) row(t *testing.T, title string) (row *passwordRow) {
	t.Helper()
	onMain(func() {
		for _, r := range x.p.sections[1].rows {
			if r.row.Title() == title {
				row = r
			}
		}
	})
	if row == nil {
		t.Fatalf("no row %q", title)
	}
	return row
}

// press clicks the button with this tooltip in r.
func (x *passwordFixture) press(t *testing.T, r *passwordRow, tooltip string) {
	t.Helper()
	onMain(func() {
		if b := buttonWithTooltip(r.row, tooltip); b != nil {
			b.Emit("clicked")
		} else {
			t.Errorf("no button %q", tooltip)
		}
	})
}

func (x *passwordFixture) window() *adw.Window { return x.c.win.(*adw.Window) }

// ask activates row and returns the prompt that opens, with its fields.
func (x *passwordFixture) ask(t *testing.T, row gtk.Widgetter) (alert *adw.AlertDialog, pw *adw.PasswordEntryRow, note *adw.EntryRow) {
	t.Helper()
	onMain(func() { gtk.BaseWidget(row).Activate() })
	eventually(t, "the prompt", func() bool {
		onMain(func() { alert, _ = x.window().VisibleDialog().Cast().(*adw.AlertDialog) })
		return alert != nil
	})
	onMain(func() {
		pw = findPasswordEntry(alert)
		note = entryRowTitled(alert.ExtraChild(), "Note (optional), e.g. the channel")
	})
	return alert, pw, note
}

// promptButton is the button of a prompt with this label.
func promptButton(alert *adw.AlertDialog, label string) (button *gtk.Button) {
	walkButtons(alert.Child(), func(b *gtk.Button) {
		if strings.ReplaceAll(b.Label(), "_", "") == label {
			button = b
		}
	})
	return button
}

// answer fills in the prompt and presses button.
func (x *passwordFixture) answer(t *testing.T, row gtk.Widgetter, password, note, button string) {
	t.Helper()
	alert, pwRow, noteRow := x.ask(t, row)
	onMain(func() {
		pwRow.SetText(password)
		if noteRow != nil {
			noteRow.SetText(note)
		}
		b := promptButton(alert, button)
		if b == nil || !b.Sensitive() {
			t.Errorf("no %q to press", button)
			return
		}
		b.Emit("clicked")
	})
	eventually(t, "the prompt to go", func() (ok bool) {
		onMain(func() { _, open := x.window().VisibleDialog().Cast().(*adw.AlertDialog); ok = !open })
		return ok
	})
}

// says waits for a toast with text; with button it presses that.
func (x *passwordFixture) says(t *testing.T, text, button string) {
	t.Helper()
	eventually(t, "the dialog to say "+text, func() (ok bool) {
		onMain(func() { ok = hasLabel(x.dialog.Child(), text) })
		return ok
	})
	if button == "" {
		return
	}
	onMain(func() {
		if b := findButton(x.dialog.Child(), button); b != nil {
			b.Emit("clicked")
		} else {
			t.Errorf("no button %q", button)
		}
	})
}

// keeps fails unless pwEntry has these passwords, and A its own.
func (x *passwordFixture) keeps(t *testing.T, server string, channels ...secrets.ChannelPassword) {
	t.Helper()
	same := func(a, b []secrets.ChannelPassword) bool {
		return sameKept(a, b) && slices.EqualFunc(a, b, func(x, y secrets.ChannelPassword) bool { return x.Note == y.Note })
	}
	pw, _ := x.m.stored(accountOf(pwEntry))
	if got := x.m.kept(accountOf(pwEntry)); pw != server || !same(got, channels) {
		t.Errorf("kept: server password %q, channel passwords %+v, want %q, %+v", pw, got, server, channels)
	}
	pw, _ = x.m.stored(accountOf(editA))
	if got := x.m.kept(accountOf(editA)); pw != "server-a" || !same(got, []secrets.ChannelPassword{chpw("channel-a", "VIP")}) {
		t.Errorf("another connection has %q, %+v", pw, got)
	}
}

func (m *memStore) writeCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.writes
}

// showsText reports whether a label below w shows text, markup applied.
func showsText(w gtk.Widgetter, text string) bool {
	if l, ok := w.(*gtk.Label); ok && l.Text() == text {
		return true
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if showsText(c, text) {
			return true
		}
	}
	return false
}

const dots = "|••••••"

// Each saved connection has a section with its passwords, which are hidden
// until the user looks at one.
func TestGTKSavedPasswords(t *testing.T) {
	needGTK(t)
	x := openPasswords(t, chpw("one", "VIP"), chpw("two", "Den", "Office", "Bar & <Co>"), chpw("three"), noted("Club", chpw("four", "VIP")))
	x.waitRows(t, 0, "Server Password"+dots, "Channel VIP"+dots)
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP"+dots, "Channels Den, Office and Bar & <Co>"+dots, "Channel Password"+dots, "Club"+dots)
	x.waitRows(t, 2)
	onMain(func() {
		for i, want := range [][2]string{{"127.0.0.1", "a@127.0.0.1:1"}, {"Bee & <Co>", "b@127.0.0.1:2"}} {
			for _, text := range want {
				if !showsText(x.p.sections[i].group, text) {
					t.Errorf("section %d does not say %q: title %q", i, text, x.p.sections[i].group.Title())
				}
			}
		}
	})
	many := x.row(t, "Channels Den, Office and Bar & <Co>")
	onMain(func() {
		if !showsText(many.row, "Channels Den, Office and Bar & <Co>") {
			t.Error("the row takes the names as markup")
		}
		if findImage(many.row, "dialog-warning-symbolic") != nil {
			t.Error("room for a warning where there is none")
		}
	})
	r := x.row(t, "Channel VIP")
	x.press(t, r, "Show password")
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP|one", "Channels Den, Office and Bar & <Co>"+dots, "Channel Password"+dots, "Club"+dots)
	x.press(t, r, "Hide password")
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP"+dots, "Channels Den, Office and Bar & <Co>"+dots, "Channel Password"+dots, "Club"+dots)
	if n := x.m.writeCount(); n != 0 {
		t.Errorf("looking wrote %d times", n)
	}
}

// A click on the server password changes that one alone; cancelled or
// unchanged, nothing is written.
func TestGTKEditSavedServerPassword(t *testing.T) {
	needGTK(t)
	x := openPasswords(t, chpw("one", "VIP"))
	r := x.row(t, "Server Password")
	alert, pw, note := x.ask(t, r.row)
	onMain(func() {
		if alert.Heading() != "Edit Server Password" || pw.Text() != "server-b" || note != nil {
			t.Errorf("the prompt %q holds %q, note %v", alert.Heading(), pw.Text(), note != nil)
		}
		pw.SetText("")
		if promptButton(alert, "Save").Sensitive() {
			t.Error("no password can be saved")
		}
	})
	onMain(func() { alert.ForceClose() })
	x.answer(t, r.row, "other", "", "Cancel")
	x.answer(t, r.row, "server-b", "", "Save")
	if n := x.m.writeCount(); n != 0 {
		t.Errorf("wrote %d times without a change", n)
	}
	x.answer(t, r.row, "new", "", "Save")
	eventually(t, "the new password", func() bool { pw, _ := x.m.stored(accountOf(pwEntry)); return pw == "new" })
	x.keeps(t, "new", chpw("one", "VIP"))
	x.press(t, r, "Show password")
	x.waitRows(t, 1, "Server Password|new", "Channel VIP"+dots)
}

// A channel password and its note change; the row stays the same one. The
// note starts as what the row is called.
func TestGTKEditSavedChannelPassword(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name, row, note string // the row, and its note at first
		password, typed string
		want            []secrets.ChannelPassword
		title           string
		rows, unwritten int
	}{
		{"password", "Channel VIP", "Channel VIP", "new", "Channel VIP", []secrets.ChannelPassword{chpw("new", "VIP"), noted("Club", chpw("two", "Den")), chpw("three")}, "Channel VIP", 5, 0},
		{"note", "Channel VIP", "Channel VIP", "one", " Mine ", []secrets.ChannelPassword{noted("Mine", chpw("one", "VIP")), noted("Club", chpw("two", "Den")), chpw("three")}, "Mine", 5, 0},
		{"channels removed", "Channel VIP", "Channel VIP", "one", "", []secrets.ChannelPassword{chpw("one"), noted("Club", chpw("two", "Den")), chpw("three")}, "Channel Password", 5, 0},
		{"note removed", "Club", "Club", "two", "", []secrets.ChannelPassword{chpw("one", "VIP"), chpw("two", "Den"), chpw("three")}, "Channel Den", 5, 0},
		{"first note", "Channel Password", "", "three", "Bar", []secrets.ChannelPassword{chpw("one", "VIP"), noted("Club", chpw("two", "Den")), noted("Bar", chpw("three"))}, "Bar", 5, 0},
		{"same as another one", "Channel VIP", "Channel VIP", "THREE", "Channel VIP", []secrets.ChannelPassword{chpw("THREE", "VIP"), noted("Club", chpw("two", "Den"))}, "Channel VIP", 4, 0},
		{"nothing", "Club", "Club", "two", "Club", []secrets.ChannelPassword{chpw("one", "VIP"), noted("Club", chpw("two", "Den")), chpw("three")}, "Club", 5, 1},
	} {
		x := openPasswords(t, chpw("one", "VIP"), noted("Club", chpw("two", "Den")), chpw("three"))
		r := x.row(t, tt.row)
		alert, pw, note := x.ask(t, r.row)
		onMain(func() {
			if alert.Heading() != "Edit Channel Password" || note.Text() != tt.note ||
				alert.Body() != "It applies to the whole server Bee & <Co>, wherever a channel has this password." {
				t.Errorf("%s: %q, %q, note %q", tt.name, alert.Heading(), alert.Body(), note.Text())
			}
			pw.SetText("dropped")
			alert.ForceClose()
		})
		x.answer(t, r.row, tt.password, tt.typed, "Save")
		eventually(t, tt.name+": the row "+tt.title, func() (ok bool) {
			onMain(func() {
				ok = r.row.Title() == tt.title && r.row.Parent() != nil && r.p.Password == tt.password && len(x.p.sections[1].rows) == tt.rows-1
			})
			return ok
		})
		x.keeps(t, "server-b", tt.want...)
		if n := x.m.writeCount(); n != 1-tt.unwritten {
			t.Errorf("%s: wrote %d times", tt.name, n)
		}
	}
}

// Passwords can be added with and without a note; one that is there already
// only gets the note.
func TestGTKAddChannelPassword(t *testing.T) {
	needGTK(t)
	x := openPasswords(t, chpw("one", "VIP"))
	add := x.p.sections[1].add
	x.answer(t, add, "two", "Club", "Add")
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP"+dots, "Club"+dots)
	x.answer(t, add, "three", "", "Add")
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP"+dots, "Club"+dots, "Channel Password"+dots)
	x.answer(t, add, "ONE", "Mine", "Add")
	x.waitRows(t, 1, "Server Password"+dots, "Mine"+dots, "Club"+dots, "Channel Password"+dots)
	x.keeps(t, "server-b", noted("Mine", chpw("one", "VIP")), noted("Club", chpw("two")), chpw("three"))
	x.answer(t, x.p.sections[2].add, "four", "", "Add")
	x.waitRows(t, 2, "Channel Password"+dots)
	x.keeps(t, "server-b", noted("Mine", chpw("one", "VIP")), noted("Club", chpw("two")), chpw("three"))
}

// Deleting takes one password and leaves the others; Undo puts it back in
// its place. The focus goes to the row that takes the place.
func TestGTKDeleteSavedPasswords(t *testing.T) {
	needGTK(t)
	x := openPasswords(t, chpw("one", "VIP"), chpw("two", "Den"))
	focused := func(w gtk.Widgetter) func() bool {
		return func() (ok bool) {
			onMain(func() { f := x.window().Focus(); ok = f != nil && sameWidget(f, w) })
			return ok
		}
	}
	r := x.row(t, "Channel VIP")
	onMain(func() { buttonWithTooltip(r.row, "Delete password").GrabFocus() })
	x.press(t, r, "Delete password")
	x.waitRows(t, 1, "Server Password"+dots, "Channel Den"+dots)
	eventually(t, "the focus in the next row", focused(x.row(t, "Channel Den").row))
	x.keeps(t, "server-b", chpw("two", "Den"))
	x.says(t, "Password deleted", "Undo")
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP"+dots, "Channel Den"+dots)
	x.keeps(t, "server-b", chpw("one", "VIP"), chpw("two", "Den"))

	r = x.row(t, "Channel Den")
	onMain(func() { buttonWithTooltip(r.row, "Delete password").GrabFocus() })
	x.press(t, r, "Delete password")
	eventually(t, "the focus in the button to add one", focused(x.p.sections[1].add))
	x.keeps(t, "server-b", chpw("one", "VIP"))

	x.press(t, x.row(t, "Server Password"), "Delete password")
	x.waitRows(t, 1, "Channel VIP"+dots)
	x.keeps(t, "", chpw("one", "VIP"))
}

// A password file next to the keyring that cannot be changed is told, the
// passwords stay in the list, and Retry deletes once it can.
func TestGTKDeleteSavedPasswordsWithTheFileFailing(t *testing.T) {
	needGTK(t)
	x := openPasswords(t, chpw("one", "VIP"), chpw("two", "Den"))
	fails := func(err error) { x.m.mu.Lock(); x.m.err, x.m.channelsErr = err, err; x.m.mu.Unlock() }
	fails(&secrets.FileError{})
	x.press(t, x.row(t, "Server Password"), "Delete password")
	x.says(t, "Password not deleted: file error", "")
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP"+dots, "Channel Den"+dots)
	fails(nil)
	x.says(t, "Password not deleted: file error", "Retry")
	x.waitRows(t, 1, "Channel VIP"+dots, "Channel Den"+dots)
	x.keeps(t, "", chpw("one", "VIP"), chpw("two", "Den"))
}

// Undo brings the server password back, but not over one saved meanwhile.
func TestGTKUndoDeletedServerPassword(t *testing.T) {
	needGTK(t)
	for _, meanwhile := range []string{"", "newer"} {
		x := openPasswords(t)
		x.press(t, x.row(t, "Server Password"), "Delete password")
		x.waitRows(t, 1)
		want := "server-b"
		if meanwhile != "" {
			want = meanwhile
			if err := x.m.Save(accountOf(pwEntry), meanwhile); err != nil {
				t.Fatal(err)
			}
		}
		x.says(t, "Password deleted", "Undo")
		x.waitRows(t, 1, "Server Password"+dots)
		x.keeps(t, want)
		x.press(t, x.row(t, "Server Password"), "Show password")
		x.waitRows(t, 1, "Server Password|"+want)
	}
}

// A keyring that stays locked is asked once, and nothing is read; the page
// says so and offers to unlock it.
func TestGTKSavedPasswordsLocked(t *testing.T) {
	needGTK(t)
	x := closedPasswords(t, chpw("one", "VIP"))
	x.c.lastDial = &dialParams{account: accountOf(pwEntry)}
	x.m.lock(false)
	x.open()
	x.says(t, "Keyring Locked", "")
	if n, l := x.m.askedCount(), x.m.lookupCount(); n != 1 || l != 0 {
		t.Errorf("asked %d times, read %d", n, l)
	}
	if !x.c.keyringRefused() {
		t.Error("the connection would ask again")
	}
	x.m.lock(true)
	x.says(t, "Keyring Locked", "Unlock")
	x.waitShown(t)
	x.waitRows(t, 1, "Server Password"+dots, "Channel VIP"+dots)
	if x.c.keyringRefused() {
		t.Error("the connection does not look into the open keyring")
	}
	x.keeps(t, "server-b", chpw("one", "VIP"))
}

// Some keyrings are never locked, but refuse to be read: the first refusal
// ends the reading.
func TestGTKSavedPasswordsRefused(t *testing.T) {
	needGTK(t)
	x := closedPasswords(t)
	x.m.setFor(secrets.InKeyring, errRefused)
	x.open()
	x.says(t, "Keyring Locked", "")
	if n := x.m.lookupCount(); n != 1 {
		t.Errorf("read %d times", n)
	}
}

// Nothing to show: no connections, no keyring, or a failure.
func TestGTKNoSavedPasswords(t *testing.T) {
	needGTK(t)
	x := closedPasswords(t)
	x.c.settings.SetServers(nil)
	x.open()
	x.says(t, "No Saved Connections", "")
	if n := x.m.lookupCount(); n != 0 {
		t.Errorf("read %d times", n)
	}
	x = closedPasswords(t)
	x.m.setFor(secrets.NoKeyring, secrets.ErrNoKeyring)
	x.open()
	x.says(t, "No Saved Passwords", "")
	// Passwords that cannot be read cannot be changed either.
	x = closedPasswords(t)
	x.m.setFor(secrets.InKeyring, errOther)
	x.open()
	x.says(t, "Couldn't Read Passwords", "")
	if n, l := len(x.p.sections), x.m.lookupCount(); n != 0 || l != 1 {
		t.Errorf("%d sections, read %d times: each could ask the user again", n, l)
	}
	x.m.setFor(secrets.InKeyring, nil)
	x.says(t, "Murmel did not get access to the keyring.", "Try Again")
	x.waitShown(t)
}

// What is damaged for one connection does not hide the passwords of the
// others.
func TestGTKDamagedPasswordsOfOneConnection(t *testing.T) {
	needGTK(t)
	x := closedPasswords(t)
	x.m.damaged = accountOf(editA)
	x.open()
	x.waitShown(t)
	x.says(t, "The keyring holds damaged data for this connection.", "")
	x.waitRows(t, 1, "Server Password"+dots)
	onMain(func() {
		if a := x.p.sections[0]; a.add != nil || findButton(a.list, "Try Again") != nil || findButton(a.list, "Reset") == nil {
			t.Error("the damaged passwords can only be reset")
		}
	})
}

// A change the locked keyring refuses leaves everything as it is; Retry
// does it once it is unlocked.
func TestGTKChangeSavedPasswordWhileLocked(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name, row, text string
		do              func(t *testing.T, x *passwordFixture, r *passwordRow)
		server          string
		channels        []secrets.ChannelPassword
	}{
		{"edit server", "Server Password", "Password not saved: keyring locked", func(t *testing.T, x *passwordFixture, r *passwordRow) { x.answer(t, r.row, "new", "", "Save") }, "new", []secrets.ChannelPassword{chpw("one", "VIP")}},
		{"edit channel", "Channel VIP", "Password not saved: keyring locked", func(t *testing.T, x *passwordFixture, r *passwordRow) {
			x.answer(t, r.row, "new", "Channel VIP", "Save")
		}, "server-b", []secrets.ChannelPassword{chpw("new", "VIP")}},
		{"add", "Channel VIP", "Password not saved: keyring locked", func(t *testing.T, x *passwordFixture, _ *passwordRow) {
			x.answer(t, x.p.sections[1].add, "two", "", "Add")
		}, "server-b", []secrets.ChannelPassword{chpw("one", "VIP"), chpw("two")}},
		{"delete server", "Server Password", "Password not deleted: keyring locked", func(t *testing.T, x *passwordFixture, r *passwordRow) { x.press(t, r, "Delete password") }, "", []secrets.ChannelPassword{chpw("one", "VIP")}},
		{"delete channel", "Channel VIP", "Password not deleted: keyring locked", func(t *testing.T, x *passwordFixture, r *passwordRow) { x.press(t, r, "Delete password") }, "server-b", nil},
	} {
		x := openPasswords(t, chpw("one", "VIP"))
		before := x.rows(1)
		x.m.lock(false)
		tt.do(t, x, x.row(t, tt.row))
		x.says(t, tt.text, "")
		x.keeps(t, "server-b", chpw("one", "VIP"))
		if got := x.rows(1); !slices.Equal(got, before) {
			t.Errorf("%s: shows %q after nothing changed", tt.name, got)
		}
		x.m.lock(true)
		x.says(t, tt.text, "Retry")
		eventually(t, tt.name+" once it is unlocked", func() bool {
			pw, _ := x.m.stored(accountOf(pwEntry))
			return pw == tt.server && sameKept(x.m.kept(accountOf(pwEntry)), tt.channels)
		})
		x.keeps(t, tt.server, tt.channels...)
	}
}

// Where the server refused a kept password, the page says so until there is
// a new one.
func TestGTKSavedPasswordNoLongerAccepted(t *testing.T) {
	needGTK(t)
	s, m, store, _ := lockedServer(t, chpw("alt", "Locked", "Den"), chpw("drei", "Den"))
	connectLocked(t, s, m, 7)
	x := &passwordFixture{c: s.ctrl, m: store}
	shows := func(want ...string) {
		t.Helper()
		x.open()
		x.waitShown(t)
		x.waitRows(t, 0, want...)
		onMain(func() { x.dialog.ForceClose() })
	}
	shows("Channels Locked and Den"+dots, "Channel Den"+dots)
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	waitPrompt(t, s, promptShown{"The server no longer accepts the saved password for Locked.", "New password", "Replaces the saved password", true, true})
	shows("!Channels Locked and Den"+dots+"\nNo longer accepted in Locked", "Channel Den"+dots)
	answerPrompt(t, s, "geheim")
	waitUntil(t, "the new password", func() bool { return len(store.channelsOf(accountOf(s.st.Servers()[0]))) == 3 })
	shows("Channel Den"+dots, "Channel Den"+dots, "Channel Locked"+dots)

	// The server takes the kept password again, however it is typed.
	s, m, store, _ = lockedServer(t, chpw("alt", "Locked"))
	conn := connectLocked(t, s, m, 7)
	x = &passwordFixture{c: s.ctrl, m: store}
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	waitPrompt(t, s, promptShown{"The server no longer accepts the saved password for Locked.", "New password", "Replaces the saved password", true, true})
	shows("!Channel Locked" + dots + "\nNo longer accepted in Locked")
	conn.mu.Lock()
	conn.mode.lockToken = "alt"
	conn.mu.Unlock()
	answerPrompt(t, s, "ALT")
	waitUntil(t, "the user to be in the channel", func() bool { return s.inChannel(7) })
	shows("Channel Locked" + dots)
}

// Opening and closing the dialog frees it with all its parts.
func TestGTKSavedPasswordsAreFreed(t *testing.T) {
	needGTK(t)
	x := closedPasswords(t, chpw("one", "VIP"))
	var w leakWatch
	for range cycles {
		x.open()
		x.waitShown(t)
		onMain(func() {
			watchStruct(&w, x.p)
			for _, s := range x.p.sections {
				watchStruct(&w, s)
				for _, r := range s.rows {
					watchStruct(&w, r)
					w.rows.add(r.row)
				}
			}
			w.dialogs.add(x.dialog)
			x.dialog.ForceClose()
		})
		x.dialog, x.p = nil, nil
	}
	w.check(t, "the dialog with the saved passwords")
}

func TestChannelTitle(t *testing.T) {
	for want, p := range map[string]secrets.ChannelPassword{
		"Channel Password": chpw("x"), "Channel A": chpw("x", "A"), "Channels A and B": chpw("x", "A", "B"),
		"Channels A, B and C": chpw("x", "A", "B", "C"), "Mine": noted("Mine", chpw("x", "A")),
	} {
		if got := channelTitle(p); got != want || strings.Contains(got, "x") {
			t.Errorf("%+v: %q, want %q", p, got, want)
		}
	}
}
