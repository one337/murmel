package secrets

import (
	"errors"
	"sync/atomic"
	"testing"
)

// countedDetect returns a detect function that reports s and counts its
// calls.
func countedDetect(s State, calls *atomic.Int32) func() State {
	return func() State {
		calls.Add(1)
		return s
	}
}

// With the setting "file" the keyring is looked for (so the file can be
// given up for it in the preferences) but never called: passwords go to
// the file, which appears with the first one.
func TestOpenFileNeverTouchesTheKeyring(t *testing.T) {
	kr, f := &scripted{}, newTestFile(t)
	var detects atomic.Int32
	m := Open("file", kr, f, countedDetect(InKeyring, &detects), func() {})
	if m.State() != InFile {
		t.Fatalf("state %v before detection", m.State())
	}
	settled(t, m)
	if m.State() != InFile {
		t.Fatalf("state %v", m.State())
	}
	info := m.File()
	if !info.Fixed || !info.Offered || !info.Keyring || info.Exists {
		t.Fatalf("before saving: %+v", info)
	}
	if pw, err := m.Lookup(k); pw != "" || err != nil {
		t.Errorf("Lookup without a file: %q, %v", pw, err)
	}
	// The keyring may have one: it is noted, next to the file, that it was
	// deleted.
	if err := m.Delete(k); err != nil || f.Exists() || notes(t, f) != 1 {
		t.Errorf("Delete without a file: %v, file there %v, %d notes", err, f.Exists(), notes(t, f))
	}
	if err := m.Save(k, "pw"); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, f.Path()); got != 0o600 {
		t.Errorf("file mode %v", got)
	}
	if pw, err := m.Lookup(k); pw != "pw" || err != nil {
		t.Errorf("Lookup: %q, %v", pw, err)
	}
	if pw, err := f.Lookup(k); pw != "pw" || err != nil {
		t.Errorf("file has %q, %v", pw, err)
	}
	if err := m.Delete(k); err != nil {
		t.Fatal(err)
	}
	if pw, _ := f.Lookup(k); pw != "" {
		t.Errorf("still in the file: %q", pw)
	}
	for name, op := range map[string]func() error{
		"UseFile": m.UseFile, "StopUsingFile": m.StopUsingFile, "MoveToKeyring": m.MoveToKeyring,
	} {
		if err := op(); !errors.Is(err, errNotHere) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if !f.Exists() {
		t.Error("the file was removed")
	}
	if n := kr.count(); n != 0 {
		t.Errorf("%d keyring calls", n)
	}
	if n := detects.Load(); n != 1 {
		t.Errorf("%d detections", n)
	}
}

// Only the file is read: a password in the keyring is not found, and the
// keyring stays as it was.
func TestOpenFileReadsOnlyTheFile(t *testing.T) {
	kr, f := newMemKeyring(), newTestFile(t)
	if err := kr.Save(k, "keyring"); err != nil {
		t.Fatal(err)
	}
	if err := kr.Save(k2, "keyring only"); err != nil {
		t.Fatal(err)
	}
	if err := f.Create(); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(k, "file"); err != nil {
		t.Fatal(err)
	}
	m := Open("file", kr, f, detected(InKeyring), func() {})
	if pw, err := m.Lookup(k); pw != "file" || err != nil {
		t.Errorf("Lookup: %q, %v", pw, err)
	}
	if pw, err := m.Lookup(k2); pw != "" || err != nil {
		t.Errorf("Lookup of a key only in the keyring: %q, %v", pw, err)
	}
	if err := m.Save(k, "new"); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(k); err != nil {
		t.Fatal(err)
	}
	if kr.has(k) != "keyring" {
		t.Errorf("keyring changed to %q", kr.has(k))
	}
}

// Without a file to use, the setting "file" saves nothing and still does
// not fall back to the keyring.
func TestOpenFileWithoutFile(t *testing.T) {
	kr := &scripted{}
	var detects atomic.Int32
	m := Open("file", kr, nil, countedDetect(InKeyring, &detects), func() {})
	if m.State() != NoKeyring {
		t.Errorf("state %v", m.State())
	}
	if err := m.Save(k, "pw"); !errors.Is(err, ErrNoKeyring) {
		t.Errorf("Save: %v", err)
	}
	if _, err := m.Lookup(k); !errors.Is(err, ErrNoKeyring) {
		t.Errorf("Lookup: %v", err)
	}
	if kr.count() != 0 {
		t.Errorf("%d keyring calls", kr.count())
	}
}

// Any other value of the setting works as before: detection once, keyring
// first, the file neither fixed nor touched.
func TestOpenAutoDetects(t *testing.T) {
	for _, storage := range []string{"auto", ""} {
		kr, f := &scripted{}, newTestFile(t)
		var detects atomic.Int32
		m := settled(t, Open(storage, kr, f, countedDetect(InKeyring, &detects), func() {}))
		if m.State() != InKeyring || m.File().Fixed {
			t.Errorf("%q: state %v, %+v", storage, m.State(), m.File())
		}
		if err := m.Save(k, "pw"); err != nil {
			t.Fatal(err)
		}
		if detects.Load() != 1 || kr.count() != 1 || f.Exists() {
			t.Errorf("%q: %d detections, %d keyring calls, file there %v", storage, detects.Load(), kr.count(), f.Exists())
		}
	}
}
