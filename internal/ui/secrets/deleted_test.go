package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func chans(password string, channels ...string) ChannelPassword {
	return ChannelPassword{Password: password, Channels: channels}
}

func mustDo(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// inFileWithKeyring keeps passwords in f although there is the keyring kr.
func inFileWithKeyring(t *testing.T, kr Store, f *File) *Manager {
	t.Helper()
	return settled(t, Open("file", kr, f, detected(InKeyring), func() {}))
}

// notes is how many accounts have a note of something deleted.
func notes(t *testing.T, f *File) int {
	t.Helper()
	keys, err := f.Deleted()
	mustDo(t, err)
	return len(keys)
}

// noKeyring keeps passwords in f, or nowhere without it, as there is no
// keyring.
func noKeyring(t *testing.T, f *File) *Manager {
	t.Helper()
	return settled(t, NewManager(newMemKeyring(), f, detected(NoKeyring), func() {}))
}

func withKeyring(t *testing.T, kr Store, f *File) *Manager {
	t.Helper()
	return settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
}

// What is deleted while passwords are in the file is not asked of the
// keyring then, and gone from it once it is in use again. Neither file says
// what a deleted password was.
func TestDeletedInTheFileLeavesTheKeyring(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	k3 := Key{Host: "three.invalid", Port: 3, Username: "c"}
	kr.pw = map[Key]string{k: "secret-one", k2: "two", k3: "three"}
	kr.channels = map[Key][]ChannelPassword{
		k:  {chans("secret-lobby", "Lobby"), chans("bar", "Bar"), {Password: "secret-noted", Note: "mine"}, {Password: "secret-bare"}},
		k2: {chans("ch-two", "Two")},
	}
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	mustDo(t, m.ChooseFile([]Key{k, k2})) // k3 is not a saved server
	kr.locked, kr.failLookup, kr.failDelete = true, refused(), refused()

	mustDo(t, m.Delete(k), m.SaveChannels(k, []ChannelPassword{chans("bar", "Bar")}))
	mustDo(t, m.Delete(k2), m.SaveChannels(k2, nil))
	data, err := os.ReadFile(f.Path())
	mustDo(t, err)
	noteData, err := os.ReadFile(f.notesPath())
	mustDo(t, err)
	if s := string(noteData); strings.Contains(s+string(data), "secret") || !strings.Contains(s, "Lobby") || !strings.Contains(s, "mine") {
		t.Errorf("the files say\n%s\n%s", data, s)
	}
	if got := mode(t, f.notesPath()); got != 0o600 {
		t.Errorf("mode %v", got)
	}

	// The keyring stays locked: nothing changes, and it can be tried again.
	if err := m.ChooseKeyring(); KindOf(err) != Refused {
		t.Errorf("with a locked keyring: %v", err)
	}
	if m.State() != InFile || kr.pw[k] != "secret-one" {
		t.Errorf("after that: %v, the keyring has %q", m.State(), kr.pw[k])
	}
	if pw, err := m.Lookup(k); pw != "" || err != nil {
		t.Errorf("the deleted password is used: %q, %v", pw, err)
	}

	kr.locked, kr.failLookup, kr.failDelete = false, nil, nil
	mustDo(t, m.ChooseKeyring())
	if kr.pw[k] != "" || kr.pw[k2] != "" || kr.pw[k3] != "three" {
		t.Errorf("the keyring has %v", kr.pw)
	}
	if got := kr.channels[k]; !sameChannels(got, []ChannelPassword{chans("bar", "Bar")}) || len(kr.channels[k2]) != 0 {
		t.Errorf("the keyring has the channels %v", kr.channels)
	}
	if m.State() != InKeyring || f.Exists() {
		t.Errorf("state %v, file there %v", m.State(), f.Exists())
	}
}

// When the keyring fails to delete, the file stays in use and the notes stay.
func TestDeletedStaysNotedWhenTheKeyringFails(t *testing.T) {
	lobby, bar := chans("lobby", "Lobby"), chans("bar", "Bar")
	for name, c := range map[string]struct {
		left []ChannelPassword
		fail func(kr *memKeyring, err error)
	}{
		"server password":       {nil, func(kr *memKeyring, err error) { kr.failDelete = err }},
		"all channel passwords": {nil, func(kr *memKeyring, err error) { kr.failChannels = err }},
		"one channel password":  {[]ChannelPassword{bar}, func(kr *memKeyring, err error) { kr.failChannels = err }},
	} {
		kr, f := newMemKeyring(), newTestFile(t)
		kr.pw[k], kr.channels[k] = "one", []ChannelPassword{lobby, bar}
		m := inFileWithKeyring(t, kr, f)
		mustDo(t, m.SaveChannels(k, kr.channels[k]), m.Delete(k), m.SaveChannels(k, c.left))
		c.fail(kr, &Error{Kind: Other, msg: "failed"})
		mustDo(t, m.file.SaveChannels(k, nil)) // nothing to move that would fail as well
		for _, op := range []func() error{m.ChooseKeyring, m.ChooseKeyring} {
			if err := op(); err == nil {
				t.Errorf("%s: moved although the keyring failed", name)
			}
		}
		if m.State() != InFile || notes(t, f) != 1 {
			t.Errorf("%s: state %v, %d notes", name, m.State(), notes(t, f))
		}
		c.fail(kr, nil)
		mustDo(t, m.ChooseKeyring())
		if kr.pw[k] != "" || !sameChannels(kr.channels[k], c.left) {
			t.Errorf("%s: the keyring has %q and %v", name, kr.pw[k], kr.channels[k])
		}
	}
}

// A password the file still has was not deleted itself, whatever is noted
// for its channels: the keyring keeps it.
func TestKeyringKeepsWhatTheFileHas(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.channels[k] = []ChannelPassword{chans("a", "One"), chans("never", "Never")}
	kr.channels[k2] = cloneChannels(kr.channels[k])
	m := noKeyring(t, f)
	mustDo(t, m.UseFile(), m.SaveChannels(k, []ChannelPassword{chans("a", "One")}), m.SaveChannels(k, []ChannelPassword{chans("a", "Two")}),
		m.SaveChannels(k2, nil), m.SaveChannels(k2, []ChannelPassword{chans("a", "Two")}))
	m = withKeyring(t, kr, f)
	mustDo(t, m.Unlock())
	if got, want := kr.channels[k], []ChannelPassword{chans("a"), chans("never", "Never")}; !sameChannels(got, want) {
		t.Errorf("one channel taken: %v, want %v", got, want)
	}
	if got, want := kr.channels[k2], []ChannelPassword{chans("a", "One")}; !sameChannels(got, want) {
		t.Errorf("all deleted and one saved again: %v, want %v", got, want)
	}
}

// A password saved in the place of a deleted one counts.
func TestNewPasswordAfterADeletedOne(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.pw[k] = "old"
	kr.channels[k] = []ChannelPassword{chans("old-lobby", "Lobby", "Bar"), chans("other", "Other")}
	m := inFileWithKeyring(t, kr, f)
	mustDo(t, m.SaveChannels(k, kr.channels[k]), m.Delete(k), m.Save(k, "new"))
	for _, ch := range []string{"Lobby", "Bar"} { // a new one for each channel, as after entering it
		list, err := m.Channels(k)
		mustDo(t, err, m.SaveChannels(k, NoteChannel(list, "new-lobby", ch, true)))
	}
	mustDo(t, m.ChooseKeyring())
	if kr.pw[k] != "new" {
		t.Errorf("the keyring has %q", kr.pw[k])
	}
	want := []ChannelPassword{chans("other", "Other"), chans("new-lobby", "Lobby", "Bar")}
	if got := kr.channels[k]; !sameChannels(got, want) {
		t.Errorf("the keyring has the channels %v, want %v", got, want)
	}
}

// A channel taken from a password that stays does not come back, and one
// deleted and added again stays.
func TestChannelTakenFromAPassword(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.channels[k] = []ChannelPassword{{Password: "a", Channels: []string{"One", "Two"}, Note: "old"}, chans("b", "Three")}
	m := inFileWithKeyring(t, kr, f)
	mustDo(t, m.SaveChannels(k, kr.channels[k]),
		m.SaveChannels(k, []ChannelPassword{{Password: "a", Channels: []string{"Two"}, Note: "new"}}),
		m.SaveChannels(k, []ChannelPassword{{Password: "a", Channels: []string{"Two"}, Note: "new"}, chans("b", "Three")}))
	mustDo(t, m.ChooseKeyring())
	want := []ChannelPassword{{Password: "a", Channels: []string{"Two"}, Note: "new"}, chans("b", "Three")}
	if got := kr.channels[k]; !sameChannels(got, want) {
		t.Errorf("the keyring has %v, want %v", got, want)
	}
}

// Channel passwords that the file never had stay in the keyring, unless
// they are only for channels whose password was deleted or the whole
// connection was.
func TestKeyringPasswordsTheFileNeverHad(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	only := []ChannelPassword{chans("keyring", "Only"), {Password: "bare"}, chans("both", "Lobby", "Only")}
	kr.channels[k], kr.channels[k2] = cloneChannels(only), cloneChannels(only)
	m := inFileWithKeyring(t, kr, f)
	for _, key := range []Key{k, k2} {
		mustDo(t, m.SaveChannels(key, []ChannelPassword{chans("file", "Lobby")}))
	}
	mustDo(t, m.Delete(k), m.Save(k, "again")) // the connection is still there
	mustDo(t, m.SaveChannels(k, nil))
	mustDo(t, m.Delete(k2), m.SaveChannels(k2, nil)) // as when a connection is deleted
	mustDo(t, m.ChooseKeyring())
	only[2].Channels = []string{"Only"}
	if kr.pw[k] != "again" || !sameChannels(kr.channels[k], only) {
		t.Errorf("the keyring has %q and %v", kr.pw[k], kr.channels[k])
	}
	if len(kr.channels[k2]) != 0 {
		t.Errorf("the deleted connection still has %v", kr.channels[k2])
	}
}

// A keyring that is back while the file is still there: what the file
// notes as deleted is not used, not copied and not left there.
func TestDeletedWithTheKeyringBack(t *testing.T) {
	setup := func(t *testing.T) (*memKeyring, *File, *Manager) {
		kr, f := newMemKeyring(), newTestFile(t)
		mustDo(t, f.Create())
		without := noKeyring(t, f)
		mustDo(t, without.Delete(k), without.SaveChannels(k, nil))
		kr.pw[k], kr.channels[k] = "old", []ChannelPassword{chans("lobby", "Lobby")}
		return kr, f, withKeyring(t, kr, f)
	}

	kr, f, m := setup(t)
	kr.failDelete = errors.New("failed")
	if pw, err := m.Lookup(k); pw != "" || err != nil {
		t.Errorf("Lookup: %q, %v", pw, err)
	}
	if list, err := m.Channels(k); len(list) != 0 || err != nil {
		t.Errorf("Channels: %v, %v", list, err)
	}
	if err := m.Unlock(); err != nil || notes(t, f) != 1 {
		t.Errorf("Unlock: %v, %d notes", err, notes(t, f))
	}
	kr.failDelete = nil
	if err := m.Unlock(); err != nil || kr.pw[k] != "" || len(kr.channels[k]) != 0 || notes(t, f) != 0 {
		t.Errorf("Unlock: %v, the keyring has %q and %v, %d notes", err, kr.pw[k], kr.channels[k], notes(t, f))
	}

	kr, f, m = setup(t)
	mustDo(t, m.Save(k, "new"), m.SaveChannels(k, []ChannelPassword{chans("new", "Lobby")}))
	if pw, _ := m.Lookup(k); pw != "new" || kr.pw[k] != "new" || notes(t, f) != 0 {
		t.Errorf("after saving a new one: %q, the keyring has %q, %d notes", pw, kr.pw[k], notes(t, f))
	}
	if list, _ := m.Channels(k); !sameChannels(list, []ChannelPassword{chans("new", "Lobby")}) {
		t.Errorf("after saving a new one: %v", list)
	}

	_, f, m = setup(t)
	mustDo(t, m.Delete(k), m.SaveChannels(k, nil))
	if notes(t, f) != 0 {
		t.Error("deleted from the keyring, and still noted")
	}

	kr, f, m = setup(t)
	kr.failDelete = errors.New("failed") // it stays in the keyring, and noted
	mustDo(t, m.ChooseFile([]Key{k}))
	if pw, _ := f.Lookup(k); pw != "" {
		t.Errorf("copied to the file: %q", pw)
	}
	if list, _ := f.Channels(k); len(list) != 0 {
		t.Errorf("copied to the file: %v", list)
	}

	kr, f, m = setup(t)
	kr.locked = true
	if err := m.StopUsingFile(); KindOf(err) != Refused || !f.Exists() {
		t.Errorf("StopUsingFile with a locked keyring: %v, file there %v", err, f.Exists())
	}
	kr.locked = false
	mustDo(t, m.StopUsingFile())
	if kr.pw[k] != "" || f.Exists() {
		t.Errorf("StopUsingFile: the keyring has %q, file there %v", kr.pw[k], f.Exists())
	}
}

// Without a keyring and without a file, deleting makes none.
func TestDeletingMakesNoFileWithoutAKeyring(t *testing.T) {
	f := newTestFile(t)
	m := settled(t, Open("file", newMemKeyring(), f, detected(NoKeyring), func() {}))
	mustDo(t, m.Delete(k), m.SaveChannels(k, nil))
	if f.Exists() {
		t.Error("there is a file")
	}
}

// A file of a newer version is not changed: deleting says so.
func TestForgetInANewerFile(t *testing.T) {
	f := newTestFile(t)
	mustDo(t, os.MkdirAll(filepath.Dir(f.Path()), 0o700), os.WriteFile(f.Path(), []byte(`{"version":99,"passwords":[]}`), 0o600))
	var fe *FileError
	if err := f.Forget(k); !errors.As(err, &fe) {
		t.Errorf("Forget: %v", err)
	}
}

// The file is turned off while there is no keyring: what was deleted stays
// noted, without the file being in use, and leaves the keyring once that is
// back and unlocked. The rest of the keyring stays.
func TestDeletedStaysNotedWithoutTheFile(t *testing.T) {
	for name, unlocks := range map[string]func(m *Manager) error{
		"Unlock":          (*Manager).Unlock,
		"Save another":    func(m *Manager) error { return m.Save(k2, "two") },
		"Delete another":  func(m *Manager) error { return errors.Join(m.Delete(k2), m.Save(k2, "two")) },
		"Lookup another":  func(m *Manager) error { _, err := m.Lookup(k2); return err },
		"Lookup this one": func(m *Manager) error { _, err := m.Lookup(k); return err },
		"ChooseFile":      func(m *Manager) error { return m.ChooseFile([]Key{k, k2}) },
	} {
		kr, f := newMemKeyring(), newTestFile(t)
		all := []ChannelPassword{chans("lobby", "Lobby"), {Password: "a", Channels: []string{"One", "Two"}}, chans("never", "Never")}
		kr.pw[k], kr.pw[k2] = "one", "two"
		kr.channels[k], kr.channels[k2] = cloneChannels(all), cloneChannels(all)
		m := noKeyring(t, f)
		mustDo(t, m.UseFile(), m.SaveChannels(k, all[:2]))
		mustDo(t, m.Delete(k), m.SaveChannels(k, []ChannelPassword{chans("a", "Two")}))
		mustDo(t, m.StopUsingFile())
		if f.Exists() || m.State() != NoKeyring || notes(t, f) != 1 {
			t.Fatalf("%s: file there %v, state %v, %d notes", name, f.Exists(), m.State(), notes(t, f))
		}
		if m := noKeyring(t, f); m.State() != NoKeyring {
			t.Errorf("%s: started again: state %v", name, m.State())
		}

		kr.locked, kr.failLookup, kr.failDelete = true, refused(), refused()
		m = withKeyring(t, kr, f)
		if err := m.Unlock(); KindOf(err) != Refused || notes(t, f) != 1 {
			t.Errorf("%s: locked: %v, %d notes", name, err, notes(t, f))
		}
		kr.locked, kr.failLookup = false, nil
		want := []ChannelPassword{chans("a", "Two"), chans("never", "Never")}
		if pw, err := m.Lookup(k); pw != "" || err != nil || notes(t, f) != 1 {
			t.Errorf("%s: not deleted yet: %q, %v, %d notes", name, pw, err, notes(t, f))
		}
		if list, err := m.Channels(k); !sameChannels(list, want) || err != nil {
			t.Errorf("%s: not deleted yet: %v, %v", name, list, err)
		}
		kr.failDelete = nil
		mustDo(t, unlocks(m))
		if kr.pw[k] != "" || !sameChannels(kr.channels[k], want) || notes(t, f) != 0 {
			t.Errorf("%s: the keyring has %q and %v, %d notes", name, kr.pw[k], kr.channels[k], notes(t, f))
		}
		if kr.pw[k2] != "two" || !sameChannels(kr.channels[k2], all) {
			t.Errorf("%s: the other account has %q and %v", name, kr.pw[k2], kr.channels[k2])
		}
		if _, err := os.Lstat(f.notesPath()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the notes are still there: %v", name, err)
		}
	}
}

// A new password saved in the keyring counts, whatever is noted: the old one
// goes first, and nothing is saved while the note cannot.
func TestNewPasswordWithoutTheFile(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.pw[k], kr.channels[k] = "old", []ChannelPassword{chans("old", "Lobby")}
	m := noKeyring(t, f)
	mustDo(t, m.UseFile(), m.Delete(k), m.SaveChannels(k, nil), m.Delete(k2), m.StopUsingFile())
	m = withKeyring(t, kr, f)
	list := []ChannelPassword{chans("new", "Lobby")}

	kr.locked = true
	if err := errors.Join(m.Save(k, "new"), m.SaveChannels(k, list)); KindOf(err) != Refused || kr.pw[k] != "old" || notes(t, f) != 2 {
		t.Errorf("locked: %v, the keyring has %q, %d notes", err, kr.pw[k], notes(t, f))
	}
	kr.locked = false
	write := writeAtomic
	t.Cleanup(func() { writeAtomic = write })
	writeAtomic = func(string, []byte) error { return errors.New("disk full") }
	var fe *FileError
	if err := m.Save(k, "new"); !errors.As(err, &fe) || kr.pw[k] == "new" {
		t.Errorf("notes not writable: %v, the keyring has %q", err, kr.pw[k])
	}
	if err := m.SaveChannels(k, list); !errors.As(err, &fe) || len(kr.channels[k]) != 0 {
		t.Errorf("notes not writable: %v, the keyring has %v", err, kr.channels[k])
	}
	writeAtomic = write

	mustDo(t, m.Save(k, "new"), m.SaveChannels(k, list))
	m = withKeyring(t, kr, f)
	mustDo(t, m.Unlock())
	if pw, err := m.Lookup(k); pw != "new" || err != nil {
		t.Errorf("after that: %q, %v", pw, err)
	}
	if got, err := m.Channels(k); !sameChannels(got, list) || err != nil {
		t.Errorf("after that: %v, %v", got, err)
	}
}

// A new password that was only in the file goes with it; the one deleted
// before does not come back in its place. While the file is there, the new
// one counts next to the keyring.
func TestNewPasswordGoesWithTheFile(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.pw[k] = "old"
	m := noKeyring(t, f)
	mustDo(t, m.UseFile(), m.Delete(k), m.Save(k, "new"))
	if pw, err := withKeyring(t, kr, f).Lookup(k); pw != "new" || err != nil {
		t.Errorf("next to the keyring: %q, %v", pw, err)
	}
	kr.pw[k] = "old"
	mustDo(t, m.Delete(k), m.Save(k, "new"), m.StopUsingFile())
	if pw, err := withKeyring(t, kr, f).Lookup(k); pw != "" || err != nil {
		t.Errorf("without the file: %q, %v", pw, err)
	}
}

// Back to the keyring without a file, as nothing was saved in it.
func TestChooseKeyringWithOnlyNotes(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.pw[k] = "old"
	m := inFileWithKeyring(t, kr, f)
	mustDo(t, m.Delete(k))
	kr.locked = true
	if err := m.ChooseKeyring(); KindOf(err) != Refused || m.State() != InFile || notes(t, f) != 1 {
		t.Errorf("locked: %v, state %v, %d notes", err, m.State(), notes(t, f))
	}
	kr.locked = false
	mustDo(t, m.ChooseKeyring())
	if kr.pw[k] != "" || m.State() != InKeyring || notes(t, f) != 0 {
		t.Errorf("the keyring has %q, state %v, %d notes", kr.pw[k], m.State(), notes(t, f))
	}
}

// damagedChannels is a keyring whose channel passwords cannot be read.
type damagedChannels struct{ *memKeyring }

func (d damagedChannels) Channels(Key) ([]ChannelPassword, error) {
	return nil, &Error{Kind: Damaged, msg: "damaged"}
}

// Damaged channel passwords go when all were deleted, and can be replaced
// when some were. One account does not keep the others from being done.
func TestDeletedWithDamagedChannels(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.pw[k2] = "two"
	kr.channels[k], kr.channels[k2] = []ChannelPassword{chans("x", "X")}, []ChannelPassword{chans("x", "X")}
	m := noKeyring(t, f)
	mustDo(t, m.UseFile(), m.SaveChannels(k, []ChannelPassword{chans("a", "A"), chans("b", "B")}),
		m.SaveChannels(k, []ChannelPassword{chans("a", "A")}), m.Delete(k2), m.SaveChannels(k2, nil), m.StopUsingFile())
	m = withKeyring(t, damagedChannels{kr}, f)
	mustDo(t, m.Unlock())
	if kr.pw[k2] != "" || len(kr.channels[k2]) != 0 || len(kr.channels[k]) != 1 || notes(t, f) != 1 {
		t.Errorf("the keyring has %v and %v, %d notes", kr.pw, kr.channels, notes(t, f))
	}
	list := []ChannelPassword{chans("new", "B")}
	mustDo(t, m.SaveChannels(k, list))
	if !sameChannels(kr.channels[k], list) || notes(t, f) != 0 {
		t.Errorf("the keyring has %v, %d notes", kr.channels[k], notes(t, f))
	}
}

// Notes that cannot be read keep nothing from working; those of a newer
// version are not changed.
func TestNotesDamagedOrNewer(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.pw[k] = "one"
	mustDo(t, os.MkdirAll(filepath.Dir(f.notesPath()), 0o700), os.WriteFile(f.notesPath(), []byte("{"), 0o600))
	m := withKeyring(t, kr, f)
	if pw, err := m.Lookup(k); pw != "one" || err != nil {
		t.Errorf("damaged: %q, %v", pw, err)
	}
	mustDo(t, m.Save(k, "new"))

	newer := `{"version":99,"deleted":[{"host":"x","port":1,"username":"x","server-password":true}]}`
	mustDo(t, f.Create(), os.WriteFile(f.notesPath(), []byte(newer), 0o600))
	var fe *FileError
	if err := f.Forget(k); !errors.As(err, &fe) {
		t.Errorf("newer: %v", err)
	}
	if data, _ := os.ReadFile(f.notesPath()); string(data) != newer {
		t.Errorf("newer: changed to %s", data)
	}
}
