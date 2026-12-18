package settings

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
)

// countWrites counts the data file writes for the test; fail makes them
// fail.
func countWrites(t *testing.T, fail bool) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	orig := writeData
	writeData = func(path string, data []byte) error {
		n.Add(1)
		if fail {
			return errors.New("disk full")
		}
		return orig(path, data)
	}
	t.Cleanup(func() { writeData = orig })
	return &n
}

// sampleValues sets one value of each kind the data files keep.
func sampleValues(s Settings) {
	s.SetServers([]ServerEntry{sampleServer()})
	s.SetUserVolumes(map[string]float64{"h:1|cert:aa": 0.5})
	s.SetUserLocalMutes(map[string]bool{"h:1|name:bob": true})
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func checkValues(t *testing.T, s Settings) {
	t.Helper()
	if got := s.Servers(); !reflect.DeepEqual(got, []ServerEntry{sampleServer()}) {
		t.Errorf("Servers = %+v", got)
	}
	if got := s.UserVolumes(); !maps.Equal(got, map[string]float64{"h:1|cert:aa": 0.5}) {
		t.Errorf("UserVolumes = %v", got)
	}
	if got := s.UserLocalMutes(); !maps.Equal(got, map[string]bool{"h:1|name:bob": true}) {
		t.Errorf("UserLocalMutes = %v", got)
	}
}

// The data files are written readable by the user only, with a version,
// and read on the next start.
func TestDataFilesAreKept(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(NewMemory(), dir)
	sampleValues(s)
	s.Flush()

	for _, name := range []string{serversFile, localAudioFile} {
		path := filepath.Join(dir, name)
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := fi.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s mode = %o, want 600", name, mode)
		}
		if v := readJSON(t, path)["version"]; v != float64(1) {
			t.Errorf("%s version = %v, want 1", name, v)
		}
	}
	checkValues(t, NewStore(NewMemory(), dir))
}

// Murmel starts on GSettings whose schema has no keys for the data file
// values: they are read from and saved to the data files only.
func TestStartWithGSettings(t *testing.T) {
	g := ensureGSettings(t)
	schema := gio.SettingsSchemaSourceGetDefault().Lookup(SchemaID, true)
	for _, key := range []string{"server-list", "user-volumes", "user-local-mutes"} {
		if schema.HasKey(key) {
			t.Errorf("schema still has the key %s", key)
		}
	}

	dir := t.TempDir()
	s := NewStore(g, dir)
	if len(s.Servers()) != 0 || len(s.UserVolumes()) != 0 || len(s.UserLocalMutes()) != 0 {
		t.Fatalf("first start not empty: %v %v %v", s.Servers(), s.UserVolumes(), s.UserLocalMutes())
	}
	sampleValues(s)
	s.Flush()
	checkValues(t, NewStore(g, dir))
}

func TestNoChangesWritesNothing(t *testing.T) {
	writes := countWrites(t, false)
	dir := t.TempDir()
	NewStore(NewMemory(), dir)
	if n := writes.Load(); n != 0 {
		t.Fatalf("%d writes without a change", n)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files written: %v", entries)
	}
}

func TestCorruptFileIsMovedAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, serversFile)
	broken := []byte(`{"version": 1, "servers": [`)
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(NewMemory(), dir)
	s.servers.delay = time.Millisecond

	if got := s.Servers(); len(got) != 0 {
		t.Fatalf("Servers = %+v, want empty", got)
	}
	aside, _ := filepath.Glob(path + ".corrupt-*")
	if len(aside) != 1 {
		t.Fatalf("moved-aside files: %v", aside)
	}
	if data, _ := os.ReadFile(aside[0]); string(data) != string(broken) {
		t.Fatalf("moved-aside content = %q", data)
	}

	s.SetServers([]ServerEntry{sampleServer()})
	s.Flush()
	if got := NewStore(NewMemory(), dir).Servers(); !reflect.DeepEqual(got, []ServerEntry{sampleServer()}) {
		t.Fatalf("after a change: %+v", got)
	}
	if data, _ := os.ReadFile(aside[0]); string(data) != string(broken) {
		t.Fatal("moved-aside file was changed")
	}
}

// A second unreadable file never replaces one moved aside before.
func TestCorruptFilesAreKeptApart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, serversFile)
	for _, content := range []string{"first", "second"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		NewStore(NewMemory(), dir)
	}
	aside, _ := filepath.Glob(path + ".corrupt-*")
	if len(aside) != 2 {
		t.Fatalf("moved-aside files: %v", aside)
	}
}

func TestFileWithoutVersionIsCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, localAudioFile)
	if err := os.WriteFile(path, []byte(`{"volumes": {"a": 0.5}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(NewMemory(), dir)
	if got := s.UserVolumes(); len(got) != 0 {
		t.Fatalf("UserVolumes = %v, want empty", got)
	}
	if aside, _ := filepath.Glob(path + ".corrupt-*"); len(aside) != 1 {
		t.Fatalf("moved-aside files: %v", aside)
	}
}

// A file from a newer version is read but never overwritten.
func TestNewerVersionIsNotOverwritten(t *testing.T) {
	writes := countWrites(t, false)
	dir := t.TempDir()
	path := filepath.Join(dir, localAudioFile)
	newer := []byte(`{"version": 2, "volumes": {"a": 0.5}, "mutes": {}, "later": [1]}`)
	if err := os.WriteFile(path, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(NewMemory(), dir)
	s.audio.delay = time.Millisecond
	if got := s.UserVolumes(); !maps.Equal(got, map[string]float64{"a": 0.5}) {
		t.Fatalf("UserVolumes = %v", got)
	}

	s.SetUserVolumes(map[string]float64{"a": 1.5})
	time.Sleep(20 * time.Millisecond)
	s.Flush()
	if n := writes.Load(); n != 0 {
		t.Fatalf("%d writes to a newer file", n)
	}
	if data, _ := os.ReadFile(path); string(data) != string(newer) {
		t.Fatalf("newer file changed: %s", data)
	}
}

// Quick changes in a row are written once, with the last value.
func TestQuickChangesAreWrittenOnce(t *testing.T) {
	writes := countWrites(t, false)
	dir := t.TempDir()
	s := NewStore(NewMemory(), dir)
	s.audio.delay = 100 * time.Millisecond

	for i := 1; i <= 20; i++ {
		s.SetUserVolumes(map[string]float64{"a": float64(i) / 10})
	}
	deadline := time.Now().Add(2 * time.Second)
	for writes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if n := writes.Load(); n != 1 {
		t.Fatalf("%d writes, want 1", n)
	}
	s.Flush() // counted at its start: wait until the write is done
	if got := NewStore(NewMemory(), dir).UserVolumes(); got["a"] != 2 {
		t.Fatalf("saved volume = %v, want 2", got["a"])
	}
}

// Changes that keep coming for longer than the delay (a slow drag) are
// still written once, after the last one.
func TestSteadyChangesAreWrittenOnceAfterTheLast(t *testing.T) {
	writes := countWrites(t, false)
	dir := t.TempDir()
	s := NewStore(NewMemory(), dir)
	s.audio.delay = 100 * time.Millisecond

	for i := 1; i <= 10; i++ { // 10 × 40 ms: four times the delay
		s.SetUserVolumes(map[string]float64{"a": float64(i) / 10})
		time.Sleep(40 * time.Millisecond)
	}
	if n := writes.Load(); n != 0 {
		t.Fatalf("%d writes while changes kept coming", n)
	}
	time.Sleep(250 * time.Millisecond)
	if n := writes.Load(); n != 1 {
		t.Fatalf("%d writes, want 1", n)
	}
	s.Flush() // counted at its start: wait until the write is done
	if got := NewStore(NewMemory(), dir).UserVolumes(); got["a"] != 1 {
		t.Fatalf("saved volume = %v, want 1", got["a"])
	}
}

// Quitting right after a change loses nothing: Flush writes it.
func TestFlushWritesPendingChange(t *testing.T) {
	writes := countWrites(t, false)
	dir := t.TempDir()
	s := NewStore(NewMemory(), dir)
	s.SetServers([]ServerEntry{sampleServer()})
	s.SetUserLocalMutes(map[string]bool{"b": true})
	s.Flush()

	if n := writes.Load(); n != 2 {
		t.Fatalf("%d writes on flush, want 2", n)
	}
	again := NewStore(NewMemory(), dir)
	if got := again.Servers(); !reflect.DeepEqual(got, []ServerEntry{sampleServer()}) {
		t.Fatalf("Servers after restart = %+v", got)
	}
	if got := again.UserLocalMutes(); !got["b"] {
		t.Fatalf("UserLocalMutes after restart = %v", got)
	}
	time.Sleep(saveDelay + 100*time.Millisecond)
	if n := writes.Load(); n != 2 {
		t.Fatalf("written again after flush: %d writes", n)
	}
}

// Without a data directory the values live in memory only.
func TestStoreWithoutDataDir(t *testing.T) {
	writes := countWrites(t, false)
	s := NewStore(NewMemory(), "")
	sampleValues(s)
	checkValues(t, s)
	s.Flush()
	if n := writes.Load(); n != 0 {
		t.Fatalf("%d writes without a data directory", n)
	}
}

func TestDataFileFormat(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(NewMemory(), dir)
	sampleValues(s)
	s.Flush()
	data, err := os.ReadFile(filepath.Join(dir, serversFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"version": 1`, `"identity-id": "sha256:abcd1234"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("servers.json lacks %s:\n%s", want, data)
		}
	}
}

// A label is optional: a file written before labels existed reads as
// entries without one, a label is written as "label", and an entry
// without one is written as before.
func TestServerLabelIsOptional(t *testing.T) {
	dir := t.TempDir()
	old := `{"version": 1, "servers": [{"name": "a@one.invalid", "host": "one.invalid", "port": 64738, "username": "a", "identity-id": ""}]}`
	if err := os.WriteFile(filepath.Join(dir, serversFile), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(NewMemory(), dir)
	got := s.Servers()
	if len(got) != 1 || got[0].Label != "" || got[0].Host != "one.invalid" {
		t.Fatalf("read %+v, want the entry without a label", got)
	}
	labelled := got[0]
	labelled.Label = "Radio Club"
	plain := ServerEntry{Name: "b@two.invalid", Host: "two.invalid", Port: 64738, Username: "b"}
	s.SetServers([]ServerEntry{labelled, plain})
	s.Flush()
	data := readJSON(t, filepath.Join(dir, serversFile))
	servers, _ := data["servers"].([]any)
	if len(servers) != 2 {
		t.Fatalf("servers.json has %d entries:\n%v", len(servers), data)
	}
	if l := servers[0].(map[string]any)["label"]; l != "Radio Club" {
		t.Errorf("label written as %v", l)
	}
	if _, ok := servers[1].(map[string]any)["label"]; ok {
		t.Error("an entry without a label is written with one")
	}
	if v := data["version"]; v != float64(1) {
		t.Errorf("version %v, want 1", v)
	}
}
