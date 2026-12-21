package prefs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/leonelquinteros/gotext"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/secrets"
)

// fixedPasswords stores nothing; its State is state (set with set).
type fixedPasswords struct {
	mu    *sync.Mutex
	state *secrets.State
}

func newFixedPasswords(s secrets.State) fixedPasswords {
	return fixedPasswords{mu: &sync.Mutex{}, state: &s}
}

func (f fixedPasswords) set(s secrets.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.state = s
}

func (f fixedPasswords) State() secrets.State {
	if f.state == nil {
		return secrets.InKeyring
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.state
}

func (fixedPasswords) File() secrets.FileInfo             { return secrets.FileInfo{} }
func (fixedPasswords) UseFile() error                     { return nil }
func (fixedPasswords) StopUsingFile() error               { return nil }
func (fixedPasswords) MoveToKeyring() error               { return nil }
func (fixedPasswords) ChooseFile([]secrets.Key) error     { return nil }
func (fixedPasswords) ChooseKeyring() error               { return nil }
func (fixedPasswords) Unlock() error                      { return nil }
func (fixedPasswords) Save(secrets.Key, string) error     { return nil }
func (fixedPasswords) Lookup(secrets.Key) (string, error) { return "", nil }
func (fixedPasswords) Delete(secrets.Key) error           { return nil }

func (fixedPasswords) Channels(secrets.Key) ([]secrets.ChannelPassword, error)   { return nil, nil }
func (fixedPasswords) SaveChannels(secrets.Key, []secrets.ChannelPassword) error { return nil }

func TestPasswordStorageText(t *testing.T) {
	seen := map[string]bool{}
	for _, tc := range []struct {
		state     secrets.State
		sandboxed bool
		subtitle  bool
	}{
		{secrets.Unknown, false, false},
		{secrets.InKeyring, false, false},
		{secrets.NoKeyring, false, true},
		{secrets.NoKeyring, true, true},
		{secrets.InFile, false, false},
	} {
		title, subtitle := passwordStorageText(tc.state, tc.sandboxed)
		if title == "" || (subtitle != "") != tc.subtitle {
			t.Errorf("%v sandboxed %v: %q / %q", tc.state, tc.sandboxed, title, subtitle)
		}
		if seen[title+subtitle] {
			t.Errorf("%v sandboxed %v: text not distinct", tc.state, tc.sandboxed)
		}
		seen[title+subtitle] = true
	}
}

// The Passwords row says where passwords go and follows a change while the
// preferences are open.
func TestGTKPasswordsRowFollowsTheState(t *testing.T) {
	needGTK(t)
	b := bus.New(nil)
	pw := newFixedPasswords(secrets.InKeyring)
	var row *adw.ActionRow
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows := passwordsGroup(pw, settings.NewMemory(), b, dialog)
		row = rows.status
	})
	title := func() string {
		var s string
		onMain(func() { s = row.Title() })
		return s
	}
	want, _ := passwordStorageText(secrets.InKeyring, false)
	if got := title(); got != want {
		t.Fatalf("title %q, want %q", got, want)
	}
	pw.set(secrets.NoKeyring)
	b.Emit(bus.PasswordStorageChanged{})
	want, _ = passwordStorageText(secrets.NoKeyring, false)
	for deadline := time.Now().Add(5 * time.Second); title() != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("title %q, want %q", title(), want)
		}
	}
	onMain(func() { dialog.ForceClose() })
}

// memKeyring is a keyring in memory; with failLookup every Lookup fails.
type memKeyring struct {
	mu         sync.Mutex
	pw         map[secrets.Key]string
	failLookup bool
	locked     bool // and it stays locked
}

func (m *memKeyring) Unlock() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locked {
		return &secrets.Error{Kind: secrets.Refused}
	}
	return nil
}

func (m *memKeyring) Save(k secrets.Key, pw string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pw[k] = pw
	return nil
}

func (m *memKeyring) Lookup(k secrets.Key) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failLookup {
		return "", errors.New("keyring locked")
	}
	return m.pw[k], nil
}

func (*memKeyring) Channels(secrets.Key) ([]secrets.ChannelPassword, error)   { return nil, nil }
func (*memKeyring) SaveChannels(secrets.Key, []secrets.ChannelPassword) error { return nil }

func (m *memKeyring) Delete(k secrets.Key) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pw, k)
	return nil
}

// The confirmation for switching the file off counts the passwords in it
// (one in the singular) and calls a file without any empty.
func TestDeletePasswordFileBody(t *testing.T) {
	for _, tc := range []struct {
		info secrets.FileInfo
		want string
	}{
		{secrets.FileInfo{Path: "/d/p.json"}, "The empty password file /d/p.json will be deleted."},
		{secrets.FileInfo{Path: "/d/p.json", Count: 1}, "The 1 password saved in /d/p.json will be deleted."},
		{secrets.FileInfo{Path: "/d/p.json", Count: 2}, "The 2 passwords saved in /d/p.json will be deleted."},
		{secrets.FileInfo{Path: "/d/p.json", Damaged: []string{"/d/a", "/d/b"}},
			"The empty password file /d/p.json will be deleted.\n\nThese damaged copies will be deleted as well:\n/d/a\n/d/b"},
	} {
		tc.want += "\n\nWithout a keyring, no passwords are saved after that."
		if got := deletePasswordFileBody(tc.info); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.info, got, tc.want)
		}
	}
}

func TestTildePath(t *testing.T) {
	for _, tc := range []struct{ path, home, want string }{
		{"/home/xy/.local/share/murmel/passwords.json", "/home/xy", "~/.local/share/murmel/passwords.json"},
		{"/home/xy/p.json", "/home/xy/", "~/p.json"},
		{"/home/xy", "/home/xy", "~"},
		{"/home/xy2/p.json", "/home/xy", "/home/xy2/p.json"},
		{"/var/lib/p.json", "/home/xy", "/var/lib/p.json"},
		{"/home/xy/p.json", "", "/home/xy/p.json"},
		{"/p.json", "/", "/p.json"},
	} {
		if got := tildePath(tc.path, tc.home); got != tc.want {
			t.Errorf("tildePath(%q, %q) = %q, want %q", tc.path, tc.home, got, tc.want)
		}
	}
}

// The confirmations show the file below the home folder with ~.
func TestConfirmationsShowTilde(t *testing.T) {
	t.Setenv("HOME", "/home/xy")
	info := secrets.FileInfo{Path: "/home/xy/.local/share/murmel/passwords.json", Count: 1,
		Damaged: []string{"/home/xy/.local/share/murmel/passwords.json.corrupt-1"}}
	want := "The 1 password saved in ~/.local/share/murmel/passwords.json will be deleted.\n\n" +
		"These damaged copies will be deleted as well:\n~/.local/share/murmel/passwords.json.corrupt-1\n\n" +
		"Without a keyring, no passwords are saved after that."
	if got := deletePasswordFileBody(info); got != want {
		t.Errorf("delete: %q", got)
	}
	var bodies []string
	real := confirm
	t.Cleanup(func() { confirm = real })
	confirm = func(_ gtk.Widgetter, _, body, _ string, _ adw.ResponseAppearance, _ func(bool)) {
		bodies = append(bodies, body)
	}
	confirmPasswordFile(nil, info, nil)
	confirmMovePasswords(nil, info, nil)
	confirmCopyToFile(nil, info, nil)
	for _, body := range bodies {
		if !strings.Contains(body, "~/.local/share/murmel/passwords.json") || strings.Contains(body, "/home/xy") {
			t.Errorf("body without ~: %q", body)
		}
	}
	if len(bodies) != 3 {
		t.Errorf("%d confirmations", len(bodies))
	}
}

// ShowPage turns open preferences to the named page (the start notice
// about the password file opens them on the general page).
func TestGTKShowPage(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	win := testWindow(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	onMain(func() {
		ShowPage(ui.PrefsGeneralPage) // nothing open: nothing happens
		pw := Show(win, settings.NewMemory(), mgr, fixedPasswords{}, nil, audiotest.Opener{}, b, nil)
		first := pw.VisiblePageName()
		ShowPage("")
		if got := pw.VisiblePageName(); got != first {
			t.Errorf("empty name turned to %q", got)
		}
		ShowPage(ui.PrefsGeneralPage)
		if got := pw.VisiblePageName(); got != ui.PrefsGeneralPage || first == ui.PrefsGeneralPage {
			t.Errorf("first page %q, then %q", first, got)
		}
		pw.ForceClose()
	})
}

// The banner about passwords left in the file opens the preferences on the
// general page with the focus on the row that moves them; without such
// passwords the row is hidden and gets no focus.
func TestGTKShowMovePasswords(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	win := testWindow(t)
	for _, left := range []bool{true, false} {
		m, f, b := passwordsWithFile(t, secrets.InKeyring)
		if left {
			if err := f.Create(); err != nil {
				t.Fatal(err)
			}
			if err := f.Save(secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}, "pw"); err != nil {
				t.Fatal(err)
			}
		}
		var pw *Window
		onMain(func() {
			pw = Show(win, settings.NewMemory(), mgr, m, nil, audiotest.Opener{}, b, nil)
			ShowPage(ui.PrefsMovePasswords)
		})
		onMain(func() {
			if got := pw.VisiblePageName(); got != ui.PrefsGeneralPage {
				t.Errorf("left %v: page %q", left, got)
			}
			if pw.moveRow.Visible() != left {
				t.Errorf("left %v: row shown %v", left, pw.moveRow.Visible())
			}
		})
		onRow := func() bool {
			focus := pw.Focus()
			return focus != nil && coreglib.BaseObject(focus).Native() == coreglib.BaseObject(pw.moveRow).Native()
		}
		if left {
			// The focus is on the row, scrolled fully into view.
			until(t, "the focus is not on the row, fully in view", func() bool { return onRow() && inView(pw.moveRow) })
		} else {
			// A row that shows only later, while the preferences are open,
			// does not take the focus then.
			if err := f.Create(); err != nil {
				t.Fatal(err)
			}
			if err := f.Save(secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}, "pw"); err != nil {
				t.Fatal(err)
			}
			b.Emit(bus.PasswordStorageChanged{})
			until(t, "the row does not show", func() bool { return pw.moveRow.Visible() && pw.moveRow.Height() > 0 })
			time.Sleep(300 * time.Millisecond) // frames pass
			onMain(func() {
				if onRow() {
					t.Error("a row shown later took the focus")
				}
			})
		}
		onMain(func() { pw.ForceClose() })
		b.Close()
	}
}

// In a narrow window with German texts, the banner's jump puts the focus
// on the row that names the passwords left in the file and scrolls so that
// the button row below it is in view as well.
func TestGTKShowMovePasswordsNarrow(t *testing.T) {
	needGTK(t)
	german(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	m, f, b := passwordsWithFile(t, secrets.InKeyring)
	t.Cleanup(b.Close)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}, "pw"); err != nil {
		t.Fatal(err)
	}
	var win *adw.Window
	var pw *Window
	onMain(func() {
		win = adw.NewWindow()
		win.SetSizeRequest(360, 640)
		win.Present()
		pw = Show(win, settings.NewMemory(), mgr, m, nil, audiotest.Opener{}, b, nil)
		ShowPage(ui.PrefsMovePasswords)
	})
	t.Cleanup(func() {
		onMain(func() {
			pw.ForceClose()
			win.Destroy()
		})
	})
	until(t, "the focus is not on the row, with the row and the button row in view", func() bool {
		focus := pw.Focus()
		onRow := focus != nil && coreglib.BaseObject(focus).Native() == coreglib.BaseObject(pw.moveRow).Native()
		return onRow && inView(pw.moveRow) && inView(pw.moveButton)
	})
}

// inView reports whether w lies wholly inside the visible part of the
// scrolled window around it.
func inView(w gtk.Widgetter) bool {
	var scroll *gtk.ScrolledWindow
	for p := gtk.BaseWidget(w).Parent(); p != nil && scroll == nil; p = gtk.BaseWidget(p).Parent() {
		scroll, _ = coreglib.BaseObject(p).Cast().(*gtk.ScrolledWindow)
	}
	if scroll == nil {
		return false
	}
	r, ok := gtk.BaseWidget(w).ComputeBounds(scroll)
	if !ok || r.Height() <= 0 {
		return false
	}
	return r.Y() >= 0 && r.Y()+r.Height() <= float32(scroll.Height())
}

// answerConfirm makes every confirmation answer ok and records headings.
func answerConfirm(t *testing.T, ok bool) func() []string {
	var mu sync.Mutex
	var asked []string
	real := confirm
	t.Cleanup(func() { confirm = real })
	confirm = func(_ gtk.Widgetter, heading, _, _ string, _ adw.ResponseAppearance, answer func(bool)) {
		mu.Lock()
		asked = append(asked, heading)
		mu.Unlock()
		answer(ok)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), asked...)
	}
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var ok bool
		onMain(func() { ok = cond() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

func passwordsWithFile(t *testing.T, s secrets.State) (*secrets.Manager, *secrets.File, *bus.Bus) {
	b := bus.New(nil)
	f := secrets.NewFile(filepath.Join(t.TempDir(), "passwords.json"))
	m := secrets.NewManager(&memKeyring{pw: map[secrets.Key]string{}}, f,
		func() secrets.State { return s }, func() { b.Emit(bus.PasswordStorageChanged{}) })
	for deadline := time.Now().Add(5 * time.Second); m.State() == secrets.Unknown; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no detection")
		}
	}
	return m, f, b
}

// Without a keyring the switch turns the file on after a confirmation and
// off after another; the status row names the file.
func TestGTKPasswordFileSwitch(t *testing.T) {
	needGTK(t)
	m, f, b := passwordsWithFile(t, secrets.NoKeyring)
	asked := answerConfirm(t, true)
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
	})
	onMain(func() {
		if !rows.file.Visible() || rows.fileSwitch.State() || rows.move.Visible() {
			t.Errorf("without a file: switch visible %v active %v, move visible %v",
				rows.file.Visible(), rows.fileSwitch.State(), rows.move.Visible())
		}
		rows.fileSwitch.SetActive(!rows.fileSwitch.Active())
	})
	inFile, _ := passwordStorageText(secrets.InFile, false)
	until(t, "file not turned on", func() bool { return f.Exists() && rows.status.Title() == inFile })
	onMain(func() {
		if rows.status.Subtitle() != shownFile(m.File()).Path || !rows.fileSwitch.State() {
			t.Errorf("status subtitle %q, switch %v", rows.status.Subtitle(), rows.fileSwitch.State())
		}
		rows.fileSwitch.SetActive(!rows.fileSwitch.Active())
	})
	until(t, "file not turned off", func() bool { return !f.Exists() && !rows.fileSwitch.State() })
	if got := asked(); len(got) != 2 {
		t.Errorf("asked %v", got)
	}
	onMain(func() { dialog.ForceClose() })
}

// Cancelling the confirmation leaves the switch and the file as they were.
func TestGTKPasswordFileSwitchCancelled(t *testing.T) {
	needGTK(t)
	m, f, b := passwordsWithFile(t, secrets.NoKeyring)
	answerConfirm(t, false)
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
		rows.fileSwitch.SetActive(!rows.fileSwitch.Active())
	})
	until(t, "switch stays on", func() bool { return !rows.fileSwitch.State() })
	if f.Exists() {
		t.Error("file created after cancelling")
	}
	onMain(func() { dialog.ForceClose() })
}

// An empty file left next to a keyring (from an earlier version) offers
// nothing to move; with a password in it, the Move row shows.
func TestGTKPasswordMoveRowOnlyForPasswords(t *testing.T) {
	needGTK(t)
	m, f, b := passwordsWithFile(t, secrets.InKeyring)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
	})
	t.Cleanup(func() { onMain(func() { dialog.ForceClose() }) })
	onMain(func() {
		if rows.move.Visible() || rows.moveButton.Visible() {
			t.Error("an empty file offers moving")
		}
	})
	if err := f.Save(secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}, "pw"); err != nil {
		t.Fatal(err)
	}
	b.Emit(bus.PasswordStorageChanged{})
	until(t, "the Move row for the password in the file", func() bool { return rows.move.Visible() && rows.moveButton.Visible() })
}

// With a keyring and passwords left in the file, the Move row moves them
// and disappears; the switch to the file is offered, off.
func TestGTKPasswordMoveRow(t *testing.T) {
	needGTK(t)
	m, f, b := passwordsWithFile(t, secrets.InKeyring)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	k := secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}
	if err := f.Save(k, "pw"); err != nil {
		t.Fatal(err)
	}
	asked := answerConfirm(t, true)
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
		if !rows.file.Visible() || rows.fileSwitch.State() || !rows.move.Visible() ||
			!rows.moveButton.Visible() || !rows.moveButton.Sensitive() {
			t.Errorf("switch visible %v active %v, move visible %v, button visible %v sensitive %v",
				rows.file.Visible(), rows.fileSwitch.State(), rows.move.Visible(),
				rows.moveButton.Visible(), rows.moveButton.Sensitive())
		}
		coreglib.BaseObject(rows.moveButton).Emit("activated")
	})
	until(t, "move row and its button still shown", func() bool { return !rows.move.Visible() && !rows.moveButton.Visible() })
	if f.Exists() {
		t.Error("file not deleted")
	}
	if pw, _ := m.Lookup(k); pw != "pw" {
		t.Errorf("keyring has %q", pw)
	}
	if got := asked(); len(got) != 1 {
		t.Errorf("asked %v", got)
	}
	onMain(func() { dialog.ForceClose() })
}

// german switches the texts to the German catalogue (the longest
// translation) for the rest of the test.
func german(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("msgfmt"); err != nil {
		t.Skip("msgfmt not installed")
	}
	lib, lang, dom := gotext.GetLibrary(), gotext.GetLanguage(), gotext.GetDomain()
	t.Cleanup(func() { gotext.Configure(lib, lang, dom) })
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "de", "LC_MESSAGES"), 0o755); err != nil {
		t.Fatal(err)
	}
	mo := filepath.Join(dir, "de", "LC_MESSAGES", "murmel.mo")
	if out, err := exec.Command("msgfmt", "--check", "-o", mo, "../../../po/de.po").CombinedOutput(); err != nil {
		t.Fatalf("msgfmt: %v\n%s", err, out)
	}
	gotext.Configure(dir, "de", "murmel")
}

// In the narrowest window with German texts, the button that moves the
// passwords is a row of its own right below the row that names them,
// which keeps only its folder button, so its title has room; activating
// the button row asks first.
func TestGTKPasswordMoveRowNarrow(t *testing.T) {
	needGTK(t)
	german(t)
	m, f, b := passwordsWithFile(t, secrets.InKeyring)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}, "pw"); err != nil {
		t.Fatal(err)
	}
	var rows *passwordRows
	var win *adw.Window
	var dialog *adw.PreferencesDialog
	onMain(func() {
		win = adw.NewWindow()
		win.SetSizeRequest(360, 700)
		win.Present()
		dialog = adw.NewPreferencesDialog()
		var group *adw.PreferencesGroup
		group, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
		page := adw.NewPreferencesPage()
		page.Add(group)
		dialog.Add(page)
		dialog.Present(win)
	})
	t.Cleanup(func() {
		onMain(func() {
			dialog.ForceClose()
			win.Destroy()
		})
	})
	var title *gtk.Label
	until(t, "the move row laid out", func() bool {
		title = labelWithText(rows.move, rows.move.Title())
		return rows.move.Mapped() && rows.moveButton.Mapped() && title != nil && title.Width() > 0
	})
	onMain(func() {
		if next := gtk.BaseWidget(rows.move).NextSibling(); next == nil ||
			coreglib.BaseObject(next).Native() != coreglib.BaseObject(rows.moveButton).Native() {
			t.Error("the move button is not the row right below the move row")
		}
		for _, btn := range buttonsBelow(rows.move) {
			if coreglib.BaseObject(btn).Native() != coreglib.BaseObject(rows.moveFolder).Native() {
				t.Errorf("the move row still holds the button %q", btn.Label())
			}
		}
		if row := rows.move.Width(); title.Width()*2 < row {
			t.Errorf("the title %q has %d of the row's %d px", title.Text(), title.Width(), row)
		}
		if rows.moveButton.Title() != "In den Schlüsselbund verschieben" {
			t.Errorf("button row title %q", rows.moveButton.Title())
		}
		if l := labelWithText(rows.moveButton, rows.moveButton.Title()); l == nil {
			t.Error("the button row shows no title")
		} else if _, nat, _, _ := l.Measure(gtk.OrientationHorizontal, -1); nat > l.Width() {
			t.Errorf("the button row's title needs %d px, has %d", nat, l.Width())
		}
	})
	// Activating the row, as a click or Enter does, asks first.
	asked := answerConfirm(t, false)
	onMain(func() { rows.moveButton.Activate() })
	until(t, "the question", func() bool { return len(asked()) == 1 })
}

// labelWithText returns the label below w that shows text, or nil.
func labelWithText(w gtk.Widgetter, text string) *gtk.Label {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l, ok := c.(*gtk.Label); ok && l.Text() == text {
			return l
		}
		if l := labelWithText(c, text); l != nil {
			return l
		}
	}
	return nil
}

// While the keyring stays locked, the switch moves no passwords in either
// direction: a notification says why, the switch goes back and the setting
// and the file stay as they were.
func TestGTKPasswordSwitchWithLockedKeyring(t *testing.T) {
	needGTK(t)
	k := secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}
	for _, storage := range []string{"auto", "file"} {
		b := bus.New(nil)
		t.Cleanup(b.Close)
		f := secrets.NewFile(filepath.Join(t.TempDir(), "passwords.json"))
		if storage == "file" {
			if err := errors.Join(f.Create(), f.Save(k, "in the file")); err != nil {
				t.Fatal(err)
			}
		}
		kr := &memKeyring{pw: map[secrets.Key]string{}, locked: true}
		m := secrets.Open(storage, kr, f, func() secrets.State { return secrets.InKeyring }, func() { b.Emit(bus.PasswordStorageChanged{}) })
		st := settings.NewMemory()
		st.SetPasswordStorage(storage)
		st.SetServers([]settings.ServerEntry{{Host: k.Host, Port: k.Port, Username: k.Username}})
		answerConfirm(t, true)
		var rows *passwordRows
		var dialog *adw.PreferencesDialog
		var win *gtk.Window
		onMain(func() {
			win = gtk.NewWindow()
			win.SetDefaultSize(600, 500)
			win.Present()
			dialog = adw.NewPreferencesDialog()
			group, r := passwordsGroup(m, st, b, dialog)
			rows = r
			page := adw.NewPreferencesPage()
			page.Add(group)
			dialog.Add(page)
			dialog.Present(win)
		})
		on := storage == "file"
		until(t, storage+": the switch shows the setting", func() bool { return rows.file.Mapped() && rows.fileSwitch.State() == on && m.File().Keyring })
		onMain(func() { rows.fileSwitch.SetActive(!on) })
		until(t, storage+": no notification that the keyring is locked", func() bool {
			return labelsShowing(dialog)["Nothing changed: the keyring is locked"]
		})
		until(t, storage+": the switch did not go back", func() bool { return rows.fileSwitch.State() == on && rows.fileSwitch.Active() == on })
		if st.PasswordStorage() != storage || f.Exists() != on || m.File().Fixed != on {
			t.Errorf("%s: setting %q, file there %v, %+v", storage, st.PasswordStorage(), f.Exists(), m.File())
		}
		if on {
			if pw, err := f.Lookup(k); pw != "in the file" || err != nil {
				t.Errorf("the file has %q, %v", pw, err)
			}
		}
		onMain(func() {
			dialog.ForceClose()
			win.Destroy()
		})
	}
}

// buttonsBelow returns the buttons below w.
func buttonsBelow(w gtk.Widgetter) []*gtk.Button {
	var found []*gtk.Button
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b, ok := c.(*gtk.Button); ok {
			found = append(found, b)
		}
		found = append(found, buttonsBelow(c)...)
	}
	return found
}

// Damaged copies set aside are named.
func TestGTKPasswordDamagedRow(t *testing.T) {
	needGTK(t)
	m, f, b := passwordsWithFile(t, secrets.NoKeyring)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Lookup(secrets.Key{}); err != nil {
		t.Fatal(err)
	}
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
		damaged := shownFile(secrets.FileInfo{Damaged: f.Damaged()}).Damaged
		if !rows.damaged.Visible() || len(damaged) != 1 || rows.damaged.Subtitle() != damaged[0] {
			t.Errorf("damaged row visible %v subtitle %q, copies %v", rows.damaged.Visible(), rows.damaged.Subtitle(), damaged)
		}
		dialog.ForceClose()
	})
}

// folderCalls replaces openFolder: it records the paths and answers with
// err.
func folderCalls(t *testing.T, err error) func() []string {
	var mu sync.Mutex
	var paths []string
	real := openFolder
	t.Cleanup(func() { openFolder = real })
	openFolder = func(_ *gtk.Window, path string, done func(error)) {
		mu.Lock()
		paths = append(paths, path)
		mu.Unlock()
		done(err)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

// checkFolderButton fails unless b is a shown "Open Folder" button that
// names itself to screen readers.
func checkFolderButton(t *testing.T, what string, b *gtk.Button) {
	t.Helper()
	if !b.IsVisible() || b.TooltipText() != "Open Folder" || b.IconName() != "folder-open-symbolic" ||
		!gtk.TestAccessibleHasProperty(b, gtk.AccessiblePropertyLabel) {
		t.Errorf("%s: visible %v, tooltip %q, icon %q, named %v", what, b.IsVisible(), b.TooltipText(), b.IconName(),
			gtk.TestAccessibleHasProperty(b, gtk.AccessiblePropertyLabel))
	}
}

// The status row of the unencrypted file and the row of passwords left in
// it open the folder of the file itself (not of the shortened path shown).
func TestGTKPasswordOpenFolder(t *testing.T) {
	needGTK(t)
	m, f, b := passwordsWithFile(t, secrets.NoKeyring)
	if err := m.UseFile(); err != nil {
		t.Fatal(err)
	}
	opened := folderCalls(t, nil)
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
		checkFolderButton(t, "status row", rows.statusFolder)
		coreglib.BaseObject(rows.statusFolder).Emit("clicked")
	})
	if got := opened(); len(got) != 1 || got[0] != f.Path() {
		t.Errorf("opened %q, want %q", got, f.Path())
	}
	onMain(func() { dialog.ForceClose() })

	m, f, b = passwordsWithFile(t, secrets.InKeyring)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}, "pw"); err != nil {
		t.Fatal(err)
	}
	opened = folderCalls(t, nil)
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, settings.NewMemory(), b, dialog)
		if rows.statusFolder.IsVisible() {
			t.Error("the keyring's status row offers a folder")
		}
		checkFolderButton(t, "move row", rows.moveFolder)
		coreglib.BaseObject(rows.moveFolder).Emit("clicked")
	})
	if got := opened(); len(got) != 1 || got[0] != f.Path() {
		t.Errorf("opened %q, want %q", got, f.Path())
	}
	onMain(func() { dialog.ForceClose() })
}

// When the folder cannot be opened, a notification says so.
func TestGTKPasswordOpenFolderFails(t *testing.T) {
	needGTK(t)
	m, _, b := passwordsWithFile(t, secrets.NoKeyring)
	if err := m.UseFile(); err != nil {
		t.Fatal(err)
	}
	folderCalls(t, errors.New("no file manager"))
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 500)
		win.Present()
		dialog = adw.NewPreferencesDialog()
		group, r := passwordsGroup(m, settings.NewMemory(), b, dialog)
		rows = r
		page := adw.NewPreferencesPage()
		page.Add(group)
		dialog.Add(page)
		dialog.Present(win)
	})
	until(t, "the folder button shown", func() bool { return rows.statusFolder.Mapped() })
	onMain(func() { coreglib.BaseObject(rows.statusFolder).Emit("clicked") })
	until(t, "no notification that the folder could not be opened", func() bool {
		return labelsShowing(dialog)["Could not open the folder"]
	})
	onMain(func() {
		dialog.ForceClose()
		win.Destroy()
	})
}

// holdConfirm replaces confirm: it keeps the question open until the
// returned function answers it.
func holdConfirm(t *testing.T) func(ok bool) {
	var mu sync.Mutex
	var pending func(bool)
	real := confirm
	t.Cleanup(func() { confirm = real })
	confirm = func(_ gtk.Widgetter, _, _, _ string, _ adw.ResponseAppearance, answer func(bool)) {
		mu.Lock()
		pending = answer
		mu.Unlock()
	}
	return func(ok bool) {
		mu.Lock()
		a := pending
		pending = nil
		mu.Unlock()
		if a == nil {
			t.Fatal("nothing was asked")
		}
		onMain(func() { a(ok) })
	}
}

// While the question is open, the switch's state (and the setting) stay as
// they were; cancelled, nothing changed; confirmed, the state follows once
// the file is in use.
func TestGTKPasswordFileSwitchWaitsForTheAnswer(t *testing.T) {
	needGTK(t)
	m, f, b := passwordsWithFile(t, secrets.NoKeyring)
	answer := holdConfirm(t)
	st := settings.NewMemory()
	before := st.PasswordStorage()
	var rows *passwordRows
	var dialog *adw.PreferencesDialog
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		_, rows = passwordsGroup(m, st, b, dialog)
		rows.fileSwitch.SetActive(!rows.fileSwitch.Active())
		if rows.fileSwitch.State() {
			t.Error("the switch is on while the question is open")
		}
	})
	answer(false)
	onMain(func() {
		if rows.fileSwitch.State() || rows.fileSwitch.Active() {
			t.Errorf("after cancelling: state %v, active %v", rows.fileSwitch.State(), rows.fileSwitch.Active())
		}
	})
	if f.Exists() || st.PasswordStorage() != before {
		t.Errorf("after cancelling: file %v, setting %q", f.Exists(), st.PasswordStorage())
	}

	onMain(func() { rows.fileSwitch.SetActive(!rows.fileSwitch.Active()) })
	onMain(func() {
		if rows.fileSwitch.State() {
			t.Error("the switch is on while the second question is open")
		}
	})
	answer(true)
	// The setting follows on the main loop, after the switch.
	until(t, "the switch not on or the setting not file after the file is in use", func() bool {
		return f.Exists() && rows.fileSwitch.State() && rows.fileSwitch.Active() && st.PasswordStorage() == "file"
	})
	onMain(func() { dialog.ForceClose() })
}

// The switch has the keyboard focus while the question is open (a click
// does not focus it), so it gets the focus back afterwards and the page
// stays where it was.
func TestGTKPasswordFileSwitchKeepsTheFocus(t *testing.T) {
	needGTK(t)
	m, _, b := passwordsWithFile(t, secrets.NoKeyring)
	var focused bool
	real := confirm
	t.Cleanup(func() { confirm = real })
	var rows *passwordRows
	confirm = func(_ gtk.Widgetter, _, _, _ string, _ adw.ResponseAppearance, answer func(bool)) {
		focused = rows.fileSwitch.IsFocus()
		answer(false)
	}
	var dialog *adw.PreferencesDialog
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 500)
		win.Present()
		dialog = adw.NewPreferencesDialog()
		group, r := passwordsGroup(m, settings.NewMemory(), b, dialog)
		rows = r
		page := adw.NewPreferencesPage()
		page.Add(group)
		dialog.Add(page)
		dialog.Present(win)
	})
	until(t, "the switch shown", func() bool { return rows.fileSwitch.Mapped() })
	onMain(func() {
		if rows.fileSwitch.IsFocus() {
			t.Fatal("the switch has the focus before the click")
		}
		rows.fileSwitch.SetActive(true)
		if !focused {
			t.Error("the switch had no focus while the question was open")
		}
		dialog.ForceClose()
		win.Destroy()
	})
}
