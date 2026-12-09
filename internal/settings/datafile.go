package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Data file names under the data directory ($XDG_DATA_HOME/murmel).
const (
	serversFile    = "servers.json"
	localAudioFile = "local-audio.json"
)

// dataVersion is the format version the data files are written in. A file
// with a higher version comes from a newer Murmel: it is read as far as
// its known fields go and never overwritten.
const dataVersion = 1

// saveDelay is how long the data waits after the last change before it is
// written, so a burst of changes (a volume slider being dragged) is
// written once.
const saveDelay = 500 * time.Millisecond

type serversData struct {
	Version int           `json:"version"`
	Servers []ServerEntry `json:"servers"`
}

type localAudioData struct {
	Version int                `json:"version"`
	Volumes map[string]float64 `json:"volumes"`
	Mutes   map[string]bool    `json:"mutes"`
}

// versioned is data that is written with the current format version.
type versioned[T any] interface {
	current() T
}

func (d serversData) current() serversData       { d.Version = dataVersion; return d }
func (d localAudioData) current() localAudioData { d.Version = dataVersion; return d }

// Store is the process settings store: plain settings come from base
// (GSettings, or Memory without an installed schema); the saved servers
// and the per-user volumes and mutes, which grow with use, are kept in
// data files instead (servers.json and local-audio.json in the data
// directory).
//
// Changes to the data files are written saveDelay after the last one;
// Flush writes what is still pending and must run before the process
// exits. Changes to the data file values are not reported through
// ConnectChanged.
type Store struct {
	Base

	servers *dataFile[serversData]
	audio   *dataFile[localAudioData]
}

// NewStore returns a Store over base whose data files live in dir; with
// dir "" they are kept in memory only.
func NewStore(base Base, dir string) *Store {
	s := &Store{
		Base:    base,
		servers: openDataFile[serversData](dir, serversFile),
		audio:   openDataFile[localAudioData](dir, localAudioFile),
	}
	s.servers.load()
	s.audio.load()
	return s
}

func (s *Store) Servers() []ServerEntry {
	var out []ServerEntry
	s.servers.read(func(d *serversData) { out = append([]ServerEntry{}, d.Servers...) })
	return out
}

func (s *Store) SetServers(v []ServerEntry) {
	s.servers.change(func(d *serversData) { d.Servers = append([]ServerEntry{}, v...) })
}

func (s *Store) UserVolumes() map[string]float64 {
	out := map[string]float64{}
	s.audio.read(func(d *localAudioData) { maps.Copy(out, d.Volumes) })
	return out
}

func (s *Store) SetUserVolumes(v map[string]float64) {
	s.audio.change(func(d *localAudioData) { d.Volumes = maps.Clone(v) })
}

func (s *Store) UserLocalMutes() map[string]bool {
	out := map[string]bool{}
	s.audio.read(func(d *localAudioData) { maps.Copy(out, d.Mutes) })
	return out
}

func (s *Store) SetUserLocalMutes(v map[string]bool) {
	s.audio.change(func(d *localAudioData) { d.Mutes = maps.Clone(v) })
}

// Flush writes pending changes now. Call it before the process exits.
func (s *Store) Flush() {
	s.servers.flush()
	s.audio.flush()
}

// dataFile is one JSON data file with a version field, written atomically
// and after a delay.
type dataFile[T versioned[T]] struct {
	path  string // "" keeps the data in memory only
	delay time.Duration

	mu       sync.Mutex
	data     T
	readOnly bool // never write: a newer format, or a file that could not be moved aside
	dirty    bool
	timer    *time.Timer
}

func openDataFile[T versioned[T]](dir, name string) *dataFile[T] {
	f := &dataFile[T]{delay: saveDelay}
	if dir != "" {
		f.path = filepath.Join(dir, name)
	}
	return f
}

// load reads the file; without one the data starts empty.
func (f *dataFile[T]) load() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.path == "" {
		return
	}

	data, err := os.ReadFile(f.path)
	switch {
	case err == nil:
		version, parsed, perr := decode[T](data)
		switch {
		case perr != nil:
			f.moveAside(perr)
		case version > dataVersion:
			slog.Warn("settings: data file from a newer version, it is not changed", "file", f.path, "version", version)
			f.data, f.readOnly = parsed, true
		default:
			f.data = parsed
		}
	case !errors.Is(err, os.ErrNotExist):
		f.moveAside(err)
	}
}

// moveAside renames an unreadable file to <name>.corrupt-<time>, so it is
// kept but never overwritten, and continues with empty data.
func (f *dataFile[T]) moveAside(cause error) {
	stamp := time.Now().Format("20060102-150405")
	aside := f.path + ".corrupt-" + stamp
	for i := 2; ; i++ {
		if _, err := os.Lstat(aside); err != nil {
			break // free (or not checkable: then the rename fails)
		}
		aside = fmt.Sprintf("%s.corrupt-%s-%d", f.path, stamp, i)
	}
	if err := os.Rename(f.path, aside); err != nil {
		slog.Error("settings: data file unreadable and cannot be moved aside; changes are not saved",
			"file", f.path, "err", cause, "rename", err)
		f.readOnly = true
		return
	}
	slog.Error("settings: data file unreadable, moved aside; starting empty", "file", f.path, "err", cause, "moved-to", aside)
}

// decode parses a data file: its version (at least 1) and its fields.
func decode[T any](data []byte) (int, T, error) {
	var head struct {
		Version int `json:"version"`
	}
	var v T
	if err := json.Unmarshal(data, &head); err != nil {
		return 0, v, err
	}
	if head.Version < 1 {
		return 0, v, fmt.Errorf("version %d", head.Version)
	}
	if err := json.Unmarshal(data, &v); err != nil && head.Version <= dataVersion {
		return 0, v, err
	}
	return head.Version, v, nil
}

func (f *dataFile[T]) read(fn func(*T)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.data)
}

// change applies fn and schedules a write saveDelay after the last change.
func (f *dataFile[T]) change(fn func(*T)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.data)
	if f.path == "" || f.readOnly {
		return
	}
	f.dirty = true
	if f.timer == nil {
		f.timer = time.AfterFunc(f.delay, f.flush)
	} else {
		f.timer.Reset(f.delay)
	}
}

func (f *dataFile[T]) flush() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.timer != nil {
		f.timer.Stop()
		f.timer = nil
	}
	if !f.dirty {
		return
	}
	f.dirty = false
	if err := f.write(f.data); err != nil {
		slog.Error("settings: saving the data file failed", "file", f.path, "err", err)
	}
}

// write stores d with the current version, readable by the user only.
// Caller holds f.mu.
func (f *dataFile[T]) write(d T) error {
	out, err := json.MarshalIndent(d.current(), "", "  ")
	if err != nil {
		return err
	}
	return writeData(f.path, append(out, '\n'))
}

// writeData writes the file atomically (temporary file, then rename). It
// is a variable so tests can count or fail writes.
var writeData = func(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone after a successful rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// DataDir is $XDG_DATA_HOME/murmel, or ~/.local/share/murmel.
func DataDir() (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "murmel"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "murmel"), nil
}
