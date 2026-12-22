package connection

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/secrets"
)

// memStore keeps passwords in memory, for tests. Its State is state, or
// InKeyring when unset; err, when set, is what every call returns.
type memStore struct {
	mu      sync.Mutex
	pw      map[secrets.Key]string
	state   secrets.State
	err     error
	saveErr error // returned by Save only
	// channels are the channel passwords; channelsErr is returned by
	// SaveChannels only.
	channels    map[secrets.Key][]secrets.ChannelPassword
	channelsErr error
	lookups     int
	reads       int // calls of Channels
	writes      int // calls of Save, Delete and SaveChannels
	file        secrets.FileInfo
	// locked: reading fails as refused, and so does writing unless the
	// user, asked to unlock it (counted), does so (opens).
	locked, opens bool
	asked         int
	// slow holds every Delete until it is closed (nil: none waits).
	slow chan struct{}
}

// Unlock implements secrets.Store.
func (m *memStore) Unlock() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unlock()
}

// unlock is Unlock with m.mu held.
func (m *memStore) unlock() error {
	if m.locked {
		m.asked++
		m.locked = !m.opens
	}
	if m.locked {
		return errRefused
	}
	return nil
}

// lock locks the store; opens says what the user does when asked.
func (m *memStore) lock(opens bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.locked, m.opens = true, opens
}

func (m *memStore) askedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.asked
}

func (m *memStore) State() secrets.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == secrets.Unknown {
		return secrets.InKeyring
	}
	return m.state
}

func (m *memStore) File() secrets.FileInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.file
}

func (*memStore) UseFile() error                 { return nil }
func (*memStore) StopUsingFile() error           { return nil }
func (*memStore) MoveToKeyring() error           { return nil }
func (*memStore) ChooseFile([]secrets.Key) error { return nil }
func (*memStore) ChooseKeyring() error           { return nil }

func (m *memStore) Save(k secrets.Key, password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writes++
	if err := m.unlock(); err != nil {
		return err
	}
	if m.err != nil {
		return m.err
	}
	if m.saveErr != nil {
		return m.saveErr
	}
	if m.pw == nil {
		m.pw = map[secrets.Key]string{}
	}
	m.pw[k] = password
	return nil
}

func (m *memStore) Lookup(k secrets.Key) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lookups++
	if m.locked {
		return "", errRefused
	}
	if m.err != nil {
		return "", m.err
	}
	return m.pw[k], nil
}

func (m *memStore) Delete(k secrets.Key) error {
	m.mu.Lock()
	slow := m.slow
	m.writes++
	m.mu.Unlock()
	if slow != nil {
		<-slow
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unlock(); err != nil {
		return err
	}
	if m.err != nil {
		return m.err
	}
	delete(m.pw, k)
	return nil
}

func (m *memStore) Channels(k secrets.Key) ([]secrets.ChannelPassword, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads++
	if m.locked {
		return nil, errRefused
	}
	if m.err != nil {
		return nil, m.err
	}
	return m.channels[k], nil
}

func (m *memStore) SaveChannels(k secrets.Key, list []secrets.ChannelPassword) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writes++
	if err := m.unlock(); err != nil {
		return err
	}
	if m.err != nil {
		return m.err
	}
	if m.channelsErr != nil {
		return m.channelsErr
	}
	if m.channels == nil {
		m.channels = map[secrets.Key][]secrets.ChannelPassword{}
	}
	if len(list) == 0 {
		delete(m.channels, k)
		return nil
	}
	m.channels[k] = list
	return nil
}

// stored reports the password stored for k.
func (m *memStore) stored(k secrets.Key) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pw, ok := m.pw[k]
	return pw, ok
}

// eventually polls cond for up to five seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal(what)
}

var testEntry = settings.ServerEntry{Name: "a@one.localhost", Host: "one.localhost", Port: 64738, Username: "a"}

var testKey = secrets.Key{Host: "one.localhost", Port: 64738, Username: "a"}

// Saving a connection puts its password into the controller's store; an
// empty password removes the stored one.
func TestSaveServerUsesTheStore(t *testing.T) {
	m := &memStore{}
	c := &Controller{settings: settings.NewMemory(), passwords: m}
	c.saveServer(testEntry, "secret")
	eventually(t, "password not stored", func() bool { pw, _ := m.stored(testKey); return pw == "secret" })
	c.saveServer(testEntry, "")
	eventually(t, "password not removed", func() bool { _, ok := m.stored(testKey); return !ok })
}

// storedPassword is only ever in the memStore of newPasswordTestController,
// so finding it shows that the form asked that store.
const storedPassword = "only in the test store"

// newPasswordTestController returns a controller with testEntry saved and
// its password storedPassword in a memStore.
func newPasswordTestController(t *testing.T) (*Controller, *memStore) {
	t.Helper()
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	st := settings.NewMemory()
	st.SetServers([]settings.ServerEntry{testEntry})
	m := &memStore{}
	if err := m.Save(testKey, storedPassword); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	win := testWindow(t)
	return &Controller{win: win, appBus: bus.New(nil), settings: st, certs: mgr, passwords: m, appCtx: ctx}, m
}

// Choosing a saved connection fills the form with the password from the
// controller's store.
func TestGTKSavedConnectionFillsStoredPassword(t *testing.T) {
	needGTK(t)
	c, _ := newPasswordTestController(t)
	var f *connectForm
	onMain(func() {
		dialog, form, _ := c.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(c.win)
		f = form
		f.fill(testEntry)
	})
	eventually(t, "stored password not filled in", func() bool {
		var text string
		onMain(func() { text = f.password.Text() })
		return text == storedPassword
	})
}

// Forgetting a saved connection removes its password from the store once
// the time for Undo is over.
func TestGTKForgetRemovesStoredPassword(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	var dialog *adw.Dialog
	onMain(func() {
		d, _, saved := c.newConnectDialog(ui.ConnectRequest{})
		d.Present(c.win)
		dialog = d
		saved.forget(saved.rows[0])
	})
	// It goes when the toast offering Undo goes.
	onMain(func() {
		if !closeToast(dialog) {
			t.Error("no toast offering Undo")
		}
	})
	eventually(t, "password not removed", func() bool { _, ok := m.stored(testKey); return !ok })
}

// setFor sets the store's state and the error its calls return.
func (m *memStore) setFor(state secrets.State, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state, m.err = state, err
}

func (m *memStore) lookupCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lookups
}

var (
	errRefused = fmt.Errorf("saving: %w", &secrets.Error{Kind: secrets.Refused})
	errGone    = &secrets.Error{Kind: secrets.Gone}
	errOther   = &secrets.Error{Kind: secrets.Other}
)

func TestPasswordProblem(t *testing.T) {
	if passwordProblem(nil, false) != "" || passwordProblem(secrets.ErrNoKeyring, true) != "" {
		t.Error("success or no keyring is a problem")
	}
	seen := map[string]bool{}
	for _, err := range []error{errRefused, errGone, errOther, &secrets.FileError{}} {
		for _, removing := range []bool{false, true} {
			text := passwordProblem(err, removing)
			if text == "" || seen[text] {
				t.Errorf("%v removing %v: %q (empty or seen before)", err, removing, text)
			}
			seen[text] = true
		}
	}
}

// A password that cannot be saved after connecting is reported on the
// application bus (the window shows it); no keyring is not reported, nor
// a failed removal when the connection is saved without a password.
func TestGTKSaveServerReportsProblems(t *testing.T) {
	needGTK(t) // the bus delivers on the GLib main loop
	b := bus.New(nil)
	t.Cleanup(b.Close)
	got := make(chan string, 4)
	bus.Subscribe(b, func(ev bus.PasswordProblem) { got <- ev.Text })
	m := &memStore{}
	c := &Controller{settings: settings.NewMemory(), passwords: m, appBus: b}

	m.setFor(secrets.InKeyring, errRefused)
	c.saveServer(testEntry, "secret")
	select {
	case text := <-got:
		if text != passwordProblem(errRefused, false) {
			t.Errorf("reported %q", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not reported")
	}

	// Not reported: no keyring, and tidying up without a password.
	none := &memStore{state: secrets.NoKeyring, err: secrets.ErrNoKeyring}
	(&Controller{settings: settings.NewMemory(), passwords: none, appBus: b}).saveServer(testEntry, "secret")
	locked := &memStore{err: errRefused}
	(&Controller{settings: settings.NewMemory(), passwords: locked, appBus: b}).saveServer(testEntry, "")
	select {
	case text := <-got:
		t.Errorf("reported %q", text)
	case <-time.After(300 * time.Millisecond):
	}
}

// A password the keyring refused can be saved again from the report, as
// long as needed; other problems offer no retry.
func TestGTKSaveServerOffersRetry(t *testing.T) {
	needGTK(t) // the bus delivers on the GLib main loop
	b := bus.New(nil)
	t.Cleanup(b.Close)
	got := make(chan bus.PasswordProblem, 4)
	bus.Subscribe(b, func(ev bus.PasswordProblem) { got <- ev })
	next := func(what string) bus.PasswordProblem {
		t.Helper()
		select {
		case ev := <-got:
			return ev
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: not reported", what)
			return bus.PasswordProblem{}
		}
	}
	m := &memStore{}
	c := &Controller{settings: settings.NewMemory(), passwords: m, appBus: b}

	m.setFor(secrets.InKeyring, errRefused)
	c.saveServer(testEntry, "secret")
	first := next("refused")
	if first.Retry == nil {
		t.Fatal("a refused save offers no retry")
	}
	first.Retry()
	again := next("refused again")
	if again.Text != first.Text || again.Retry == nil {
		t.Fatalf("refused again: %q, retry %v; want the same report", again.Text, again.Retry != nil)
	}
	m.setFor(secrets.InKeyring, nil)
	again.Retry()
	eventually(t, "the password saved", func() bool { pw, _ := m.stored(testKey); return pw == "secret" })
	select {
	case ev := <-got:
		t.Errorf("reported %q after it worked", ev.Text)
	case <-time.After(300 * time.Millisecond):
	}

	for _, err := range []error{errGone, errOther, &secrets.FileError{}} {
		m.setFor(secrets.InKeyring, err)
		c.saveServer(testEntry, "secret")
		if ev := next(err.Error()); ev.Retry != nil {
			t.Errorf("%v: retry offered", err)
		}
	}
}

// The switch says where the password goes. It is on for a saved connection
// and off for another one, which it saves as well; without a keyring it
// cannot be turned on and says why.
func TestGTKRememberRow(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		state      secrets.State
		saved      bool
		sub        string
		switchable bool
	}{
		{secrets.InKeyring, true, "Stored in your keyring", true},
		{secrets.InKeyring, false, "Also saves the connection, the password in your keyring", true},
		{secrets.InFile, true, "Stored in an unencrypted file", true},
		{secrets.InFile, false, "Also saves the connection, the password in an unencrypted file", true},
		{secrets.NoKeyring, true, "No keyring found, see Preferences", false},
		{secrets.NoKeyring, false, "No keyring found, see Preferences", false},
	} {
		onMain(func() {
			row := rememberRow(tt.state, tt.saved)
			if row.Active() != (tt.saved && tt.switchable) || row.Sensitive() != tt.switchable || row.Subtitle() != tt.sub {
				t.Errorf("%v, saved %v: active %v, sensitive %v, subtitle %q", tt.state, tt.saved, row.Active(), row.Sensitive(), row.Subtitle())
			}
			setRemember(row, true)
			if row.Active() != tt.switchable {
				t.Errorf("%v, saved %v: turned on, it is %v", tt.state, tt.saved, row.Active())
			}
		})
	}
}

// The form says where the password goes with the connection.
func TestSavedAsText(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range []secrets.State{secrets.InKeyring, secrets.NoKeyring, secrets.InFile} {
		text := savedAsText(s, "a@one.localhost")
		if seen[text] || !strings.Contains(text, "a@one.localhost") {
			t.Errorf("%v: %q", s, text)
		}
		seen[text] = true
	}
}

// Whether passwords are left in the unencrypted file next to a keyring is
// reported at start and again after every change of the storage: only a
// keyring with the file still there and holding passwords counts, never
// an empty file, the chosen file or a missing keyring.
func TestGTKLeftPasswordsReported(t *testing.T) {
	needGTK(t) // the bus delivers on the GLib main loop
	b := bus.New(nil)
	defer b.Close()
	got := make(chan bool, 8)
	bus.Subscribe(b, func(ev bus.UnencryptedPasswordsLeft) { got <- ev.Left })
	problems := make(chan string, 8)
	bus.Subscribe(b, func(ev bus.PasswordProblem) { problems <- ev.Text })
	next := func(what string) bool {
		t.Helper()
		select {
		case left := <-got:
			return left
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nothing reported", what)
			return false
		}
	}
	m := &memStore{state: secrets.InKeyring, file: secrets.FileInfo{Exists: true, Count: 2}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &Controller{passwords: m, appBus: b, appCtx: ctx}
	c.reportLeftPasswords()
	if !next("at start") {
		t.Error("keyring and file at start: not reported as left")
	}
	for _, step := range []struct {
		name   string
		state  secrets.State
		exists bool
		count  int
		want   bool
	}{
		{"file chosen", secrets.InFile, true, 2, false},
		{"no keyring", secrets.NoKeyring, true, 2, false},
		{"keyring again", secrets.InKeyring, true, 2, true},
		{"an empty file left behind", secrets.InKeyring, true, 0, false},
		{"one password again", secrets.InKeyring, true, 1, true},
		{"moved", secrets.InKeyring, false, 0, false},
	} {
		m.mu.Lock()
		m.state, m.file.Exists, m.file.Count = step.state, step.exists, step.count
		m.mu.Unlock()
		b.Emit(bus.PasswordStorageChanged{})
		if left := next(step.name); left != step.want {
			t.Errorf("%s: left %v, want %v", step.name, left, step.want)
		}
	}
	select {
	case text := <-problems:
		t.Errorf("passwords left in the file reported as a problem: %q", text)
	default:
	}
}

// The form says when the password will not be saved with the connection,
// also when that turns out while it is open, and then looks nothing up.
func TestGTKFormWithoutKeyring(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	var f *connectForm
	var m2 *manager
	onMain(func() {
		var dialog *adw.Dialog
		dialog, m2 = c.newManager(ui.ConnectRequest{Host: "one.localhost", Username: "new"})
		dialog.Present(c.win)
		f = m2.form
		if got := m2.savedAs.Text(); !m2.savedAs.Visible() || got != "Will be saved as new@one.localhost" {
			t.Errorf("with a keyring: %q", got)
		}
	})
	m.setFor(secrets.NoKeyring, secrets.ErrNoKeyring)
	c.appBus.Emit(bus.PasswordStorageChanged{})
	want := fmt.Sprintf(i18n.Tr("Will be saved as %s, without the password"), "new@one.localhost")
	eventually(t, "text not updated", func() (ok bool) {
		onMain(func() { ok = m2.savedAs.Visible() && m2.savedAs.Text() == want })
		return ok
	})
	before := m.lookupCount()
	onMain(func() { f.fill(testEntry) })
	time.Sleep(200 * time.Millisecond)
	onMain(func() {
		if !f.pwField.known() || f.password.Text() != "" {
			t.Error("the field waits for a lookup")
		}
	})
	if m.lookupCount() != before {
		t.Error("looked up without a keyring")
	}
}

// The password field says that the password is not saved while there is
// nowhere to save it, and follows when that changes with the dialog open.
func TestGTKPasswordTitleWithoutKeyring(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	var f *connectForm
	title := func() string {
		var s string
		onMain(func() { s = f.password.Title() })
		return s
	}
	m.setFor(secrets.NoKeyring, secrets.ErrNoKeyring)
	onMain(func() {
		dialog, form, _ := c.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(c.win)
		f = form
	})
	notSaved := i18n.Tr("Server Password (not saved)")
	if got := title(); got != notSaved {
		t.Errorf("without a keyring: %q", got)
	}
	for _, state := range []secrets.State{secrets.InKeyring, secrets.InFile, secrets.NoKeyring} {
		m.setFor(state, nil)
		c.appBus.Emit(bus.PasswordStorageChanged{})
		want := i18n.Tr("Server Password")
		if state == secrets.NoKeyring {
			want = notSaved
		}
		eventually(t, fmt.Sprintf("title not updated for state %v", state), func() bool { return title() == want })
	}
}

// Why a saved password could not be read is sorted only by the general
// failure kinds, the same for every keyring.
func TestUnreadableTitle(t *testing.T) {
	unread, keyringErr := i18n.Tr("Couldn't read password"), i18n.Tr("Keyring error")
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"no keyring", secrets.ErrNoKeyring, ""},
		{"refused", errRefused, unread},
		{"file", &secrets.FileError{}, unread},
		{"other", errOther, keyringErr},
		{"gone", errGone, keyringErr},
		{"plain error", errors.New("x"), keyringErr},
	} {
		if got := unreadableTitle(tc.err); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A keyring that fails with an error is named in the field's title.
func TestGTKKeyringErrorIsShown(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	m.setFor(secrets.InKeyring, errOther)
	var f *connectForm
	onMain(func() {
		dialog, form, _ := c.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(c.win)
		f = form
		f.fill(testEntry)
	})
	want := i18n.Tr("Keyring error")
	eventually(t, "keyring error not shown", func() bool {
		var title string
		var warning bool
		onMain(func() { title, warning = f.password.Title(), f.password.HasCSSClass("warning") })
		return title == want && warning
	})
}

// A saved password that cannot be read (locked keyring) is named in the
// field's title until the user types.
func TestGTKUnreadablePasswordIsShown(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	m.setFor(secrets.InKeyring, errRefused)
	var f *connectForm
	var normal string
	onMain(func() {
		dialog, form, _ := c.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(c.win)
		f = form
		normal = f.password.Title()
		f.fill(testEntry)
	})
	unreadable := i18n.Tr("Couldn't read password")
	eventually(t, "unreadable password not shown", func() bool {
		var title string
		onMain(func() { title = f.password.Title() })
		return title == unreadable
	})
	onMain(func() {
		if f.pwField.known() {
			t.Error("an unread password counts as known")
		}
		f.password.SetText("typed")
		if f.password.Title() != normal {
			t.Errorf("title %q after typing", f.password.Title())
		}
	})
}

// A password that cannot be removed when a saved connection is forgotten
// is reported in the connect dialog itself.
func TestGTKForgetProblemShowsInTheDialog(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	m.setFor(secrets.InKeyring, errRefused)
	var dialog *adw.Dialog
	onMain(func() {
		d, _, saved := c.newConnectDialog(ui.ConnectRequest{})
		d.Present(c.win)
		dialog = d
		saved.forget(saved.rows[0])
	})
	// The store is asked when the toast offering Undo goes.
	onMain(func() {
		if !closeToast(dialog) {
			t.Error("no toast offering Undo")
		}
	})
	want := passwordProblem(errRefused, true)
	eventually(t, "no toast in the dialog", func() bool {
		found := false
		onMain(func() { found = hasLabel(dialog.Child(), want) })
		return found
	})
}

// hasLabel reports whether a label below w shows text.
func hasLabel(w gtk.Widgetter, text string) bool {
	if w == nil {
		return false
	}
	base := gtk.BaseWidget(w)
	if l, ok := w.(*gtk.Label); ok && l.Label() == text {
		return true
	}
	for child := base.FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if hasLabel(child, text) {
			return true
		}
	}
	return false
}

// findButton returns the button below w labelled label, or nil.
func findButton(w gtk.Widgetter, label string) *gtk.Button {
	if w == nil {
		return nil
	}
	if b, ok := w.(*gtk.Button); ok && b.Label() == label {
		return b
	}
	for child := gtk.BaseWidget(w).FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if b := findButton(child, label); b != nil {
			return b
		}
	}
	return nil
}
