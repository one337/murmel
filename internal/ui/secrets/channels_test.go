package secrets

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func cp(password string, channels ...string) ChannelPassword {
	return ChannelPassword{Password: password, Channels: channels}
}

// noted is p with a note of the user's.
func noted(note string, p ChannelPassword) ChannelPassword {
	p.Note = note
	return p
}

// The user's note goes along when passwords are merged, saved and read, and
// counts as the name of a channel when that gets a new password.
func TestChannelNotes(t *testing.T) {
	list := []ChannelPassword{noted("Club", cp("one", "VIP")), noted("VIP", cp("two")), noted("VIP", cp("three", "Den"))}
	want := []ChannelPassword{noted("Club", cp("one", "VIP", "Den")), noted("Mine", cp("four"))}
	if got := MergeChannels(list[:1], []ChannelPassword{noted("Other", cp("ONE", "Den")), noted("Mine", cp("four"))}); !sameChannels(got, want) {
		t.Errorf("merged %+v, want %+v", got, want)
	}
	if got := MergeChannels([]ChannelPassword{cp("one")}, list[:1]); !sameChannels(got, list[:1]) {
		t.Errorf("merged into one without a note: %+v", got)
	}
	want = []ChannelPassword{noted("Club", cp("one")), cp("three", "Den"), cp("new", "VIP")}
	if got := NoteChannel(list, "new", "VIP", true); !sameChannels(got, want) {
		t.Errorf("a new password for VIP: %+v, want %+v", got, want)
	}
	secret, err := encodeChannels(list)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := decodeChannels(secret); err != nil || !sameChannels(got, list) {
		t.Errorf("read back %+v, %v", got, err)
	}
	if sameChannels(list[:1], []ChannelPassword{cp("one", "VIP")}) {
		t.Error("a lost note goes unnoticed")
	}
}

// A changed password keeps its place; one that is the same as another one
// joins it, and one that is gone comes to the end.
func TestChangeAndRemoveChannel(t *testing.T) {
	list := []ChannelPassword{cp("one", "VIP"), cp("two", "Den"), cp("three")}
	before := cloneChannels(list)
	for _, tt := range []struct {
		name, old string
		p         ChannelPassword
		want      []ChannelPassword
	}{
		{"another password", "one", cp("new", "VIP"), []ChannelPassword{cp("new", "VIP"), cp("two", "Den"), cp("three")}},
		{"only the note", "two", noted("Mine", cp("two", "Den")), []ChannelPassword{cp("one", "VIP"), noted("Mine", cp("two", "Den")), cp("three")}},
		{"other case", "one", cp("ONE", "VIP"), []ChannelPassword{cp("ONE", "VIP"), cp("two", "Den"), cp("three")}},
		{"like a later one", "one", cp("TWO", "VIP"), []ChannelPassword{cp("TWO", "VIP", "Den"), cp("three")}},
		{"like an earlier one", "two", cp("one", "Den"), []ChannelPassword{cp("one", "Den", "VIP"), cp("three")}},
		{"gone", "none", cp("new"), append(cloneChannels(list), cp("new"))},
	} {
		if got := ChangeChannel(list, tt.old, tt.p); !sameChannels(got, tt.want) {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
	if got := RemoveChannel(list, "two"); !sameChannels(got, []ChannelPassword{list[0], list[2]}) {
		t.Errorf("removed: %+v", got)
	}
	if !sameChannels(list, before) {
		t.Errorf("the input changed: %+v", list)
	}
}

func TestMergeChannels(t *testing.T) {
	room := append(make([]string, 0, 4), "VIP") // appending would write into it
	a := []ChannelPassword{cp("one", room...), cp("two")}
	b := []ChannelPassword{cp("ONE", "Office", "VIP"), cp("three", "Den")}
	want := []ChannelPassword{cp("one", "VIP", "Office"), cp("two"), cp("three", "Den")}
	if got := MergeChannels(a, b); !sameChannels(got, want) {
		t.Errorf("merged %+v, want %+v", got, want)
	}
	if !slices.Equal(room[:2], []string{"VIP", ""}) || !slices.Equal(b[0].Channels, []string{"Office", "VIP"}) {
		t.Errorf("merging changed its input: %+v %+v", a, b)
	}
	if got := MergeChannels(nil, b); !sameChannels(got, b) {
		t.Errorf("merged into nothing: %+v", got)
	}
}

func TestNoteChannel(t *testing.T) {
	list := []ChannelPassword{cp("old", "VIP"), cp("both", "Den", "VIP"), cp("bare"), cp("other", "Office")}
	before := cloneChannels(list)
	for _, tt := range []struct {
		name     string
		password string
		replace  bool
		want     []ChannelPassword
	}{
		{"new password", "new", true, []ChannelPassword{cp("both", "Den"), cp("bare"), cp("other", "Office"), cp("new", "VIP")}},
		{"other channels have the name", "new", false, append(cloneChannels(list), cp("new", "VIP"))},
		{"password of another channel", "other", true, []ChannelPassword{cp("both", "Den"), cp("bare"), cp("other", "Office", "VIP")}},
		{"the same one", "OLD", true, []ChannelPassword{cp("old", "VIP"), cp("both", "Den"), cp("bare"), cp("other", "Office")}},
	} {
		if got := NoteChannel(list, tt.password, "VIP", tt.replace); !sameChannels(got, tt.want) {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
	if !sameChannels(list, before) {
		t.Errorf("the input changed: %+v", list)
	}
}

// What the keyring returns is read back as saved; anything else is an
// error that does not repeat the secret.
func TestDecodeChannels(t *testing.T) {
	list := []ChannelPassword{cp("one", "VIP"), cp("two")}
	secret, err := encodeChannels(list)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := decodeChannels(secret); err != nil || !sameChannels(got, list) {
		t.Errorf("%+v, %v", got, err)
	}
	for _, bad := range []string{"plain-secret", `{"passwords":[]}`} {
		if got, err := decodeChannels(bad); err == nil || got != nil || strings.Contains(err.Error(), "plain") {
			t.Errorf("%q: %+v, %v", bad, got, err)
		}
	}
}

// The file keeps the channel passwords beside the server passwords: each
// call changes only its own kind, and a file without channel passwords
// looks as it always did.
func TestFileChannels(t *testing.T) {
	f := newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(k, "server"); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "channel") {
		t.Errorf("without channel passwords the file has:\n%s", plain)
	}
	list := []ChannelPassword{cp("one", "VIP"), cp("two")}
	if err := f.SaveChannels(k, list); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveChannels(k2, []ChannelPassword{cp("three")}); err != nil {
		t.Fatal(err)
	}
	check := func(when, server string, want []ChannelPassword, count int) {
		t.Helper()
		if pw, err := f.Lookup(k); err != nil || pw != server {
			t.Errorf("%s: server password %q, %v, want %q", when, pw, err, server)
		}
		if got, err := f.Channels(k); err != nil || !sameChannels(got, want) {
			t.Errorf("%s: channels %+v, %v, want %+v", when, got, err, want)
		}
		if n, err := f.count(); err != nil || n != count {
			t.Errorf("%s: %d passwords, %v, want %d", when, n, err, count)
		}
	}
	check("saved", "server", list, 4)
	if err := f.Save(k, "changed"); err != nil {
		t.Fatal(err)
	}
	check("server password changed", "changed", list, 4)
	if err := f.Delete(k); err != nil {
		t.Fatal(err)
	}
	check("server password removed", "", list, 3)
	if err := f.Save(k, "server"); err != nil {
		t.Fatal(err)
	}
	for _, x := range []Key{k, k2} {
		if err := f.SaveChannels(x, nil); err != nil {
			t.Fatal(err)
		}
	}
	check("channels removed", "server", nil, 1)
	if again, err := os.ReadFile(f.Path()); err != nil || string(again) != string(plain) {
		t.Errorf("the file is not as before the channels:\n%s\n%v", again, err)
	}
}

// A file from a newer version is read, not changed.
func TestFileChannelsNewerVersion(t *testing.T) {
	f := newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	const newer = `{"version": 9, "passwords": [], "channel-passwords": [{"host": "example.invalid", "port": 1, "username": "a", "passwords": [{"password": "one"}]}]}`
	if err := os.WriteFile(f.Path(), []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Channels(k); err != nil || !sameChannels(got, []ChannelPassword{cp("one")}) {
		t.Errorf("read %+v, %v", got, err)
	}
	for _, list := range [][]ChannelPassword{nil, {cp("two")}} {
		if err := f.SaveChannels(k, list); err == nil {
			t.Errorf("saving %+v worked", list)
		}
	}
	if err := f.SaveChannels(k2, nil); err != nil {
		t.Errorf("removing what is not there: %v", err)
	}
	if got, _ := os.ReadFile(f.Path()); string(got) != newer {
		t.Error("the file was changed")
	}
}

// Without a keyring and without the file nothing is kept, and it says so;
// with the file chosen the channel passwords go there.
func TestManagerChannelsWithoutKeyring(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	m := settled(t, NewManager(kr, f, detected(NoKeyring), func() {}))
	if err := m.SaveChannels(k, []ChannelPassword{cp("one")}); err != ErrNoKeyring {
		t.Errorf("save: %v", err)
	}
	if _, err := m.Channels(k); err != ErrNoKeyring {
		t.Errorf("read: %v", err)
	}
	if f.Exists() || len(kr.channels) != 0 {
		t.Error("something was kept")
	}

	m = settled(t, Open("file", kr, f, detected(NoKeyring), func() {}))
	if err := m.SaveChannels(k, nil); err != nil || f.Exists() {
		t.Errorf("removing nothing: %v, the file is there: %v", err, f.Exists())
	}
	if got, err := m.Channels(k); err != nil || got != nil {
		t.Errorf("before the file is there: %+v, %v", got, err)
	}
	if err := m.SaveChannels(k, []ChannelPassword{cp("one")}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Channels(k); err != nil || !sameChannels(got, []ChannelPassword{cp("one")}) || len(kr.channels) != 0 {
		t.Errorf("in the file: %+v, %v; in the keyring %+v", got, err, kr.channels)
	}
	if n := m.File().Count; n != 1 {
		t.Errorf("the file counts %d passwords, want 1", n)
	}
}

// Next to a keyring, channel passwords left in the file are found; saved
// ones go to the keyring and leave the file, removed ones leave both. The
// server passwords stay where they are.
func TestManagerChannelsLeftNextToKeyring(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	for _, x := range []Key{k, k2} {
		if err := f.Save(x, "server"); err != nil {
			t.Fatal(err)
		}
		if err := f.SaveChannels(x, []ChannelPassword{cp("left")}); err != nil {
			t.Fatal(err)
		}
	}
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	if got, err := m.Channels(k); err != nil || !sameChannels(got, []ChannelPassword{cp("left")}) {
		t.Errorf("left in the file: %+v, %v", got, err)
	}
	if err := m.SaveChannels(k, []ChannelPassword{cp("new")}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Channels(k); got != nil || !sameChannels(kr.channels[k], []ChannelPassword{cp("new")}) {
		t.Errorf("saved: file %+v, keyring %+v", got, kr.channels[k])
	}
	if err := m.SaveChannels(k2, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Channels(k2); err != nil || got != nil {
		t.Errorf("removed ones are found: %+v, %v", got, err)
	}
	for _, x := range []Key{k, k2} {
		if pw, _ := f.Lookup(x); pw != "server" || kr.has(x) != "" {
			t.Errorf("server password in the file %q, in the keyring %q", pw, kr.has(x))
		}
	}
	kr.failLookup = refused()
	if _, err := m.Channels(k); KindOf(err) != Refused {
		t.Errorf("a refusal is hidden: %v", err)
	}
	kr.failLookup, kr.failChannels = nil, gone()
	if err := m.SaveChannels(k, nil); KindOf(err) != Gone || m.State() != NoKeyring {
		t.Errorf("keyring gone: %v, state %v", err, m.State())
	}
}

// Removing the channel passwords that both the keyring and a file left next
// to it hold: when either fails, trying again removes the rest, and until
// then the keyring still has its own.
func TestManagerRemovesChannelsFromBoth(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	list := []ChannelPassword{cp("one")}
	both := func() {
		for _, x := range []Key{k, k2} {
			kr.channels[x] = list
			if err := f.SaveChannels(x, list); err != nil {
				t.Fatal(err)
			}
		}
	}
	holds := func(what string, keyring, file bool) {
		t.Helper()
		left, err := f.Channels(k)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(kr.channels[k]) > 0; got != keyring || (len(left) > 0) != file {
			t.Errorf("%s: in the keyring %v, in the file %v, want %v and %v", what, got, len(left) > 0, keyring, file)
		}
		if other, _ := f.Channels(k2); !sameChannels(other, list) || !sameChannels(kr.channels[k2], list) {
			t.Errorf("%s: those of another account changed", what)
		}
	}
	both()
	kr.locked = true
	if err := m.SaveChannels(k, nil); KindOf(err) != Refused {
		t.Errorf("locked: %v", err)
	}
	holds("locked", true, true)

	kr.locked = false
	// A file from a newer version is read, but not changed.
	const newer = `{"version": 2, "passwords": [], "channel-passwords": [
		{"host": "example.invalid", "port": 1, "username": "a", "passwords": [{"password": "one"}]},
		{"host": "two.invalid", "port": 2, "username": "b", "passwords": [{"password": "one"}]}]}`
	if err := os.WriteFile(f.Path(), []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	var fe *FileError
	if err := m.SaveChannels(k, nil); !errors.As(err, &fe) {
		t.Errorf("file not writable: %v", err)
	}
	holds("file not writable", true, true)
	if err := os.WriteFile(f.Path(), []byte(`{"version": 1, "passwords": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	both()
	if err := m.SaveChannels(k, nil); err != nil {
		t.Errorf("again: %v", err)
	}
	holds("again", false, false)

	both()
	kr.failChannels = &Error{Kind: Other, msg: "x"}
	if err := m.SaveChannels(k, nil); KindOf(err) != Other {
		t.Errorf("keyring fails: %v", err)
	}
	holds("keyring fails", true, false)
	kr.failChannels = nil
	if err := m.SaveChannels(k, nil); err != nil {
		t.Errorf("again: %v", err)
	}
	holds("again after the keyring", false, false)
}

// Leaving one of several channel passwords out takes it from a file left
// next to the keyring first: when that fails, nothing changes, or it would
// come back with the next move to the keyring. Those that only the file has
// are never without a place. New ones are saved whatever the file does.
func TestManagerRemovesOneChannelPassword(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	one, two, three := cp("one", "VIP"), cp("two"), cp("three")
	all := []ChannelPassword{one, two}
	put := func(keyring, file []ChannelPassword) {
		t.Helper()
		kr.channels[k] = keyring
		if err := f.SaveChannels(k, file); err != nil {
			t.Fatal(err)
		}
	}
	holds := func(what string, keyring, file []ChannelPassword) {
		t.Helper()
		if left, err := f.Channels(k); err != nil || !sameChannels(left, file) || !sameChannels(kr.channels[k], keyring) {
			t.Errorf("%s: keyring %+v, file %+v (%v), want %+v and %+v", what, kr.channels[k], left, err, keyring, file)
		}
	}
	write := writeAtomic
	t.Cleanup(func() { writeAtomic = write })
	fails := func(string, []byte) error { return errors.New("no space") }
	var fe *FileError

	put(all, all)
	kr.locked = true
	if err := m.SaveChannels(k, []ChannelPassword{two}); KindOf(err) != Refused {
		t.Errorf("locked: %v", err)
	}
	holds("locked", all, all)
	kr.locked = false

	writeAtomic = fails
	if err := m.SaveChannels(k, []ChannelPassword{two}); !errors.As(err, &fe) {
		t.Errorf("file not writable: %v", err)
	}
	holds("file not writable", all, all)
	for what, list := range map[string][]ChannelPassword{"added": {one, two, three}, "changed": {three, two}, "noted": {noted("Bar", one), two}} {
		if err := m.SaveChannels(k, list); err != nil {
			t.Errorf("%s with the file failing: %v", what, err)
		}
		holds(what+" with the file failing", list, all)
		kr.channels[k] = all
	}
	writeAtomic = write

	if err := m.SaveChannels(k, []ChannelPassword{two}); err != nil {
		t.Errorf("again: %v", err)
	}
	holds("again", []ChannelPassword{two}, nil)

	// Only the file has them, and the keyring takes nothing.
	put(nil, all)
	kr.failChannels = &Error{Kind: Other, msg: "x"}
	if err := m.SaveChannels(k, []ChannelPassword{two}); KindOf(err) != Other {
		t.Errorf("keyring fails: %v", err)
	}
	holds("keyring fails", nil, []ChannelPassword{two})
	kr.failChannels = nil

	// The keyring's are the ones that show; one that only the file has
	// besides is not what is being removed.
	put(all, []ChannelPassword{three})
	kr.failLookup = refused()
	if err := m.SaveChannels(k, []ChannelPassword{two}); KindOf(err) != Refused {
		t.Errorf("keyring not readable: %v", err)
	}
	kr.failLookup = nil
	holds("keyring not readable", all, []ChannelPassword{three})
	if err := m.SaveChannels(k, []ChannelPassword{two}); err != nil {
		t.Error(err)
	}
	holds("others in the file", []ChannelPassword{two}, nil)
}

// Moving into the keyring takes the channel passwords along and joins them
// with those the keyring has; the server passwords move as before.
func TestManagerMovesChannelsToKeyring(t *testing.T) {
	fill := func(t *testing.T) (*memKeyring, *File, *Manager) {
		t.Helper()
		kr, f := newMemKeyring(), newTestFile(t)
		kr.channels[k] = []ChannelPassword{cp("one", "VIP")}
		if err := f.Create(); err != nil {
			t.Fatal(err)
		}
		for _, err := range []error{f.Save(k, "server"), f.SaveChannels(k, []ChannelPassword{cp("one", "Den"), cp("two")}), f.SaveChannels(k2, []ChannelPassword{cp("three")})} {
			if err != nil {
				t.Fatal(err)
			}
		}
		return kr, f, settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	}
	kr, f, m := fill(t)
	if err := m.MoveToKeyring(); err != nil {
		t.Fatal(err)
	}
	if kr.has(k) != "server" || !sameChannels(kr.channels[k], []ChannelPassword{cp("one", "VIP", "Den"), cp("two")}) ||
		!sameChannels(kr.channels[k2], []ChannelPassword{cp("three")}) || f.Exists() {
		t.Errorf("server %q, channels %+v, file there: %v", kr.has(k), kr.channels, f.Exists())
	}
	for name, broken := range map[string]func(*memKeyring){
		"not saved":          func(kr *memKeyring) { kr.failChannels = refused() },
		"read back in error": func(kr *memKeyring) { kr.mangleChannels = true },
	} {
		kr, f, m := fill(t)
		broken(kr)
		if err := m.MoveToKeyring(); err == nil {
			t.Errorf("%s: no error", name)
		}
		if got, err := f.Channels(k); err != nil || len(got) != 2 {
			t.Errorf("%s: the file keeps %+v, %v", name, got, err)
		}
		if pw, _ := f.Lookup(k); pw != "server" {
			t.Errorf("%s: the file keeps server password %q", name, pw)
		}
	}
}

// Choosing the file copies the keyring's channel passwords as it does the
// server passwords: what the file has stays, the keyring is not changed,
// and a failure leaves no file.
func TestManagerChooseFileCopiesChannels(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	kr.pw[k] = "server"
	kr.channels[k], kr.channels[k2] = []ChannelPassword{cp("one", "VIP")}, []ChannelPassword{cp("two")}
	kr.failLookup = refused()
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	if err := m.ChooseFile([]Key{k, k2}); err == nil || f.Exists() {
		t.Errorf("a locked keyring: %v, the file is there: %v", err, f.Exists())
	}
	kr.failLookup = nil
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveChannels(k2, []ChannelPassword{cp("mine")}); err != nil {
		t.Fatal(err)
	}
	if err := m.ChooseFile([]Key{k, k2}); err != nil {
		t.Fatal(err)
	}
	a, _ := f.Channels(k)
	b, _ := f.Channels(k2)
	if pw, _ := f.Lookup(k); pw != "server" || !sameChannels(a, []ChannelPassword{cp("one", "VIP")}) || !sameChannels(b, []ChannelPassword{cp("mine")}) {
		t.Errorf("in the file: server %q, channels %+v and %+v", pw, a, b)
	}
	if kr.has(k) != "server" || !sameChannels(kr.channels[k], []ChannelPassword{cp("one", "VIP")}) || len(kr.channels) != 2 {
		t.Errorf("the keyring changed: %+v %+v", kr.pw, kr.channels)
	}
}
