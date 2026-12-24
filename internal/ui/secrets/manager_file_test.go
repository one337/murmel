package secrets

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
)

// memKeyring keeps passwords in memory. failSave, when set, makes Save
// fail for the key it returns an error for; failLookup makes every Lookup
// fail; mangle changes what Lookup returns.
type memKeyring struct {
	mu       sync.Mutex
	pw       map[Key]string
	channels map[Key][]ChannelPassword
	// failChannels makes SaveChannels fail; mangleChannels changes what
	// Channels returns.
	failChannels   error
	mangleChannels bool
	failSave       func(Key) error
	failLookup     error
	mangle         bool
	onLookup       func() // called as each Lookup begins
	failDelete     error
	locked         bool // it stays locked; reads fail as failLookup says
}

func newMemKeyring() *memKeyring {
	return &memKeyring{pw: map[Key]string{}, channels: map[Key][]ChannelPassword{}}
}

func (m *memKeyring) Unlock() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locked {
		return refused()
	}
	return nil
}

func (m *memKeyring) Save(k Key, password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSave != nil {
		if err := m.failSave(k); err != nil {
			return err
		}
	}
	m.pw[k] = password
	return nil
}

func (m *memKeyring) Lookup(k Key) (string, error) {
	if m.onLookup != nil {
		m.onLookup()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failLookup != nil {
		return "", m.failLookup
	}
	if m.mangle && m.pw[k] != "" {
		return m.pw[k] + "x", nil
	}
	return m.pw[k], nil
}

func (m *memKeyring) Delete(k Key) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failDelete != nil {
		return m.failDelete
	}
	delete(m.pw, k)
	return nil
}

func (m *memKeyring) Channels(k Key) ([]ChannelPassword, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failLookup != nil {
		return nil, m.failLookup
	}
	if m.mangleChannels {
		return nil, nil
	}
	return m.channels[k], nil
}

func (m *memKeyring) SaveChannels(k Key, list []ChannelPassword) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failChannels != nil {
		return m.failChannels
	}
	if len(list) == 0 {
		delete(m.channels, k)
		return nil
	}
	m.channels[k] = list
	return nil
}

func (m *memKeyring) has(k Key) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pw[k]
}

func settled(t *testing.T, m *Manager) *Manager {
	t.Helper()
	<-m.detected
	return m
}

var k2 = Key{Host: "two.invalid", Port: 2, Username: "b"}

// Without a keyring the file is offered; turned on (which stands for the
// setting "file"), passwords go there; turned off, it is gone with them.
func TestManagerFileOptIn(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	var changes atomic.Int32
	m := settled(t, NewManager(kr, f, detected(NoKeyring), func() { changes.Add(1) }))
	if m.State() != NoKeyring || !m.File().Offered || m.File().Exists {
		t.Fatalf("before: %v %+v", m.State(), m.File())
	}
	if err := m.Save(k, "pw"); !errors.Is(err, ErrNoKeyring) {
		t.Errorf("Save before opting in: %v", err)
	}
	if err := m.UseFile(); err != nil {
		t.Fatal(err)
	}
	if m.State() != InFile || !m.File().Fixed || changes.Load() != 2 {
		t.Errorf("after UseFile: %v, %+v, %d changes", m.State(), m.File(), changes.Load())
	}
	if err := m.Save(k, "pw"); err != nil {
		t.Fatal(err)
	}
	if pw, err := m.Lookup(k); pw != "pw" || err != nil {
		t.Errorf("Lookup: %q, %v", pw, err)
	}
	if kr.has(k) != "" {
		t.Error("the keyring got the password")
	}
	if info := m.File(); info.Count != 1 || info.Path != f.Path() {
		t.Errorf("File: %+v", info)
	}
	if err := m.StopUsingFile(); err != nil {
		t.Fatal(err)
	}
	if m.State() != NoKeyring || f.Exists() || m.File().Fixed {
		t.Errorf("after StopUsingFile: %v, exists %v, %+v", m.State(), f.Exists(), m.File())
	}
}

// With a keyring the file is offered only as a choice (ChooseFile):
// UseFile does not create it.
func TestManagerFileNotWithKeyring(t *testing.T) {
	f := newTestFile(t)
	m := settled(t, NewManager(newMemKeyring(), f, detected(InKeyring), func() {}))
	if info := m.File(); !info.Offered || !info.Keyring {
		t.Errorf("with a keyring: %+v", info)
	}
	if err := m.UseFile(); err == nil || f.Exists() {
		t.Errorf("UseFile with a keyring: %v, exists %v", err, f.Exists())
	}
}

// A keyring that goes away while Murmel runs does not send passwords to
// the file, even with the file there, until the next start.
func TestManagerKeyringGoneNoFile(t *testing.T) {
	s, f := &scripted{}, newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	m := settled(t, NewManager(s, f, detected(InKeyring), func() {}))
	s.fail(gone())
	if err := m.Save(k, "pw"); KindOf(err) != Gone {
		t.Fatalf("Save: %v", err)
	}
	if err := m.Save(k, "pw"); !errors.Is(err, ErrNoKeyring) {
		t.Errorf("Save after Gone: %v", err)
	}
	if m.State() != NoKeyring || m.File().Offered {
		t.Errorf("State %v, offered %v", m.State(), m.File().Offered)
	}
	if keys, _ := f.Entries(); len(keys) != 0 {
		t.Errorf("the file got %v", keys)
	}
	if err := m.UseFile(); err == nil {
		t.Error("UseFile after the keyring went away")
	}
}

// With a keyring and a file left from before, the keyring is read first,
// the file second; saving or forgetting takes the entry out of the file.
func TestManagerFileLeftNextToKeyring(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	for _, e := range []struct {
		k  Key
		pw string
	}{{k, "old"}, {k2, "file"}} {
		if err := f.Save(e.k, e.pw); err != nil {
			t.Fatal(err)
		}
	}
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	if m.State() != InKeyring || m.File().Count != 2 {
		t.Fatalf("%v %+v", m.State(), m.File())
	}
	if pw, err := m.Lookup(k2); pw != "file" || err != nil {
		t.Errorf("Lookup falls back to the file: %q, %v", pw, err)
	}
	if err := m.Save(k, "new"); err != nil {
		t.Fatal(err)
	}
	if kr.has(k) != "new" {
		t.Error("not saved in the keyring")
	}
	if pw, _ := f.Lookup(k); pw != "" {
		t.Errorf("still in the file: %q", pw)
	}
	if err := m.Delete(k2); err != nil {
		t.Fatal(err)
	}
	if pw, _ := f.Lookup(k2); pw != "" {
		t.Errorf("forgotten password still in the file: %q", pw)
	}
}

func fileWithTwo(t *testing.T) *File {
	t.Helper()
	f := newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(k, "one"); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(k2, "two"); err != nil {
		t.Fatal(err)
	}
	return f
}

// Moving puts every password in the keyring, then deletes the file and
// the damaged copies.
func TestManagerMoveToKeyring(t *testing.T) {
	kr, f := newMemKeyring(), fileWithTwo(t)
	damaged := f.Path() + ".corrupt-20260101-000000"
	if err := os.WriteFile(damaged, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var changes atomic.Int32
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() { changes.Add(1) }))
	if err := m.MoveToKeyring(); err != nil {
		t.Fatal(err)
	}
	if kr.has(k) != "one" || kr.has(k2) != "two" {
		t.Errorf("keyring has %q, %q", kr.has(k), kr.has(k2))
	}
	if f.Exists() || len(f.Damaged()) != 0 {
		t.Errorf("left: exists %v, damaged %v", f.Exists(), f.Damaged())
	}
	if changes.Load() != 2 {
		t.Errorf("%d changes", changes.Load())
	}
}

// Any failure while moving keeps the whole file.
func TestManagerMoveFailureKeepsFile(t *testing.T) {
	for name, setup := range map[string]func(*memKeyring){
		"second fails": func(kr *memKeyring) {
			kr.failSave = func(key Key) error {
				if key == k2 {
					return &Error{Kind: Other, msg: "failed"}
				}
				return nil
			}
		},
		"locked":       func(kr *memKeyring) { kr.failSave = func(Key) error { return refused() } },
		"reads differ": func(kr *memKeyring) { kr.mangle = true },
	} {
		kr, f := newMemKeyring(), fileWithTwo(t)
		setup(kr)
		before, _ := os.ReadFile(f.Path())
		m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
		if err := m.MoveToKeyring(); err == nil {
			t.Errorf("%s: no error", name)
		}
		if after, _ := os.ReadFile(f.Path()); string(after) != string(before) {
			t.Errorf("%s: the file changed", name)
		}
		if m.State() != InKeyring {
			t.Errorf("%s: State %v", name, m.State())
		}
	}
}

// Moving is only possible with a keyring and a file.
func TestManagerMoveNeedsKeyringAndFile(t *testing.T) {
	f := fileWithTwo(t)
	m := settled(t, NewManager(newMemKeyring(), f, detected(NoKeyring), func() {}))
	if err := m.MoveToKeyring(); err == nil {
		t.Error("moved without a keyring")
	}
	if !f.Exists() {
		t.Error("file gone")
	}
	m = settled(t, NewManager(newMemKeyring(), newTestFile(t), detected(InKeyring), func() {}))
	if err := m.MoveToKeyring(); err == nil {
		t.Error("moved without a file")
	}
}

// Passwords are left in the file only when there is a keyring and the file
// holds some; an empty file does not count.
func TestFileInfoLeftNextTo(t *testing.T) {
	for _, tt := range []struct {
		state  State
		exists bool
		count  int
		want   bool
	}{
		{InKeyring, true, 2, true},
		{InKeyring, true, 0, false},
		{InKeyring, false, 0, false},
		{InFile, true, 2, false},
		{NoKeyring, true, 2, false},
	} {
		if got := (FileInfo{Exists: tt.exists, Count: tt.count}).LeftNextTo(tt.state); got != tt.want {
			t.Errorf("%v, file %v with %d: %v, want %v", tt.state, tt.exists, tt.count, got, tt.want)
		}
	}
}

// Deleting a password that both the keyring and a file left next to it hold
// changes neither while the keyring stays locked or the file cannot be
// written: the one from the file would count again otherwise. Trying again
// deletes the rest.
func TestManagerDeletesFromTheFileFirst(t *testing.T) {
	kr, f := newMemKeyring(), fileWithTwo(t)
	inFile, _ := f.Lookup(k)
	kr.pw[k], kr.pw[k2] = "newer", "other"
	changes := 0
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() { changes++ }))
	holds := func(what, keyring, file string) {
		t.Helper()
		if left, _ := f.Lookup(k); kr.has(k) != keyring || left != file {
			t.Errorf("%s: keyring %q, file %q, want %q and %q", what, kr.has(k), left, keyring, file)
		}
		if left, _ := f.Lookup(k2); left == "" || kr.has(k2) != "other" {
			t.Errorf("%s: that of another account changed: keyring %q, file %q", what, kr.has(k2), left)
		}
	}
	kr.locked = true // Unlock alone must stop it
	if err := m.Delete(k); KindOf(err) != Refused {
		t.Errorf("locked: %v", err)
	}
	holds("locked", "newer", inFile)
	kr.locked = false

	write := writeAtomic
	t.Cleanup(func() { writeAtomic = write })
	writeAtomic = func(string, []byte) error { return errors.New("no space") }
	var fe *FileError
	if err := m.Delete(k); !errors.As(err, &fe) {
		t.Errorf("file not writable: %v", err)
	}
	holds("file not writable", "newer", inFile)
	writeAtomic = write

	kr.failDelete = &Error{Kind: Other, msg: "x"}
	before := changes
	if err := m.Delete(k); KindOf(err) != Other || errors.As(err, &fe) {
		t.Errorf("keyring fails: %v", err)
	}
	holds("keyring fails", "newer", "")
	if changes == before {
		t.Error("nobody is told that the file changed")
	}
	kr.failDelete = nil
	if err := m.Delete(k); err != nil {
		t.Errorf("again: %v", err)
	}
	holds("again", "", "")
}
