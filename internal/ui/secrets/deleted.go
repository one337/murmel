package secrets

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// notesData is the file next to the password file that notes what was
// deleted while passwords were kept there: a keyring may still have a copy.
// The notes outlast the password file, until the keyring has lost the copies.
type notesData struct {
	Version int           `json:"version"`
	Deleted []fileDeleted `json:"deleted"`
}

// fileDeleted notes what was deleted for an account. It never says what a
// password was.
type fileDeleted struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Server   bool   `json:"server-password,omitempty"`
	deletedChannels
}

// deletedChannels says which channel passwords of an account were deleted:
// those only kept for the channels named, "" standing for a password
// without any, or all of them.
type deletedChannels struct {
	All      bool     `json:"all-channels,omitempty"`
	Channels []string `json:"channels,omitempty"`
}

func (e fileDeleted) key() Key { return Key{Host: e.Host, Port: e.Port, Username: e.Username} }

func (d deletedChannels) none() bool { return !d.All && len(d.Channels) == 0 }

// names are the channels p is kept for, its note included; "" if there are
// none.
func (p ChannelPassword) names() []string {
	names := slices.Clone(p.Channels)
	if p.Note != "" {
		names = append(names, p.Note)
	}
	if len(names) == 0 {
		return []string{""}
	}
	return names
}

// add notes what the change of an account's channel passwords from old to
// list deletes.
func (d *deletedChannels) add(old, list []ChannelPassword) {
	for _, p := range old {
		var still []string
		if now := withChannels(list, []ChannelPassword{p}); len(now) > 0 {
			still = append(now[0].names(), "")
		}
		for _, name := range p.names() {
			if !slices.Contains(still, name) && !slices.Contains(d.Channels, name) {
				d.Channels = append(d.Channels, name)
			}
		}
	}
}

// from returns the keyring's passwords in list without the deleted ones and
// without the channels whose password was deleted. Those in kept, the file's,
// were not deleted themselves.
func (d deletedChannels) from(list, kept []ChannelPassword) []ChannelPassword {
	gone := func(name string) bool { return slices.Contains(d.Channels, name) }
	var out []ChannelPassword
	for _, p := range cloneChannels(list) {
		if len(withChannels(kept, []ChannelPassword{p})) == 0 &&
			(d.All || !slices.ContainsFunc(p.names(), func(name string) bool { return !gone(name) })) {
			continue
		}
		p.Channels = slices.DeleteFunc(p.Channels, gone)
		if gone(p.Note) {
			p.Note = ""
		}
		out = append(out, p)
	}
	return out
}

// deletedFor returns the note for k, which is added if there is none.
func (d *notesData) deletedFor(k Key) *fileDeleted {
	i := slices.IndexFunc(d.Deleted, func(e fileDeleted) bool { return e.key() == k })
	if i < 0 {
		i = len(d.Deleted)
		d.Deleted = append(d.Deleted, fileDeleted{Host: k.Host, Port: k.Port, Username: k.Username})
	}
	return &d.Deleted[i]
}

// notesPath is where the notes are.
func (f *File) notesPath() string { return strings.TrimSuffix(f.path, ".json") + "-deleted.json" }

// loadNotes reads the notes; a damaged file has none. Caller holds f.mu.
func (f *File) loadNotes() (d notesData, err error) {
	data, err := os.ReadFile(filepath.Clean(f.notesPath()))
	if errors.Is(err, fs.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, &FileError{msg: "notes of deleted passwords not readable", err: err}
	}
	if err := json.Unmarshal(data, &d); err != nil {
		slog.Error("passwords: the notes of deleted passwords are damaged, starting empty", "err", err)
		return notesData{}, nil
	}
	return d, nil
}

// changeNote writes what fn makes of the note for k. Without any note there
// is no file. Caller holds f.mu.
func (f *File) changeNote(k Key, fn func(e *fileDeleted)) error {
	d, err := f.loadNotes()
	if err != nil {
		return err
	}
	if d.Version > fileVersion {
		return &FileError{msg: "notes of deleted passwords from a newer version of Murmel, not changed"}
	}
	fn(d.deletedFor(k))
	d.Deleted = slices.DeleteFunc(d.Deleted, func(e fileDeleted) bool { return !e.Server && e.none() })
	if len(d.Deleted) == 0 {
		if err := os.Remove(f.notesPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return &FileError{msg: "notes of deleted passwords not removed", err: err}
		}
		return nil
	}
	d.Version = fileVersion
	out, err := json.MarshalIndent(d, "", "  ")
	if err == nil {
		err = writeAtomic(f.notesPath(), append(out, '\n'))
	}
	if err != nil {
		return &FileError{msg: "notes of deleted passwords not written", err: err}
	}
	return nil
}

// change writes what fn makes of the file.
func (f *File) change(fn func(d *fileData)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changeLocked(fn)
}

// changeLocked is change for a caller that holds f.mu.
func (f *File) changeLocked(fn func(d *fileData)) error {
	d, readOnly, err := f.load()
	if err != nil {
		return err
	}
	if readOnly {
		return &FileError{msg: "from a newer version of Murmel, not changed"}
	}
	fn(&d)
	return f.write(d)
}

// Forget notes that k's server password is deleted, and deletes it.
func (f *File) Forget(k Key) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.changeNote(k, func(e *fileDeleted) { e.Server = true }); err != nil || !f.Exists() {
		return err
	}
	return f.changeLocked(func(d *fileData) {
		d.Passwords = slices.DeleteFunc(d.Passwords, func(e fileEntry) bool { return e.key() == k })
	})
}

// ChangeChannels is SaveChannels that notes which passwords that deletes.
// None for an account that has none here, or whose server password was
// deleted as well, deletes all there may be.
func (f *File) ChangeChannels(k Key, list []ChannelPassword) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, err := f.loadIfThere()
	if err != nil {
		return err
	}
	old := d.channels(k)
	hasServer := slices.ContainsFunc(d.Passwords, func(e fileEntry) bool { return e.key() == k })
	if err := f.changeNote(k, func(e *fileDeleted) {
		e.add(old, list)
		if len(list) == 0 && (len(old) == 0 || e.Server && !hasServer) {
			e.All = true
		}
	}); err != nil || !f.Exists() {
		return err
	}
	return f.changeLocked(func(d *fileData) { d.setChannels(k, list) })
}

// loadIfThere reads the file, empty when there is none. Caller holds f.mu.
func (f *File) loadIfThere() (fileData, error) {
	d, _, err := f.load()
	if errors.Is(err, fs.ErrNotExist) {
		return fileData{}, nil
	}
	return d, err
}

// Deleted returns the accounts with a note of something deleted.
func (f *File) Deleted() ([]Key, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, err := f.loadNotes()
	var keys []Key
	for _, e := range d.Deleted {
		keys = append(keys, e.key())
	}
	return keys, err
}

// deleted is the note for k and the channel passwords the file has for it.
func (f *File) deleted(k Key) (fileDeleted, []ChannelPassword, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	notes, err := f.loadNotes()
	note := *notes.deletedFor(k)
	if err != nil || !note.Server && note.none() {
		return note, nil, err
	}
	d, err := f.loadIfThere()
	return note, d.channels(k), err
}

// settle drops the notes for k, of its server password or its channel
// passwords: the keyring has no copy any more.
func (f *File) settle(k Key, server, channels bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changeNote(k, func(e *fileDeleted) {
		e.Server = e.Server && !server
		if channels {
			e.deletedChannels = deletedChannels{}
		}
	})
}

// noted says whether anything is noted as deleted.
func (m *Manager) noted() bool {
	if m.file == nil {
		return false
	}
	keys, err := m.file.Deleted()
	return err != nil || len(keys) > 0
}

// catchUp deletes from the unlocked keyring what was deleted while
// passwords were kept in the file. What fails stays noted.
func (m *Manager) catchUp() error {
	keys, err := m.file.Deleted()
	if err != nil {
		return err
	}
	var first error
	for _, k := range keys {
		err := m.catchUpWith(k)
		if first == nil {
			first = err
		}
		if kind := KindOf(err); err != nil && (kind == Refused || kind == Gone) {
			break // the others would fail as well, or ask again
		}
	}
	return first
}

// catchUpWith is catchUp for one account.
func (m *Manager) catchUpWith(k Key) error {
	note, kept, err := m.file.deleted(k)
	if err != nil {
		return err
	}
	if note.Server {
		if err := m.keyringCall(func() error { return m.keyring.Delete(k) }); err != nil {
			return err
		}
	}
	switch {
	case note.none():
	case note.All && len(kept) == 0: // also what cannot be read
		if err := m.keyringCall(func() error { return m.keyring.SaveChannels(k, nil) }); err != nil {
			return err
		}
	default:
		have, err := m.allKeyringChannels(k)
		if err != nil {
			return err
		}
		if left := note.from(have, kept); !sameChannels(left, have) {
			if err := m.keyringCall(func() error { return m.keyring.SaveChannels(k, left) }); err != nil {
				return err
			}
		}
	}
	return m.file.settle(k, true, true)
}

// tryCatchUp is catchUp after something else that went well: a failure is
// only logged, the notes stay.
func (m *Manager) tryCatchUp() {
	if !m.noted() {
		return
	}
	if err := m.catchUp(); err != nil {
		slog.Warn("passwords: deleted ones are still in the keyring", "err", err)
	}
}

// beforeChange makes the keyring lose what is noted as deleted for k, so
// that no note is left that would be about what is saved next. Damaged
// channel passwords are no reason not to replace them.
func (m *Manager) beforeChange(k Key) error {
	if !m.noted() {
		return nil
	}
	if err := m.keyringCall(m.keyring.Unlock); err != nil {
		return err
	}
	if err := m.catchUpWith(k); err != nil && KindOf(err) != Damaged {
		return err
	}
	m.tryCatchUp()
	return nil
}
