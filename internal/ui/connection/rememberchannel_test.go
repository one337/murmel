package connection

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/secrets"
)

const (
	askLocked = "You may not enter the channel Locked. If it has a password, enter it here."
	// The switch's subtitle for a saved connection, and for another one.
	inKeyring     = "Stored in your keyring"
	alsoInKeyring = "Also saves the connection, the password in your keyring"
)

// lockedServer is a session with a server whose channel 7, "Locked", needs
// the password "geheim"; its account is saved with the channel passwords
// kept.
func lockedServer(t *testing.T, kept ...secrets.ChannelPassword) (s *session, m *murmur, store *memStore, key secrets.Key) {
	t.Helper()
	s, m = newSession(t), startMurmur(t)
	store = s.ctrl.passwords.(connPasswords).Passwords.(*memStore)
	e := testerAt(m, "Demo")
	key = accountOf(e)
	if len(kept) > 0 {
		s.st.SetServers([]settings.ServerEntry{e})
		if err := store.SaveChannels(key, kept); err != nil {
			t.Fatal(err)
		}
	}
	m.then(connMode{locked: 7, lockToken: "geheim", below: 8}, connMode{locked: 7, lockToken: "geheim", below: 8})
	return s, m, store, key
}

// save saves the account the session connects to m with.
func (s *session) save(m *murmur) { s.st.SetServers([]settings.ServerEntry{testerAt(m, "Demo")}) }

// switchRemember presses the switch of the prompt that shows. It takes a
// press only once the prompt is there, and then moves over for a moment.
func switchRemember(t *testing.T, s *session) {
	t.Helper()
	var was bool
	onMain(func() { was = rememberSwitch(shownAlertNow(s)).Active() })
	var pressed time.Time
	waitUntil(t, "the switch to move", func() (moved bool) {
		onMain(func() {
			row := rememberSwitch(shownAlertNow(s))
			if moved = row.Active() != was; !moved && row.Mapped() && time.Since(pressed) > time.Second {
				pressed = time.Now()
				row.Activate()
			}
		})
		return moved
	})
}

// connectLocked connects and waits until the window knows channel id.
func connectLocked(t *testing.T, s *session, m *murmur, id uint32) *murmurConn {
	t.Helper()
	c := s.connect(t, m)
	c.waitSynced(t)
	s.waitConnected(t)
	waitUntil(t, "the channel", func() bool { _, ok := s.b.State().Channels[id]; return ok })
	return c
}

func (m *memStore) kept(k secrets.Key) []secrets.ChannelPassword {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.channels[k])
}

func sameKept(a, b []secrets.ChannelPassword) bool {
	return slices.EqualFunc(a, b, func(x, y secrets.ChannelPassword) bool {
		return x.Password == y.Password && slices.Equal(x.Channels, y.Channels)
	})
}

func chpw(password string, channels ...string) secrets.ChannelPassword {
	return secrets.ChannelPassword{Password: password, Channels: channels}
}

// promptShown is what a channel password prompt shows.
type promptShown struct {
	body, field, sub  string
	switchable, saves bool
}

// rememberSwitch is the switch in the alert's extra child.
func rememberSwitch(alert *adw.AlertDialog) (row *adw.SwitchRow) {
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if r, ok := coreglib.BaseObject(w).Cast().(*adw.SwitchRow); ok {
			row = r
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil && row == nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(alert.ExtraChild())
	return row
}

// waitPrompt waits for a prompt that shows want.
func waitPrompt(t *testing.T, s *session, want promptShown) {
	t.Helper()
	var got promptShown
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		onMain(func() {
			a := shownAlertNow(s)
			if a == nil {
				return
			}
			e, r := findPasswordEntry(a), rememberSwitch(a)
			if e == nil || r == nil {
				return
			}
			got = promptShown{a.Body(), e.Title(), r.Subtitle(), r.Sensitive(), r.Active()}
		})
		if got == want {
			return
		}
	}
	t.Fatalf("the prompt shows\n%+v, want\n%+v", got, want)
}

// channel means the channel with this ID as the session has it now.
func (s *session) channel(id uint32) bus.ChannelRef {
	if ch, ok := s.b.State().Channels[id]; ok {
		return ch.Ref()
	}
	return bus.ChannelRef{ChannelID: id}
}

func (s *session) inChannel(id uint32) bool {
	st := s.b.State()
	return st.Users[st.SelfSession].Channel == id
}

// A password remembered at the prompt is kept once the server lets the user
// in, for joining and for listening in; the next login brings it along, and
// nothing is asked. A connection that is not saved yet is saved with it, so
// there the user has to choose it.
func TestGTKChannelPasswordIsRemembered(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct{ listen, saved bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		s, m, store, key := lockedServer(t)
		if tt.saved {
			s.save(m)
		}
		connectLocked(t, s, m, 7)
		body := askLocked
		if tt.listen {
			s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(7)})
			body = "You may not listen in on the channel Locked. If it has a password, enter it here."
		} else {
			s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
		}
		if tt.saved {
			waitPrompt(t, s, promptShown{body, "Password", inKeyring, true, true})
		} else {
			waitPrompt(t, s, promptShown{body, "Password", alsoInKeyring, true, false})
			switchRemember(t, s)
		}
		answerPrompt(t, s, "geheim")
		waitUntil(t, "the password to be kept", func() bool {
			return sameKept(store.kept(key), []secrets.ChannelPassword{chpw("geheim", "Locked")})
		})
		if got := s.st.Servers(); len(got) != 1 || accountOf(got[0]) != key {
			t.Errorf("saved connections %+v", got)
		}
		if _, there := store.stored(key); there {
			t.Error("a server password was stored")
		}

		c := connectLocked(t, s, m, 7)
		c.mu.Lock()
		login := c.login
		c.mu.Unlock()
		if !slices.Equal(login, []string{"geheim"}) {
			t.Errorf("logged in with %q", login)
		}
		s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
		waitUntil(t, "the user to be in the channel", func() bool { return s.inChannel(7) })
		if shownAlert(s) != nil {
			t.Error("asked for the password")
		}
	}
}

// What the server refuses is never kept; the right one after it is, if the
// user wants that. The prompt that asks again keeps their choice.
func TestGTKRefusedChannelPasswordIsNotKept(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		second          string
		saved, switched bool
		want            []secrets.ChannelPassword
	}{
		{"auch falsch", true, false, nil},
		{"geheim", true, false, []secrets.ChannelPassword{chpw("geheim", "Locked")}},
		{"geheim", true, true, nil},
		{"geheim", false, false, nil},
		{"geheim", false, true, []secrets.ChannelPassword{chpw("geheim", "Locked")}},
	} {
		s, m, store, key := lockedServer(t)
		sub, before := alsoInKeyring, 0
		if tt.saved {
			s.save(m)
			sub, before = inKeyring, 1
		}
		connectLocked(t, s, m, 7)
		wrong := wrongPasswords(t, s)
		s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
		waitPrompt(t, s, promptShown{askLocked, "Password", sub, true, tt.saved})
		if tt.switched {
			switchRemember(t, s)
		}
		answerPrompt(t, s, "falsch")
		waitPrompt(t, s, promptShown{askLocked, "Not accepted", sub, true, tt.saved != tt.switched})
		if got := store.kept(key); got != nil || len(s.st.Servers()) != before {
			t.Errorf("a refused password was kept: %+v, saved %+v", got, s.st.Servers())
		}
		answerPrompt(t, s, tt.second)
		waitUntil(t, "the end", func() bool { return s.inChannel(7) || len(wrong()) == 1 })
		if tt.want != nil {
			waitUntil(t, "the password to be kept", func() bool {
				return sameKept(store.kept(key), tt.want) && len(s.st.Servers()) == 1
			})
			continue
		}
		time.Sleep(100 * time.Millisecond) // a wrong save would be there
		if got := store.kept(key); got != nil || len(s.st.Servers()) != before {
			t.Errorf("%+v: kept %+v, saved %+v", tt, got, s.st.Servers())
		}
	}
}

// Where a kept password no longer lets the user in, the prompt says so, and
// the new one takes its place; the others stay. A channel below the closed
// one is the same case.
func TestGTKKeptChannelPasswordNoLongerAccepted(t *testing.T) {
	needGTK(t)
	const body = "The server no longer accepts the saved password for Locked."
	for _, channel := range []uint32{7, 8} {
		s, m, store, key := lockedServer(t, chpw("alt", "Locked"), chpw("zwei", "Den", "Locked"), chpw("drei"))
		c := connectLocked(t, s, m, 8)
		if channel == 7 {
			s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
		} else {
			s.b.Emit(bus.ListeningStartRequested{ChannelRef: s.channel(8)})
		}
		waitPrompt(t, s, promptShown{body, "New password", "Replaces the saved password", true, true})
		// A kept password that is refused here stays with the connection:
		// another channel may need it.
		answerPrompt(t, s, "ALT")
		waitPrompt(t, s, promptShown{body, "Not accepted", "Replaces the saved password", true, true})
		answerPrompt(t, s, "geheim")
		want := []secrets.ChannelPassword{chpw("zwei", "Den"), chpw("drei"), chpw("geheim", "Locked")}
		waitUntil(t, "the password to be replaced", func() bool { return sameKept(store.kept(key), want) })
		for _, tokens := range c.tokenLists() {
			if !slices.Contains(tokens, "alt") {
				t.Errorf("a kept password left the connection: %q", tokens)
			}
		}
	}
}

// A connection forgotten while it runs is no saved one any more: the prompt
// says that it would be saved again.
func TestGTKPromptAfterForgettingTheConnection(t *testing.T) {
	needGTK(t)
	s, m, _, _ := lockedServer(t, chpw("alt", "Locked"))
	connectLocked(t, s, m, 7)
	s.st.SetServers(nil)
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	waitPrompt(t, s, promptShown{"The server no longer accepts the saved password for Locked.", "New password", alsoInKeyring, true, false})
}

// Where several channels have the name, the note does not say whose
// password it is: the prompt does not claim that it is out of date, and the
// new one does not take its place.
func TestGTKKeptPasswordOfAnotherChannelWithTheName(t *testing.T) {
	needGTK(t)
	s, m, store, key := lockedServer(t, chpw("alt", "Locked"))
	c := connectLocked(t, s, m, 7)
	c.send(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(9), Parent: proto.Uint32(0), Name: proto.String("Locked")})
	waitUntil(t, "the other channel", func() bool { _, ok := s.b.State().Channels[9]; return ok })
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	waitPrompt(t, s, promptShown{askLocked, "Password", inKeyring, true, true})
	answerPrompt(t, s, "geheim")
	want := []secrets.ChannelPassword{chpw("alt", "Locked"), chpw("geheim", "Locked")}
	waitUntil(t, "both passwords", func() bool { return sameKept(store.kept(key), want) })
}

// The prompt says where the password goes, and offers nothing without a
// keyring; joining works all the same.
func TestGTKChannelPromptNamesThePlace(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		state      secrets.State
		sub        string
		switchable bool
	}{
		{secrets.NoKeyring, "No keyring found, see Preferences", false},
		{secrets.InFile, "Stored in an unencrypted file", true},
	} {
		s, m, store, key := lockedServer(t)
		s.save(m)
		store.mu.Lock()
		store.state = tt.state
		store.mu.Unlock()
		connectLocked(t, s, m, 7)
		s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
		waitPrompt(t, s, promptShown{askLocked, "Password", tt.sub, tt.switchable, tt.switchable})
		answerPrompt(t, s, "geheim")
		waitUntil(t, "the user to be in the channel", func() bool { return s.inChannel(7) })
		if tt.switchable {
			waitUntil(t, "the password to be kept", func() bool { return len(store.kept(key)) == 1 })
			continue
		}
		time.Sleep(100 * time.Millisecond)
		if got := store.kept(key); got != nil {
			t.Errorf("without a keyring: kept %+v", got)
		}
	}
}

// With the keyring locked nothing that is kept gets lost: the password is
// not stored, a message says so, and its retry adds it to the others.
func TestGTKChannelPasswordWithALockedKeyring(t *testing.T) {
	needGTK(t)
	s, m, store, key := lockedServer(t, chpw("alt", "Den"))
	connectLocked(t, s, m, 7)
	problems := make(chan bus.PasswordProblem, 4)
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.PasswordProblem) { problems <- ev }))
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	waitPrompt(t, s, promptShown{askLocked, "Password", inKeyring, true, true})
	store.lock(false)
	answerPrompt(t, s, "geheim")
	var ev bus.PasswordProblem
	select {
	case ev = <-problems:
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
	if ev.Text != passwordProblem(errRefused, false) || ev.Retry == nil {
		t.Errorf("message %q, retry %v", ev.Text, ev.Retry != nil)
	}
	if got := store.kept(key); !sameKept(got, []secrets.ChannelPassword{chpw("alt", "Den")}) {
		t.Errorf("kept while locked: %+v", got)
	}
	store.lock(true)
	onMain(ev.Retry)
	waitUntil(t, "both passwords", func() bool {
		return sameKept(store.kept(key), []secrets.ChannelPassword{chpw("alt", "Den"), chpw("geheim", "Locked")})
	})
}

// Whoever did not unlock the keyring when connecting is not asked again when
// entering a channel, however they connected: Murmel asks for the channel's
// password right away. Once something could be saved, the keyring is open,
// and what is kept there is used.
func TestGTKRefusedKeyringIsLeftAlone(t *testing.T) {
	needGTK(t)
	for _, how := range []string{"dialled", "from the list", "from the form", "from the form, typed"} {
		s, m, store, key := lockedServer(t, chpw("geheim", "Locked"))
		reads := func() int { store.mu.Lock(); defer store.mu.Unlock(); return store.reads + store.lookups }
		store.lock(false)
		switch how {
		case "dialled":
			connectLocked(t, s, m, 7)
		case "from the list":
			s.trust(t, m)
			onMain(func() { s.ctrl.connectSaved(s.st.Servers()[0]) })
		default:
			s.trust(t, m)
			x := &managerFixture{c: s.ctrl}
			onMain(func() {
				e := s.st.Servers()[0]
				x.dialog, x.mgr = s.ctrl.newManager(ui.ConnectRequest{Host: e.Host, Port: e.Port, Username: e.Username})
				x.f = x.mgr.form
				x.dialog.Present(s.ctrl.win)
			})
			waitUntil(t, "the refusal", func() bool { return x.notice() != "" })
			if how == "from the form, typed" {
				onMain(func() { x.f.password.SetText("typed") })
			}
			x.click(connectButton)
		}
		if how != "dialled" {
			m.next(t).waitSynced(t)
			s.waitConnected(t)
			waitUntil(t, "the channel", func() bool { _, ok := s.b.State().Channels[7]; return ok })
		}
		time.Sleep(50 * time.Millisecond)
		before := reads()
		if before != 1 {
			t.Errorf("%s: read %d times to connect, want once", how, before)
		}
		for range 2 {
			s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
			waitPrompt(t, s, promptShown{askLocked, "Password", inKeyring, true, true})
			onMain(func() { shownAlertNow(s).ForceClose() })
			waitUntil(t, "the prompt to go", func() bool { return shownAlert(s) == nil })
		}
		if got := reads() - before; got != 0 {
			t.Errorf("%s: read %d times more after the refusal", how, got)
		}

		store.lock(true) // now the user unlocks it, for saving
		onMain(func() { s.ctrl.savePassword(key, "server-secret") })
		waitUntil(t, "the server password saved", func() bool { pw, _ := store.stored(key); return pw == "server-secret" })
		s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
		waitUntil(t, "the user to be in the channel", func() bool { return s.inChannel(7) })
		if shownAlert(s) != nil {
			t.Errorf("%s: asked for a password that is kept", how)
		}
	}
}

// The refusal belongs to the connection: the next one looks again.
func TestGTKRefusalEndsWithTheConnection(t *testing.T) {
	needGTK(t)
	s, m, store, _ := lockedServer(t, chpw("geheim", "Locked"))
	store.lock(false)
	connectLocked(t, s, m, 7)
	store.mu.Lock()
	store.locked = false
	store.mu.Unlock()
	if got := connectLocked(t, s, m, 7).login; !slices.Equal(got, []string{"geheim"}) {
		t.Errorf("logged in with %q", got)
	}
}

// What saving, reading and unlocking say about the keyring: every refusal
// counts; only something saved shows that it is open again.
func TestKeyringRefusalIsNoted(t *testing.T) {
	for _, tt := range []struct {
		name string
		call func(connPasswords) error
		// noted after success, from a refusal before
		after bool
	}{
		{"unlock", func(s connPasswords) error { return s.Unlock() }, true},
		{"lookup", func(s connPasswords) error { _, err := s.Lookup(accountOf(editA)); return err }, true},
		{"channels", func(s connPasswords) error { _, err := s.Channels(accountOf(editA)); return err }, true},
		{"save", func(s connPasswords) error { return s.Save(accountOf(editA), "x") }, false},
		{"save channels", func(s connPasswords) error { return s.SaveChannels(accountOf(editA), nil) }, false},
	} {
		c := &Controller{}
		m := &memStore{}
		s := connPasswords{m, c}
		if err := tt.call(s); err != nil { // no connection yet
			t.Errorf("%s: %v", tt.name, err)
		}
		c.lastDial = &dialParams{}
		m.lock(false)
		if err := tt.call(s); secrets.KindOf(err) != secrets.Refused || !c.keyringRefused() {
			t.Errorf("%s refused: error %v, noted %v", tt.name, err, c.keyringRefused())
		}
		m.locked = false
		if err := tt.call(s); err != nil || c.keyringRefused() != tt.after {
			t.Errorf("%s done: error %v, noted %v, want %v", tt.name, err, c.keyringRefused(), tt.after)
		}
	}
	// Another failure says nothing.
	for _, before := range []bool{false, true} {
		c := &Controller{lastDial: &dialParams{refused: before}}
		if err := (connPasswords{&memStore{err: errOther}, c}).Save(accountOf(editA), "x"); err == nil || c.keyringRefused() != before {
			t.Errorf("another error: %v, noted %v, want %v", err, c.keyringRefused(), before)
		}
	}
}

// Connecting without a password tidies up a stored one, but not after the
// user refused to unlock the keyring: that could ask once more.
func TestNoTidyingUpAfterARefusal(t *testing.T) {
	for _, refused := range []bool{false, true} {
		m := &memStore{}
		c := &Controller{settings: settings.NewMemory(), appBus: bus.New(nil), lastDial: &dialParams{refused: refused}}
		c.passwords = connPasswords{m, c}
		c.saveServer(testEntry, "")
		c.removals.Wait()
		if want := map[bool]int{false: 1, true: 0}[refused]; m.lookups != want {
			t.Errorf("refused %v: %d lookups, want %d", refused, m.lookups, want)
		}
	}
}

// Whoever did not unlock the keyring for the server password is not asked
// a second time for the channels' when connecting.
func TestGTKLockedKeyringIsAskedOnceToConnect(t *testing.T) {
	needGTK(t)
	s, m, store, _ := lockedServer(t, chpw("geheim", "Locked"))
	s.trust(t, m)
	store.lock(false)
	onMain(func() { s.ctrl.connectSaved(s.st.Servers()[0]) })
	m.next(t).waitSynced(t)
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.lookups != 1 || store.reads != 0 {
		t.Errorf("%d reads of the server password, %d of the channels'", store.lookups, store.reads)
	}
}

// Only being let into the channel asked for counts: moved elsewhere
// meanwhile, the user has not shown that the password is right.
func TestGTKMovedElsewhereKeepsNoChannelPassword(t *testing.T) {
	needGTK(t)
	s, m, store, key := lockedServer(t)
	m.first(func(mode *connMode) { mode.noAnswer = 99 })
	c := connectLocked(t, s, m, 8)
	c.send(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(99), Parent: proto.Uint32(0), Name: proto.String("Silent")})
	waitUntil(t, "the channel", func() bool { return s.channel(99).ChannelSerial != 0 })
	s.b.Emit(bus.AccessTokenAdded{ChannelRef: s.channel(99), Token: "geheim", Remember: true}) // the server does not answer
	waitUntil(t, "the password to reach the server", func() bool { return len(c.tokenLists()) == 1 })
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ChannelId: proto.Uint32(8), ListeningChannelAdd: []uint32{7}})
	waitUntil(t, "the move", func() bool { return s.inChannel(8) })
	onMain(func() {})
	time.Sleep(100 * time.Millisecond) // a wrong save would be there
	if got := store.kept(key); got != nil || len(s.st.Servers()) != 0 {
		t.Errorf("kept %+v, saved %+v", got, s.st.Servers())
	}
}
