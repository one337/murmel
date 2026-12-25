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

// What is deleted while passwords are in the file is not asked of the
// keyring then, and gone from it once it is in use again. The file never
// says what a deleted password was.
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
	if s := string(data); strings.Contains(s, "secret") || !strings.Contains(s, "Lobby") || !strings.Contains(s, "mine") {
		t.Errorf("the file says\n%s", s)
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

// When the keyring fails to delete, the file stays in use with its notes.
func TestDeletedStaysNotedWhenTheKeyringFails(t *testing.T) {
	for name, fail := range map[string]func(kr *memKeyring, err error){
		"server password":   func(kr *memKeyring, err error) { kr.failDelete = err },
		"channel passwords": func(kr *memKeyring, err error) { kr.failChannels = err },
	} {
		kr, f := newMemKeyring(), newTestFile(t)
		kr.pw[k], kr.channels[k] = "one", []ChannelPassword{chans("lobby", "Lobby")}
		m := inFileWithKeyring(t, kr, f)
		mustDo(t, m.Delete(k), m.SaveChannels(k, nil))
		fail(kr, &Error{Kind: Other, msg: "failed"})
		for _, op := range []func() error{m.ChooseKeyring, m.ChooseKeyring} {
			if err := op(); err == nil {
				t.Errorf("%s: moved although the keyring failed", name)
			}
		}
		if m.State() != InFile || !f.Exists() {
			t.Errorf("%s: state %v, file there %v", name, m.State(), f.Exists())
		}
		fail(kr, nil)
		mustDo(t, m.ChooseKeyring())
		if kr.pw[k] != "" || len(kr.channels[k]) != 0 {
			t.Errorf("%s: the keyring has %q and %v", name, kr.pw[k], kr.channels[k])
		}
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
// they are for a channel whose password was deleted or the whole connection
// was.
func TestKeyringPasswordsTheFileNeverHad(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	only := []ChannelPassword{chans("keyring", "Only"), {Password: "bare"}, chans("both", "Lobby", "Only")}
	kr.channels[k], kr.channels[k2] = only, only
	m := inFileWithKeyring(t, kr, f)
	for _, key := range []Key{k, k2} {
		mustDo(t, m.SaveChannels(key, []ChannelPassword{chans("file", "Lobby")}))
	}
	mustDo(t, m.Delete(k), m.Save(k, "again")) // the connection is still there
	mustDo(t, m.SaveChannels(k, nil))
	mustDo(t, m.Delete(k2), m.SaveChannels(k2, nil)) // as when a connection is deleted
	mustDo(t, m.ChooseKeyring())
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
		without := settled(t, NewManager(newMemKeyring(), f, detected(NoKeyring), func() {}))
		mustDo(t, without.Delete(k), without.SaveChannels(k, nil))
		kr.pw[k], kr.channels[k] = "old", []ChannelPassword{chans("lobby", "Lobby")}
		return kr, f, settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	}
	noted := func(t *testing.T, f *File) int {
		keys, err := f.Deleted()
		mustDo(t, err)
		return len(keys)
	}

	kr, f, m := setup(t)
	if pw, err := m.Lookup(k); pw != "" || err != nil {
		t.Errorf("Lookup: %q, %v", pw, err)
	}
	if list, err := m.Channels(k); len(list) != 0 || err != nil {
		t.Errorf("Channels: %v, %v", list, err)
	}
	kr.failDelete = errors.New("failed")
	if err := m.Unlock(); err != nil || noted(t, f) != 1 {
		t.Errorf("Unlock: %v, %d notes", err, noted(t, f))
	}
	kr.failDelete = nil
	if err := m.Unlock(); err != nil || kr.pw[k] != "" || len(kr.channels[k]) != 0 || noted(t, f) != 0 {
		t.Errorf("Unlock: %v, the keyring has %q and %v, %d notes", err, kr.pw[k], kr.channels[k], noted(t, f))
	}

	kr, f, m = setup(t)
	mustDo(t, m.Save(k, "new"), m.SaveChannels(k, []ChannelPassword{chans("new", "Lobby")}))
	if pw, _ := m.Lookup(k); pw != "new" || kr.pw[k] != "new" || noted(t, f) != 0 {
		t.Errorf("after saving a new one: %q, the keyring has %q, %d notes", pw, kr.pw[k], noted(t, f))
	}
	if list, _ := m.Channels(k); !sameChannels(list, []ChannelPassword{chans("new", "Lobby")}) {
		t.Errorf("after saving a new one: %v", list)
	}

	_, f, m = setup(t)
	mustDo(t, m.Delete(k), m.SaveChannels(k, nil))
	if noted(t, f) != 0 {
		t.Error("deleted from the keyring, and still noted")
	}

	_, f, m = setup(t)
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
