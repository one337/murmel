package secrets

import "slices"

// fileDeleted notes, in the password file, what was deleted for an account
// while passwords were kept there: a keyring may still have a copy, which
// goes once the passwords move there. It never says what a password was.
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

// from returns the keyring's passwords in list without the deleted ones.
// Those in kept, the file's, were not deleted, but may have lost channels.
func (d deletedChannels) from(list, kept []ChannelPassword) []ChannelPassword {
	gone := func(name string) bool { return slices.Contains(d.Channels, name) }
	var out []ChannelPassword
	for _, p := range cloneChannels(list) {
		if len(withChannels(kept, []ChannelPassword{p})) > 0 {
			p.Channels = slices.DeleteFunc(p.Channels, gone)
			if gone(p.Note) {
				p.Note = ""
			}
		} else if d.All || !slices.ContainsFunc(p.names(), func(name string) bool { return !gone(name) }) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// deletedFor returns the note for k, which is added if there is none.
func (d *fileData) deletedFor(k Key) *fileDeleted {
	i := slices.IndexFunc(d.Deleted, func(e fileDeleted) bool { return e.key() == k })
	if i < 0 {
		i = len(d.Deleted)
		d.Deleted = append(d.Deleted, fileDeleted{Host: k.Host, Port: k.Port, Username: k.Username})
	}
	return &d.Deleted[i]
}

// change writes what fn makes of the file.
func (f *File) change(fn func(d *fileData)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, readOnly, err := f.load()
	if err != nil {
		return err
	}
	if readOnly {
		return &FileError{msg: "from a newer version of Murmel, not changed"}
	}
	fn(&d)
	d.Deleted = slices.DeleteFunc(d.Deleted, func(e fileDeleted) bool { return !e.Server && e.none() })
	return f.write(d)
}

// Forget deletes k's server password and notes that.
func (f *File) Forget(k Key) error {
	return f.change(func(d *fileData) {
		d.Passwords = slices.DeleteFunc(d.Passwords, func(e fileEntry) bool { return e.key() == k })
		d.deletedFor(k).Server = true
	})
}

// ChangeChannels is SaveChannels that notes which passwords that deletes.
// None for an account that has none here, or whose server password was
// deleted as well, deletes all there may be.
func (f *File) ChangeChannels(k Key, list []ChannelPassword) error {
	return f.change(func(d *fileData) {
		old := d.channels(k)
		note := d.deletedFor(k)
		note.add(old, list)
		if len(list) == 0 && (len(old) == 0 || note.Server) {
			note.All = true
		}
		d.setChannels(k, list)
	})
}

// Deleted returns the accounts with a note of something deleted.
func (f *File) Deleted() ([]Key, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, _, err := f.load()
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
	d, _, err := f.load()
	return *d.deletedFor(k), d.channels(k), err
}

// settle drops the notes for k, of its server password or its channel
// passwords: the keyring has no copy any more.
func (f *File) settle(k Key, server, channels bool) error {
	note, _, err := f.deleted(k)
	if err != nil || (!server || !note.Server) && (!channels || note.none()) {
		return err
	}
	return f.change(func(d *fileData) {
		e := d.deletedFor(k)
		e.Server = e.Server && !server
		if channels {
			e.deletedChannels = deletedChannels{}
		}
	})
}

// catchUp deletes from the unlocked keyring what was deleted while
// passwords were kept in the file. What fails stays noted.
func (m *Manager) catchUp() error {
	keys, err := m.file.Deleted()
	if err != nil {
		return err
	}
	for _, k := range keys {
		note, kept, err := m.file.deleted(k)
		if err != nil {
			return err
		}
		if note.Server {
			if err := m.keyringCall(func() error { return m.keyring.Delete(k) }); err != nil {
				return err
			}
		}
		if !note.none() {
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
		if err := m.file.settle(k, true, true); err != nil {
			return err
		}
	}
	return nil
}
