package secrets

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// With a keyring the file can be chosen: the passwords of the given keys
// are copied into it (the keyring keeps them), and from then on passwords
// are read from and saved to the file only.
func TestManagerChooseFile(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	if err := kr.Save(k, "one"); err != nil {
		t.Fatal(err)
	}
	var changes atomic.Int32
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() { changes.Add(1) }))
	if info := m.File(); !info.Offered || !info.Keyring || info.Fixed {
		t.Fatalf("before: %+v", info)
	}
	before := changes.Load()
	if err := m.ChooseFile([]Key{k, k2}); err != nil {
		t.Fatal(err)
	}
	if m.State() != InFile || !m.File().Fixed || !m.File().Offered || changes.Load() != before+1 {
		t.Errorf("after: state %v, %+v, %d changes", m.State(), m.File(), changes.Load()-before)
	}
	if pw, _ := f.Lookup(k); pw != "one" {
		t.Errorf("file has %q", pw)
	}
	if n, _ := f.Entries(); len(n) != 1 {
		t.Errorf("file holds %d passwords, want only the one the keyring has", len(n))
	}
	if err := m.Save(k2, "two"); err != nil {
		t.Fatal(err)
	}
	if pw, _ := f.Lookup(k2); pw != "two" || kr.has(k2) != "" || kr.has(k) != "one" {
		t.Errorf("saved to file %q, keyring %q / %q", pw, kr.has(k2), kr.has(k))
	}
	if err := m.ChooseFile([]Key{k}); !errors.Is(err, errNotHere) {
		t.Errorf("chosen twice: %v", err)
	}
}

// A password the keyring cannot give leaves everything as it was: no new
// file, a file from before unchanged, the keyring still in use.
func TestManagerChooseFileFailureChangesNothing(t *testing.T) {
	for _, withFile := range []bool{false, true} {
		kr := newMemKeyring()
		kr.failLookup = refused()
		f := newTestFile(t)
		if withFile {
			f = fileWithTwo(t)
		}
		before, _ := os.ReadFile(f.Path())
		m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
		missing := Key{Host: "three.invalid", Port: 3, Username: "c"} // not in the file: read from the keyring
		if err := m.ChooseFile([]Key{k, missing}); err == nil {
			t.Errorf("file before %v: no error", withFile)
		}
		after, _ := os.ReadFile(f.Path())
		if f.Exists() != withFile || string(after) != string(before) {
			t.Errorf("file before %v: exists %v, changed %v", withFile, f.Exists(), string(after) != string(before))
		}
		if m.State() != InKeyring || m.File().Fixed {
			t.Errorf("file before %v: state %v, %+v", withFile, m.State(), m.File())
		}
	}
}

// The file is made only once the keyring has given the passwords: while
// it is asked (and may ask the user), no file exists, so none is left
// when the keyring fails or Murmel ends meanwhile.
func TestManagerChooseFileReadsTheKeyringFirst(t *testing.T) {
	for _, fail := range []bool{false, true} {
		kr, f := newMemKeyring(), newTestFile(t)
		if err := kr.Save(k, "one"); err != nil {
			t.Fatal(err)
		}
		if fail {
			kr.failLookup = refused()
		}
		var asked, fileThen atomic.Int32
		kr.onLookup = func() {
			asked.Add(1)
			if f.Exists() {
				fileThen.Add(1)
			}
		}
		m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
		err := m.ChooseFile([]Key{k, k2})
		if (err != nil) != fail {
			t.Errorf("keyring fails %v: ChooseFile %v", fail, err)
		}
		if asked.Load() == 0 || fileThen.Load() != 0 {
			t.Errorf("keyring fails %v: asked %d times, %d of them with the file there", fail, asked.Load(), fileThen.Load())
		}
		if f.Exists() == fail {
			t.Errorf("keyring fails %v: file there %v", fail, f.Exists())
		}
	}
}

// Giving the file up for the keyring moves its passwords into the
// keyring, deletes it, and the keyring is used again.
func TestManagerChooseKeyring(t *testing.T) {
	kr, f := newMemKeyring(), fileWithTwo(t)
	var changes atomic.Int32
	m := settled(t, Open("file", kr, f, detected(InKeyring), func() { changes.Add(1) }))
	before := changes.Load()
	if err := m.ChooseKeyring(); err != nil {
		t.Fatal(err)
	}
	if kr.has(k) != "one" || kr.has(k2) != "two" || f.Exists() {
		t.Errorf("keyring %q / %q, file there %v", kr.has(k), kr.has(k2), f.Exists())
	}
	if m.State() != InKeyring || m.File().Fixed || changes.Load() == before {
		t.Errorf("after: state %v, %+v, %d changes", m.State(), m.File(), changes.Load()-before)
	}
	if err := m.ChooseKeyring(); !errors.Is(err, errNotHere) {
		t.Errorf("given up twice: %v", err)
	}
}

// Without a file there is nothing to move; a failed move keeps the file
// whole and in use.
func TestManagerChooseKeyringWithoutFileOrFailing(t *testing.T) {
	m := settled(t, Open("file", newMemKeyring(), newTestFile(t), detected(InKeyring), func() {}))
	if err := m.ChooseKeyring(); err != nil || m.State() != InKeyring {
		t.Errorf("without a file: %v, state %v", err, m.State())
	}
	kr, f := newMemKeyring(), fileWithTwo(t)
	kr.failSave = func(Key) error { return refused() }
	before, _ := os.ReadFile(f.Path())
	var changes atomic.Int32
	m = settled(t, Open("file", kr, f, detected(InKeyring), func() { changes.Add(1) }))
	n := changes.Load()
	if err := m.ChooseKeyring(); err == nil {
		t.Error("failing: no error")
	}
	after, _ := os.ReadFile(f.Path())
	if string(after) != string(before) || m.State() != InFile || !m.File().Fixed || changes.Load() == n {
		t.Errorf("failing: file changed %v, state %v, %+v, %d changes", string(after) != string(before),
			m.State(), m.File(), changes.Load()-n)
	}
}

// Choosing needs a keyring: without one the file is turned on and off with
// UseFile and StopUsingFile, and neither choice is possible.
func TestManagerChooseNeedsKeyring(t *testing.T) {
	for _, storage := range []string{"auto", "file"} {
		kr, f := newMemKeyring(), fileWithTwo(t)
		m := settled(t, Open(storage, kr, f, detected(NoKeyring), func() {}))
		if err := m.ChooseFile([]Key{k}); !errors.Is(err, errNotHere) {
			t.Errorf("%s: ChooseFile %v", storage, err)
		}
		if err := m.ChooseKeyring(); !errors.Is(err, errNotHere) {
			t.Errorf("%s: ChooseKeyring %v", storage, err)
		}
		info := m.File()
		if info.Keyring || !info.Offered || info.Fixed != (storage == "file") || m.State() != InFile || !f.Exists() {
			t.Errorf("%s: state %v, %+v, file there %v", storage, m.State(), info, f.Exists())
		}
	}
	m := settled(t, NewManager(newMemKeyring(), newTestFile(t), detected(InKeyring), func() {}))
	if err := m.UseFile(); !errors.Is(err, errNotHere) {
		t.Errorf("UseFile with a keyring: %v", err)
	}
}

// With the setting "file" and no keyring the file can be turned off: it is
// deleted and nothing is saved any more; with a keyring only ChooseKeyring
// gives it up.
func TestManagerFileSettingTurnedOff(t *testing.T) {
	f := fileWithTwo(t)
	m := settled(t, Open("file", newMemKeyring(), f, detected(NoKeyring), func() {}))
	if err := m.StopUsingFile(); err != nil {
		t.Fatal(err)
	}
	if f.Exists() || m.State() != NoKeyring || m.File().Fixed {
		t.Errorf("file there %v, state %v, %+v", f.Exists(), m.State(), m.File())
	}
	f = fileWithTwo(t)
	m = settled(t, Open("file", newMemKeyring(), f, detected(InKeyring), func() {}))
	if err := m.StopUsingFile(); !errors.Is(err, errNotHere) || !f.Exists() {
		t.Errorf("with a keyring: %v, file there %v", err, f.Exists())
	}
}

// Passwords the file already has stay as they are; only missing ones come
// from the keyring, which is not changed.
func TestManagerChooseFileKeepsWhatTheFileHas(t *testing.T) {
	kr, f := newMemKeyring(), fileWithTwo(t) // file: k "one", k2 "two"
	k3 := Key{Host: "three.invalid", Port: 3, Username: "c"}
	for key, pw := range map[Key]string{k: "keyring one", k3: "keyring three"} {
		if err := kr.Save(key, pw); err != nil {
			t.Fatal(err)
		}
	}
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	if err := m.ChooseFile([]Key{k, k2, k3}); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[Key]string{k: "one", k2: "two", k3: "keyring three"} {
		if pw, _ := f.Lookup(key); pw != want {
			t.Errorf("file has %q for %v, want %q", pw, key, want)
		}
	}
	if kr.has(k) != "keyring one" || kr.has(k3) != "keyring three" || kr.has(k2) != "" {
		t.Errorf("keyring changed: %q, %q, %q", kr.has(k), kr.has(k2), kr.has(k3))
	}
}

// With the setting "file" the file is used at once, also while the keyring
// is still being looked for (a bus that does not answer).
func TestOpenFileDoesNotWaitForDetection(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	f := newTestFile(t)
	m := Open("file", newMemKeyring(), f, func() State { <-release; return InKeyring }, func() {})
	done := make(chan error, 1)
	go func() {
		if err := m.Save(k, "pw"); err != nil {
			done <- err
			return
		}
		if pw, err := m.Lookup(k); pw != "pw" || err != nil {
			done <- errors.New("lookup: " + pw)
			return
		}
		done <- m.Delete(k)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the file waited for the detection")
	}
}
