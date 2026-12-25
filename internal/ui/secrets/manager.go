package secrets

import (
	"errors"
	"log/slog"
	"sync"
)

// Passwords is the Store Murmel uses, which also tells where it saves.
type Passwords interface {
	Store
	// State is where passwords go (Unknown until detected).
	State() State
	// File describes the unencrypted password file.
	File() FileInfo
	// UseFile starts keeping passwords in the file (without a keyring);
	// StopUsingFile deletes it with all passwords in it (without a keyring
	// nothing is saved then).
	UseFile() error
	StopUsingFile() error
	// MoveToKeyring moves every password from the file into the keyring
	// and then deletes the file; on any failure the file stays whole.
	MoveToKeyring() error
	// ChooseFile keeps passwords in the file although there is a keyring:
	// the passwords of keys it lacks are copied from the keyring first.
	// ChooseKeyring undoes that: the passwords move back into the keyring
	// (as MoveToKeyring), which is used again.
	ChooseFile(keys []Key) error
	ChooseKeyring() error
}

// FileInfo describes the unencrypted password file.
type FileInfo struct {
	Path string
	// Exists: the file is there (it holds Count passwords, those of
	// channels included).
	Exists bool
	Count  int
	// Damaged lists copies of unreadable files that were set aside.
	Damaged []string
	// Offered: the file can be turned on or off here - without a keyring
	// (UseFile, StopUsingFile) or with one (ChooseFile, ChooseKeyring).
	Offered bool
	// Fixed: passwords are kept in the file whether or not there is a
	// keyring (the password-storage setting "file", which UseFile and
	// ChooseFile stand for).
	Fixed bool
	// Keyring: there is a keyring to keep passwords in instead.
	Keyring bool
}

// LeftNextTo reports whether passwords lie in the file although they
// could be in the keyring (state InKeyring): only a file that holds some
// counts; an empty one left behind does not.
func (i FileInfo) LeftNextTo(state State) bool {
	return state == InKeyring && i.Exists && i.Count > 0
}

// ErrNoKeyring is returned by a Manager without a keyring: nothing was
// saved, read or removed. The user interface already says so.
var ErrNoKeyring = &Error{Kind: Gone, msg: "no keyring"}

// errNotHere is returned for file operations that do not fit the state.
var errNotHere = errors.New("secrets: not possible in this state")

// Manager keeps passwords in the keyring while there is one, or in the
// unencrypted file when the user has chosen that (the password-storage
// setting "file"; with a keyring see ChooseFile). It detects the keyring
// once, also when the file is chosen. When the keyring in use turns out
// to be gone, it saves nothing until Murmel is started again (not in the
// file either).
//
// With a keyring and a file left from before, passwords are read from the
// keyring first and from the file second; whatever is saved goes to the
// keyring and leaves the file.
//
// While the file is chosen, the keyring is not asked to delete anything:
// the file notes what was deleted. Those passwords are not used any more,
// and leave the keyring once it is in use again and unlocked.
type Manager struct {
	keyring  Store
	file     *File // nil: no file
	onChange func()
	detected chan struct{}

	mu    sync.Mutex
	state State // as detected; NoKeyring once the keyring is gone
	lost  bool  // the keyring went away while Murmel ran
	// fixed: passwords stay in the file whether or not there is a
	// keyring (Open with "file", ChooseFile).
	fixed bool
}

// NewManager starts detect on a goroutine and returns at once; calls wait
// for the result. onChange runs (on some goroutine) whenever State or the
// file changes. file may be nil.
func NewManager(keyring Store, file *File, detect func() State, onChange func()) *Manager {
	return newManager(keyring, file, detect, onChange, false)
}

func newManager(keyring Store, file *File, detect func() State, onChange func(), fixed bool) *Manager {
	m := &Manager{keyring: keyring, file: file, onChange: onChange, detected: make(chan struct{}), fixed: fixed}
	go func() {
		s := detect()
		m.mu.Lock()
		m.state = s
		m.mu.Unlock()
		if fixed {
			slog.Info("passwords", "storage", m.State(), "set-by", "password-storage", "keyring", s)
		} else {
			slog.Info("passwords", "storage", m.State())
		}
		m.onChange()
		close(m.detected)
	}()
	return m
}

// Open returns the Manager for the setting storage: "file" keeps
// passwords only in file, which is created when the first password is
// saved; the keyring detect finds is called only by ChooseKeyring.
// Without a file nothing is saved then. Anything else uses the keyring
// detect finds (NewManager).
func Open(storage string, keyring Store, file *File, detect func() State, onChange func()) *Manager {
	return newManager(keyring, file, detect, onChange, storage == "file")
}

// ready waits for the detection, unless passwords are kept in the file
// anyway: the file is used at once, also while the keyring is still being
// looked for (or the bus does not answer).
func (m *Manager) ready() {
	if !m.isFixed() {
		<-m.detected
	}
}

func (m *Manager) isFixed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fixed
}

func (m *Manager) fileExists() bool { return m.file != nil && m.file.Exists() }

// State implements Passwords.
func (m *Manager) State() State {
	m.mu.Lock()
	s, lost, fixed := m.state, m.lost, m.fixed
	m.mu.Unlock()
	if fixed {
		if m.file == nil {
			return NoKeyring
		}
		return InFile
	}
	if s == NoKeyring && !lost && m.fileExists() {
		return InFile
	}
	return s
}

// File implements Passwords.
func (m *Manager) File() FileInfo {
	if m.file == nil {
		return FileInfo{}
	}
	m.mu.Lock()
	keyring := m.state == InKeyring && !m.lost
	offered := m.state == NoKeyring && !m.lost || keyring
	fixed := m.fixed
	m.mu.Unlock()
	info := FileInfo{Path: m.file.Path(), Exists: m.file.Exists(), Damaged: m.file.Damaged(),
		Offered: offered, Fixed: fixed, Keyring: keyring}
	if info.Exists {
		if n, err := m.file.count(); err == nil {
			info.Count = n
		}
	}
	return info
}

// keyringCall runs call on the keyring and notes a keyring that is gone.
func (m *Manager) keyringCall(call func() error) error {
	err := call()
	if KindOf(err) == Gone {
		m.mu.Lock()
		changed := m.state != NoKeyring || !m.lost
		m.state, m.lost = NoKeyring, true
		m.mu.Unlock()
		if changed {
			slog.Info("passwords: the keyring is gone", "err", err)
			m.onChange()
		}
	}
	return err
}

// Save implements Store.
func (m *Manager) Save(k Key, password string) error {
	m.ready()
	switch m.State() {
	case InFile:
		if m.isFixed() {
			if err := m.file.Create(); err != nil {
				return err
			}
		}
		return m.file.Save(k, password)
	case InKeyring:
		if err := m.keyringCall(func() error { return m.keyring.Save(k, password) }); err != nil {
			return err
		}
		m.leaveFile(k)
		return nil
	}
	return ErrNoKeyring
}

// leaveFile removes k from a file left from before, now that the keyring
// has it: also the note that it was deleted.
func (m *Manager) leaveFile(k Key) {
	if !m.fileExists() {
		return
	}
	err := m.file.Delete(k)
	if err == nil {
		err = m.file.settle(k, true, false)
	}
	if err != nil {
		slog.Warn("passwords: not removed from the password file", "err", err)
	}
	m.onChange()
}

// Lookup implements Store.
func (m *Manager) Lookup(k Key) (string, error) {
	m.ready()
	switch m.State() {
	case InFile:
		if m.isFixed() && !m.file.Exists() {
			return "", nil
		}
		return m.file.Lookup(k)
	case InKeyring:
		var pw string
		err := m.keyringCall(func() error {
			var err error
			pw, err = m.keyring.Lookup(k)
			return err
		})
		if err != nil || !m.fileExists() {
			return pw, err
		}
		if pw != "" {
			if note, _, err := m.file.deleted(k); err != nil || !note.Server {
				return pw, nil
			}
		}
		pw, err = m.file.Lookup(k)
		if err != nil {
			slog.Warn("passwords: the password file is not readable", "err", err)
			return "", nil
		}
		return pw, nil
	}
	return "", ErrNoKeyring
}

// Unlock implements Store. An unlocked keyring loses what was deleted while
// passwords were kept in a file left from before.
func (m *Manager) Unlock() error {
	m.ready()
	if m.State() != InKeyring {
		return nil
	}
	if err := m.keyringCall(m.keyring.Unlock); err != nil || !m.fileExists() {
		return err
	}
	if err := m.catchUp(); err != nil {
		slog.Warn("passwords: deleted ones are still in the keyring", "err", err)
	}
	return nil
}

// forget runs fn, which deletes something from the file in use and notes
// it. Without a file there is nothing to delete, but a keyring may have it.
func (m *Manager) forget(fn func() error) error {
	if m.isFixed() && !m.file.Exists() {
		m.mu.Lock()
		none := m.state == NoKeyring
		m.mu.Unlock()
		if none {
			return nil
		}
		if err := m.file.Create(); err != nil {
			return err
		}
	}
	return fn()
}

// Delete implements Store. The password goes from a file left from before
// first: when one of the two fails, the keyring still has its own, and trying
// again deletes the rest.
func (m *Manager) Delete(k Key) error {
	m.ready()
	switch m.State() {
	case InFile:
		return m.forget(func() error { return m.file.Forget(k) })
	case InKeyring:
		if m.fileExists() {
			if err := m.keyringCall(m.keyring.Unlock); err != nil {
				return err
			}
			if err := m.file.Delete(k); err != nil {
				return err
			}
			m.onChange()
		}
		if err := m.keyringCall(func() error { return m.keyring.Delete(k) }); err != nil || !m.fileExists() {
			return err
		}
		return m.file.settle(k, true, false)
	}
	return ErrNoKeyring
}

// Channels implements Store: like Lookup, from the keyring first and from a
// file left from before second.
func (m *Manager) Channels(k Key) ([]ChannelPassword, error) {
	m.ready()
	switch m.State() {
	case InFile:
		if m.isFixed() && !m.file.Exists() {
			return nil, nil
		}
		return m.file.Channels(k)
	case InKeyring:
		list, err := m.keyringChannels(k)
		if err != nil || len(list) > 0 || !m.fileExists() {
			return list, err
		}
		list, err = m.file.Channels(k)
		if err != nil {
			slog.Warn("passwords: the password file is not readable", "err", err)
			return nil, nil
		}
		return list, nil
	}
	return nil, ErrNoKeyring
}

// keyringChannels are the keyring's channel passwords for k without those
// the file notes as deleted.
func (m *Manager) keyringChannels(k Key) ([]ChannelPassword, error) {
	list, err := m.allKeyringChannels(k)
	if err != nil || len(list) == 0 || !m.fileExists() {
		return list, err
	}
	note, kept, err := m.file.deleted(k)
	if err != nil || note.none() {
		return list, nil
	}
	return note.from(list, kept), nil
}

func (m *Manager) allKeyringChannels(k Key) (list []ChannelPassword, err error) {
	err = m.keyringCall(func() error {
		var err error
		list, err = m.keyring.Channels(k)
		return err
	})
	return list, err
}

// SaveChannels implements Store: like Save. When list only leaves some out,
// or all, those go from a file left from before first, as in Delete.
func (m *Manager) SaveChannels(k Key, list []ChannelPassword) error {
	m.ready()
	switch m.State() {
	case InFile:
		if len(list) == 0 {
			return m.forget(func() error { return m.file.ChangeChannels(k, nil) })
		}
		if m.isFixed() {
			if err := m.file.Create(); err != nil {
				return err
			}
		}
		return m.file.ChangeChannels(k, list)
	case InKeyring:
		if m.fileExists() {
			if err := m.keyringCall(m.keyring.Unlock); err != nil {
				return err
			}
			if err := m.removeFromFile(k, list); err != nil {
				return err
			}
			m.onChange()
		}
		if err := m.keyringCall(func() error { return m.keyring.SaveChannels(k, list) }); err != nil {
			return err
		}
		if !m.fileExists() {
			return nil
		}
		if len(list) == 0 {
			return m.file.settle(k, false, true)
		}
		err := m.file.SaveChannels(k, nil)
		if err == nil {
			err = m.file.settle(k, false, true)
		}
		if err != nil {
			slog.Warn("passwords: not removed from the password file", "err", err)
		}
		m.onChange()
		return nil
	}
	return ErrNoKeyring
}

// removeFromFile takes the channel passwords that list leaves out from the
// file, if list has no new ones. Those it keeps stay in the file until the
// keyring has them.
func (m *Manager) removeFromFile(k Key, list []ChannelPassword) error {
	left, ferr := m.file.Channels(k)
	if len(list) > 0 {
		have, err := m.keyringChannels(k)
		if err != nil && KindOf(err) != Damaged {
			return err
		}
		if len(have) == 0 {
			have = left
		}
		if len(withChannels(have, list)) == len(have) || len(withChannels(list, have)) < len(list) {
			return nil
		}
	}
	if ferr != nil {
		return ferr
	}
	kept := withChannels(left, list)
	if len(kept) == len(left) {
		return nil
	}
	return m.file.SaveChannels(k, kept)
}

// UseFile implements Passwords.
func (m *Manager) UseFile() error {
	<-m.detected
	m.mu.Lock()
	ok := m.state == NoKeyring && !m.lost && !m.fixed
	m.mu.Unlock()
	if !ok || m.file == nil {
		return errNotHere
	}
	if err := m.file.Create(); err != nil {
		return err
	}
	m.mu.Lock()
	m.fixed = true
	m.mu.Unlock()
	m.onChange()
	return nil
}

// StopUsingFile implements Passwords. It also deletes a file left from
// before next to a keyring, once the keyring has lost what the file notes as
// deleted.
func (m *Manager) StopUsingFile() error {
	<-m.detected
	m.mu.Lock()
	given := m.fixed && m.state == InKeyring && !m.lost // ChooseKeyring is the way then
	m.mu.Unlock()
	if m.file == nil || given {
		return errNotHere
	}
	if m.State() == InKeyring && m.fileExists() {
		if keys, err := m.file.Deleted(); err == nil && len(keys) > 0 {
			if err := m.keyringCall(m.keyring.Unlock); err != nil {
				return err
			}
			if err := m.catchUp(); err != nil {
				return err
			}
		}
	}
	err := m.file.Remove()
	if err == nil {
		m.mu.Lock()
		m.fixed = false
		m.mu.Unlock()
	}
	m.onChange()
	return err
}

// MoveToKeyring implements Passwords: each password is saved, read back
// and compared; only when all of them are in the keyring is the file
// deleted, with the damaged copies set aside next to it. Channel passwords
// join those the keyring has for the account. What was deleted while the
// file was in use leaves the keyring first. A keyring that stays locked
// moves nothing.
func (m *Manager) MoveToKeyring() error {
	<-m.detected
	if m.State() != InKeyring || !m.fileExists() {
		return errNotHere
	}
	if err := m.keyringCall(m.keyring.Unlock); err != nil {
		return err
	}
	if err := m.catchUp(); err != nil {
		return err
	}
	keys, err := m.file.Entries()
	if err != nil {
		return err
	}
	for _, k := range keys {
		pw, err := m.file.Lookup(k)
		if err != nil {
			return err
		}
		if err := m.keyringCall(func() error { return m.keyring.Save(k, pw) }); err != nil {
			return err
		}
		var back string
		if err := m.keyringCall(func() error {
			var err error
			back, err = m.keyring.Lookup(k)
			return err
		}); err != nil {
			return err
		}
		if back != pw {
			return &Error{Kind: Other, msg: "the keyring returned a different password"}
		}
	}
	if err := m.moveChannelsToKeyring(); err != nil {
		return err
	}
	err = m.file.Remove()
	m.onChange()
	return err
}

func (m *Manager) moveChannelsToKeyring() error {
	keys, err := m.file.ChannelEntries()
	if err != nil {
		return err
	}
	for _, k := range keys {
		left, err := m.file.Channels(k)
		if err != nil {
			return err
		}
		have, err := m.keyringChannels(k)
		if err != nil {
			return err
		}
		all := MergeChannels(have, left)
		if err := m.keyringCall(func() error { return m.keyring.SaveChannels(k, all) }); err != nil {
			return err
		}
		back, err := m.keyringChannels(k)
		if err != nil {
			return err
		}
		if !sameChannels(back, all) {
			return &Error{Kind: Other, msg: "the keyring returned different channel passwords"}
		}
	}
	return nil
}

// ChooseFile implements Passwords. The file gets the keyring's password
// for each of keys that has one and that the file lacks, and the channel
// passwords likewise; a file left from before keeps what it has. The keyring
// is not changed. When a password cannot be read or written, or the keyring
// stays locked, nothing changes (a file created here is removed again).
func (m *Manager) ChooseFile(keys []Key) error {
	<-m.detected
	m.mu.Lock()
	ok := m.state == InKeyring && !m.lost && !m.fixed
	m.mu.Unlock()
	if !ok || m.file == nil {
		return errNotHere
	}
	if err := m.keyringCall(m.keyring.Unlock); err != nil {
		return err
	}
	// The passwords are read from the keyring before the file is made:
	// while the keyring asks (it may be locked) or when it fails, no file
	// lies about, not even when Murmel ends meanwhile.
	existed := m.file.Exists()
	type copied struct {
		k  Key
		pw string
	}
	var copies []copied
	for _, k := range keys {
		// What the file has stays: only missing passwords are copied.
		if existed {
			if note, _, err := m.file.deleted(k); err != nil {
				return err
			} else if note.Server {
				continue
			}
			if have, err := m.file.Lookup(k); err != nil {
				return err
			} else if have != "" {
				continue
			}
		}
		var pw string
		if err := m.keyringCall(func() error {
			var err error
			pw, err = m.keyring.Lookup(k)
			return err
		}); err != nil {
			return err
		}
		if pw != "" {
			copies = append(copies, copied{k, pw})
		}
	}
	channels := map[Key][]ChannelPassword{}
	for _, k := range keys {
		list, err := m.missingChannels(k, existed)
		if err != nil {
			return err
		}
		if len(list) > 0 {
			channels[k] = list
		}
	}
	if err := m.file.Create(); err != nil {
		return err
	}
	undo := func() {
		if !existed {
			_ = m.file.Remove()
		}
	}
	for _, c := range copies {
		if err := m.file.Save(c.k, c.pw); err != nil {
			undo()
			return err
		}
	}
	for k, list := range channels {
		if err := m.file.SaveChannels(k, list); err != nil {
			undo()
			return err
		}
	}
	m.mu.Lock()
	m.fixed = true
	m.mu.Unlock()
	m.onChange()
	return nil
}

// missingChannels are the keyring's channel passwords for k, none when the
// file (existed: there is one) has its own.
func (m *Manager) missingChannels(k Key, existed bool) ([]ChannelPassword, error) {
	if existed {
		if have, err := m.file.Channels(k); err != nil || len(have) > 0 {
			return nil, err
		}
	}
	return m.keyringChannels(k)
}

// ChooseKeyring implements Passwords. When moving fails, the file stays
// in use.
func (m *Manager) ChooseKeyring() error {
	<-m.detected
	m.mu.Lock()
	ok := m.state == InKeyring && !m.lost && m.fixed
	if ok {
		m.fixed = false
	}
	m.mu.Unlock()
	if !ok {
		return errNotHere
	}
	if !m.fileExists() {
		m.onChange()
		return nil
	}
	if err := m.MoveToKeyring(); err != nil {
		m.mu.Lock()
		m.fixed = true
		m.mu.Unlock()
		m.onChange()
		return err
	}
	return nil
}
