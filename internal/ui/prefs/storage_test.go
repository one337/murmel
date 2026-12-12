package prefs

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/secrets"
)

var storageKey = secrets.Key{Host: "example.invalid", Port: 1, Username: "a"}

// storageCase is the Passwords group over a real Manager: keyring says
// whether detection finds one, storage is the setting Murmel started with,
// and the file holds "in file" when withFile.
type storageCase struct {
	kr     *memKeyring
	f      *secrets.File
	m      *secrets.Manager
	st     settings.Settings
	b      *bus.Bus
	rows   *passwordRows
	dialog *adw.PreferencesDialog
}

func newStorageCase(t *testing.T, keyring bool, storage string, withFile bool) *storageCase {
	t.Helper()
	c := &storageCase{kr: &memKeyring{pw: map[secrets.Key]string{}}, st: settings.NewMemory(), b: bus.New(nil)}
	t.Cleanup(c.b.Close)
	c.st.SetPasswordStorage(storage)
	c.st.SetServers([]settings.ServerEntry{{Name: "a@example.invalid:1", Host: storageKey.Host, Port: storageKey.Port, Username: storageKey.Username}})
	c.f = secrets.NewFile(filepath.Join(t.TempDir(), "passwords.json"))
	if withFile {
		if err := c.f.Create(); err != nil {
			t.Fatal(err)
		}
		if err := c.f.Save(storageKey, "in file"); err != nil {
			t.Fatal(err)
		}
	}
	detected := secrets.NoKeyring
	if keyring {
		detected = secrets.InKeyring
	}
	c.m = secrets.Open(storage, c.kr, c.f, func() secrets.State { return detected }, func() { c.b.Emit(bus.PasswordStorageChanged{}) })
	for deadline := time.Now().Add(5 * time.Second); c.m.State() == secrets.Unknown || !c.m.File().Offered; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no detection")
		}
	}
	onMain(func() {
		c.dialog = adw.NewPreferencesDialog()
		_, c.rows = passwordsGroup(c.m, c.st, c.b, c.dialog)
	})
	t.Cleanup(func() { onMain(func() { c.dialog.ForceClose() }) })
	return c
}

// flip turns the switch on or off, as a click does.
func (c *storageCase) flip(on bool) {
	onMain(func() {
		if c.rows.fileSwitch.Active() != on {
			c.rows.fileSwitch.SetActive(on)
		}
	})
}

// settle waits until state, setting, switch and move row agree.
func (c *storageCase) settle(t *testing.T, what string, state secrets.State, storage string) {
	t.Helper()
	until(t, what+": state "+state.String()+", setting "+storage, func() bool {
		return c.m.State() == state && c.st.PasswordStorage() == storage &&
			c.rows.fileSwitch.State() == (state == secrets.InFile) && c.rows.file.Visible() && !c.rows.move.Visible()
	})
}

// answerConfirmBodies is answerConfirm that also records the bodies.
func answerConfirmBodies(t *testing.T, ok bool) func() (headings, bodies []string) {
	var mu sync.Mutex
	var hs, bs []string
	real := confirm
	t.Cleanup(func() { confirm = real })
	confirm = func(_ gtk.Widgetter, heading, body, _ string, _ adw.ResponseAppearance, answer func(bool)) {
		mu.Lock()
		hs, bs = append(hs, heading), append(bs, body)
		mu.Unlock()
		answer(ok)
	}
	return func() ([]string, []string) {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), hs...), append([]string(nil), bs...)
	}
}

// With a keyring, turning the switch on copies the saved connections'
// passwords from the keyring into the file and sets "file"; turning it off
// moves them back and sets "auto". No restart: the state follows at once.
func TestGTKStorageSwitchWithKeyring(t *testing.T) {
	needGTK(t)
	c := newStorageCase(t, true, "auto", false)
	if err := c.kr.Save(storageKey, "from keyring"); err != nil {
		t.Fatal(err)
	}
	asked := answerConfirmBodies(t, true)
	onMain(func() {
		if want := "Also for sessions without a keyring, such as Steam Game Mode. Anyone who can read your files can read them"; c.rows.file.Subtitle() != want {
			t.Errorf("subtitle %q", c.rows.file.Subtitle())
		}
	})
	c.settle(t, "before", secrets.InKeyring, "auto")
	c.flip(true)
	c.settle(t, "switched on", secrets.InFile, "file")
	if pw, _ := c.f.Lookup(storageKey); pw != "from keyring" {
		t.Errorf("file has %q", pw)
	}
	if err := c.m.Save(storageKey, "changed"); err != nil {
		t.Fatal(err)
	}
	c.flip(false)
	c.settle(t, "switched off", secrets.InKeyring, "auto")
	if c.f.Exists() {
		t.Error("the file is still there")
	}
	if pw, _ := c.kr.Lookup(storageKey); pw != "changed" {
		t.Errorf("keyring has %q", pw)
	}
	if hs, _ := asked(); len(hs) != 2 || hs[0] != "Copy Passwords to an Unencrypted File?" || hs[1] != "Move Passwords to Your Keyring?" {
		t.Errorf("asked %q", hs)
	}
}

// Without a keyring, turning the switch on creates the file and sets
// "file"; turning it off deletes it after saying that nothing is saved
// then, and sets "auto" – also when Murmel started with "file".
func TestGTKStorageSwitchWithoutKeyring(t *testing.T) {
	needGTK(t)
	c := newStorageCase(t, false, "auto", false)
	asked := answerConfirmBodies(t, true)
	onMain(func() {
		if want := "Anyone who can read your files can read them"; c.rows.file.Subtitle() != want {
			t.Errorf("subtitle %q", c.rows.file.Subtitle())
		}
	})
	c.settle(t, "before", secrets.NoKeyring, "auto")
	c.flip(true)
	c.settle(t, "switched on", secrets.InFile, "file")
	if !c.f.Exists() {
		t.Error("no file")
	}

	c = newStorageCase(t, false, "file", true)
	c.settle(t, "started with file", secrets.InFile, "file")
	c.flip(false)
	c.settle(t, "switched off", secrets.NoKeyring, "auto")
	if c.f.Exists() {
		t.Error("the file is still there")
	}
	hs, bs := asked()
	if len(hs) != 2 || hs[0] != "Save Passwords Unencrypted?" || hs[1] != "Delete Saved Passwords?" {
		t.Errorf("asked %q", hs)
	} else if want := "Without a keyring, no passwords are saved after that."; len(bs[1]) < len(want) || bs[1][len(bs[1])-len(want):] != want {
		t.Errorf("delete body %q", bs[1])
	}
}

// Declined or failed, nothing changes: the switch shows the state again,
// the setting stays.
func TestGTKStorageSwitchDeclinedOrFailed(t *testing.T) {
	needGTK(t)
	c := newStorageCase(t, true, "auto", false)
	answerConfirmBodies(t, false)
	c.flip(true)
	c.settle(t, "declined", secrets.InKeyring, "auto")
	if c.f.Exists() {
		t.Error("declined: a file was created")
	}

	c = newStorageCase(t, true, "auto", false)
	answerConfirmBodies(t, true)
	// a password the keyring cannot give back: the copy fails
	c.kr.mu.Lock()
	c.kr.failLookup = true
	c.kr.mu.Unlock()
	onMain(func() { c.dialog.Present(nil) }) // its toasts show only while it is shown
	c.flip(true)
	// The state is the one from before: wait for the copy to end, as the
	// user sees it, before looking for a file.
	until(t, "the toast that the copy failed", func() bool {
		return hasText(c.dialog, "Passwords not copied to the file")
	})
	c.settle(t, "failed", secrets.InKeyring, "auto")
	if c.f.Exists() {
		t.Error("failed: a file was left")
	}
}

// Started with "file" next to a keyring, the switch is on and offers the
// keyring; there is neither a move row nor a left-over notice.
func TestGTKStorageFileChosenNextToKeyring(t *testing.T) {
	needGTK(t)
	c := newStorageCase(t, true, "file", true)
	c.settle(t, "started with file", secrets.InFile, "file")
	onMain(func() {
		inFile, _ := passwordStorageText(secrets.InFile, false)
		if c.rows.status.Title() != inFile || c.rows.status.Subtitle() != shownFile(c.m.File()).Path {
			t.Errorf("status %q / %q", c.rows.status.Title(), c.rows.status.Subtitle())
		}
	})
}

// hasText reports whether a label below w shows text (main loop only).
func hasText(w gtk.Widgetter, text string) bool {
	if l, ok := w.(*gtk.Label); ok && l.Label() == text {
		return true
	}
	for child := gtk.BaseWidget(w).FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if hasText(child, text) {
			return true
		}
	}
	return false
}
