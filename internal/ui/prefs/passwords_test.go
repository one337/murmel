package prefs

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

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
func (fixedPasswords) Save(secrets.Key, string) error     { return nil }
func (fixedPasswords) Lookup(secrets.Key) (string, error) { return "", nil }
func (fixedPasswords) Delete(secrets.Key) error           { return nil }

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
		_, rows := passwordsGroup(pw, b, dialog)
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

// memKeyring is a keyring in memory.
type memKeyring struct {
	mu sync.Mutex
	pw map[secrets.Key]string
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
	return m.pw[k], nil
}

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
		"These damaged copies will be deleted as well:\n~/.local/share/murmel/passwords.json.corrupt-1"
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
	for _, body := range bodies {
		if !strings.Contains(body, "~/.local/share/murmel/passwords.json") || strings.Contains(body, "/home/xy") {
			t.Errorf("body without ~: %q", body)
		}
	}
	if len(bodies) != 2 {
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
		_, rows = passwordsGroup(m, b, dialog)
	})
	onMain(func() {
		if !rows.file.Visible() || rows.file.Active() || rows.move.Visible() {
			t.Errorf("without a file: switch visible %v active %v, move visible %v",
				rows.file.Visible(), rows.file.Active(), rows.move.Visible())
		}
		rows.file.SetActive(true)
	})
	inFile, _ := passwordStorageText(secrets.InFile, false)
	until(t, "file not turned on", func() bool { return f.Exists() && rows.status.Title() == inFile })
	onMain(func() {
		if rows.status.Subtitle() != f.Path() || !rows.file.Active() {
			t.Errorf("status subtitle %q, switch %v", rows.status.Subtitle(), rows.file.Active())
		}
		rows.file.SetActive(false)
	})
	until(t, "file not turned off", func() bool { return !f.Exists() && !rows.file.Active() })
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
		_, rows = passwordsGroup(m, b, dialog)
		rows.file.SetActive(true)
	})
	until(t, "switch stays on", func() bool { return !rows.file.Active() })
	if f.Exists() {
		t.Error("file created after cancelling")
	}
	onMain(func() { dialog.ForceClose() })
}

// With a keyring and passwords left in the file, the Move row moves them
// and disappears; the switch is not offered.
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
		_, rows = passwordsGroup(m, b, dialog)
		if rows.file.Visible() || !rows.move.Visible() || !rows.moveButton.Sensitive() {
			t.Errorf("switch visible %v, move visible %v sensitive %v",
				rows.file.Visible(), rows.move.Visible(), rows.moveButton.Sensitive())
		}
		coreglib.BaseObject(rows.moveButton).Emit("clicked")
	})
	until(t, "move row still shown", func() bool { return !rows.move.Visible() })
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
		_, rows = passwordsGroup(m, b, dialog)
		damaged := f.Damaged()
		if !rows.damaged.Visible() || len(damaged) != 1 || rows.damaged.Subtitle() != damaged[0] {
			t.Errorf("damaged row visible %v subtitle %q, copies %v", rows.damaged.Visible(), rows.damaged.Subtitle(), damaged)
		}
		dialog.ForceClose()
	})
}

// With the setting "file" the status row names the file and the setting;
// the file cannot be switched off and nothing is offered to move, even
// with a password in the file.
func TestGTKPasswordFileSetBySetting(t *testing.T) {
	needGTK(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	f := secrets.NewFile(filepath.Join(t.TempDir(), "passwords.json"))
	m := secrets.Open("file", &memKeyring{pw: map[secrets.Key]string{}}, f,
		func() secrets.State { return secrets.InKeyring }, func() { b.Emit(bus.PasswordStorageChanged{}) })
	if err := m.Save(secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}, "pw"); err != nil {
		t.Fatal(err)
	}
	inFile, _ := passwordStorageText(secrets.InFile, false)
	onMain(func() {
		dialog := adw.NewPreferencesDialog()
		_, rows := passwordsGroup(m, b, dialog)
		want := f.Path() + "\n" + "Set by the password-storage setting"
		if rows.status.Title() != inFile || rows.status.Subtitle() != want {
			t.Errorf("status %q / %q, want %q / %q", rows.status.Title(), rows.status.Subtitle(), inFile, want)
		}
		if rows.file.Visible() || rows.move.Visible() || rows.moveButton.Sensitive() {
			t.Errorf("switch visible %v, move visible %v sensitive %v",
				rows.file.Visible(), rows.move.Visible(), rows.moveButton.Sensitive())
		}
		dialog.ForceClose()
	})
}
