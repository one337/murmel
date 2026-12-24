package connection

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/secrets"
)

// newCertificate makes a certificate and returns its id.
func newCertificate(t *testing.T, m *certs.Manager, name string) string {
	t.Helper()
	id, err := m.Generate(name, "")
	if err != nil {
		t.Fatal(err)
	}
	return id.Meta.ID
}

func avatarOf(e settings.ServerEntry) string {
	return avatarpick.AccountKey(e.Host, e.Port, e.Username)
}

// savedAccount is what is saved for a connection.
type savedAccount struct {
	entry            settings.ServerEntry
	password, avatar string
	channels         string
}

func (c *Controller) savedAccount(m *memStore, e settings.ServerEntry) savedAccount {
	s := savedAccount{avatar: string(c.avatarStore().Load(avatarOf(e))), channels: strings.Join(m.channelsOf(accountOf(e)), " ")}
	s.password, _ = m.stored(accountOf(e))
	if i := serverIndex(c.settings.Servers(), e.Host, e.Port, e.Username); i >= 0 {
		s.entry = c.settings.Servers()[i]
	}
	return s
}

// saveWhole saves e with a certificate, an avatar and passwords of its own,
// while another certificate was the last one used, and returns what is saved
// and that other certificate.
func (c *Controller) saveWhole(t *testing.T, m *memStore, e settings.ServerEntry, others ...settings.ServerEntry) (saved savedAccount, last string) {
	t.Helper()
	e.IdentityID = newCertificate(t, c.certs, "saved")
	last = newCertificate(t, c.certs, "last")
	c.settings.SetLastIdentity(last)
	c.settings.SetServers(append(others, e))
	if err := c.avatarStore().Save(avatarOf(e), []byte("saved picture")); err != nil {
		t.Fatal(err)
	}
	_ = m.Save(accountOf(e), "saved")
	_ = m.SaveChannels(accountOf(e), []secrets.ChannelPassword{chpw("channel", "VIP")})
	return c.savedAccount(m, e), last
}

// openRequest opens the Server Manager for req and presents it.
func (x *managerFixture) openRequest(req ui.ConnectRequest) {
	onMain(func() {
		x.dialog, x.mgr = x.c.newManager(req)
		x.f, x.s = x.mgr.form, x.mgr.list
		x.dialog.Present(x.c.win)
	})
}

// A link to a saved connection leaves all that it does not name as it is
// saved, whichever button follows, also when the keyring stays locked: the
// form then says so. The password a link names is used, and saved with Save.
func TestGTKLinkKeepsWhatIsSaved(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name, host, password string
		locked, connect      bool
	}{
		{name: "save"},
		{name: "connect", connect: true},
		{name: "other case, save", host: "LOCALHOST"},
		{name: "with a password, save", password: "link"},
		{name: "with a password, connect", password: "link", connect: true},
		{name: "locked, save", locked: true},
		{name: "locked, connect", locked: true, connect: true},
	} {
		c, m := newPasswordTestController(t)
		b := editB
		if tt.host != "" {
			b.Host, b.Name = "localhost", "b@localhost:2"
		} else {
			tt.host = b.Host
		}
		saved, _ := c.saveWhole(t, m, b, editA)
		if tt.locked {
			m.lock(false)
		}
		x := &managerFixture{c: c, m: m}
		x.openRequest(ui.ConnectRequest{Host: tt.host, Port: b.Port, Username: "b", Password: tt.password})

		password, notice, channels := "saved", "", "1 saved"
		if tt.password != "" {
			password = tt.password
		}
		if tt.locked {
			password, notice, channels = "", "Keyring Locked", ""
		}
		eventually(t, tt.name+": the form filled", func() (ok bool) {
			onMain(func() {
				ok = x.f.password.Text() == password && x.f.password.Title() == "Server Password" && x.f.channels.Subtitle() == channels
			})
			return ok && x.notice() == notice
		})
		onMain(func() {
			if got := x.f.identityID(); got != saved.entry.IdentityID {
				t.Errorf("%s: another certificate is selected", tt.name)
			}
			if got := string(x.f.avatarRow.Data()); got != saved.avatar {
				t.Errorf("%s: the avatar is %q", tt.name, got)
			}
			if got := x.f.label.Text(); got != "Bee" {
				t.Errorf("%s: the label is %q", tt.name, got)
			}
		})
		if n := m.lookupCount(); n != 1 {
			t.Errorf("%s: looked up %d times, want once", tt.name, n)
		}

		want := saved
		if tt.connect {
			x.click(connectButton)
			c.mu.Lock()
			p := c.lastDial
			c.mu.Unlock()
			if p == nil || p.identity == nil || p.identity.Meta.ID != saved.entry.IdentityID || p.password != password || string(p.texture) != saved.avatar || p.rememberPassword {
				t.Errorf("%s: connects with %+v", tt.name, p)
			}
		} else {
			if tt.password != "" {
				want.password = tt.password
			}
			x.click(saveButton)
			eventually(t, tt.name+": the dialog closed", func() (ok bool) { onMain(func() { ok = x.f.ctx.Err() != nil }); return ok })
		}
		settle(t)
		if got := c.savedAccount(m, b); got != want {
			t.Errorf("%s: saved is\n%+v\nwant\n%+v", tt.name, got, want)
		}
		if s := c.settings.Servers(); len(s) != 2 || s[0] != editA {
			t.Errorf("%s: saved connections %+v", tt.name, s)
		}
		if n := m.askedCount(); n != 0 {
			t.Errorf("%s: asked to unlock %d times more", tt.name, n)
		}
	}
}

// settle lets what storing started come to its end.
func settle(t *testing.T) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	onMain(func() {})
}

// A password typed while the keyring stays locked is saved once it is
// unlocked; until then nothing changes, and the dialog says why.
func TestGTKLinkTypedPasswordWithLockedKeyring(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	saved, _ := c.saveWhole(t, m, editB)
	m.lock(false)
	x := &managerFixture{c: c, m: m}
	x.openRequest(ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: "b"})
	eventually(t, "the refusal", func() bool { return x.notice() != "" })
	onMain(func() {
		x.f.password.SetText("typed")
		x.f.label.SetText("Bea")
	})
	x.click(saveButton)
	x.dialogSays(t, passwordProblem(errRefused, false))
	if got := c.savedAccount(m, editB); got != saved {
		t.Errorf("saved is\n%+v\nwant\n%+v", got, saved)
	}
	m.lock(true)
	x.click(saveButton)
	want := saved
	want.password, want.entry.Label = "typed", "Bea"
	eventually(t, "the typed password saved", func() bool { return c.savedAccount(m, editB) == want })
}

// A link names an account: without a username the one with the default
// username, or else the only one saved for the server, and the dialog then
// says so. A link with a username never opens another account.
func TestGTKLinkFindsItsAccount(t *testing.T) {
	needGTK(t)
	at := func(host string, port int, user string) settings.ServerEntry {
		return settings.ServerEntry{Name: savedName(user, host, port), Host: host, Port: port, Username: user}
	}
	anna, ben, murmel := at("one.localhost", 64738, "anna"), at("one.localhost", 64738, "ben"), at("one.localhost", 64738, "Murmel")
	other := at("one.localhost", 64739, "ben")
	const note = "The link names no username, so your saved connection is used."
	all := []settings.ServerEntry{anna, other, ben, murmel}
	for _, tt := range []struct {
		name, link, def string
		saved           []settings.ServerEntry
		want            string // the saved connection, "" for a new one
		user, note      string
	}{
		{"no username, no default", "mumble://one.localhost", "", all, murmel.Name, "Murmel", ""},
		{"no username, a default", "mumble://one.localhost", "ben", all, ben.Name, "ben", ""},
		{"no username, nobody's default", "mumble://one.localhost", "carl", all, "", "carl", ""},
		{"no username, one saved under another", "mumble://one.localhost", "", []settings.ServerEntry{other, anna}, anna.Name, "anna", note},
		{"no username, other case, one saved under another", "mumble://ONE.localhost", "carl", []settings.ServerEntry{anna}, anna.Name, "anna", note},
		{"no username, one saved for another port", "mumble://one.localhost:64739", "carl", all, other.Name, "ben", note},
		{"no username, one saved under the default", "mumble://one.localhost", "anna", []settings.ServerEntry{anna}, anna.Name, "anna", ""},
		{"no username, only another server saved", "mumble://two.localhost", "", all, "", "Murmel", ""},
		{"a username", "mumble://anna@one.localhost", "ben", all, anna.Name, "anna", ""},
		{"a username, one saved under another", "mumble://carl@one.localhost", "", []settings.ServerEntry{anna}, "", "carl", ""},
		{"a username in other case", "mumble://Anna@one.localhost", "ben", all, "", "Anna", ""},
		{"another port", "mumble://ben@one.localhost:64739", "", all, other.Name, "ben", ""},
	} {
		c, _ := newPasswordTestController(t)
		c.settings.SetServers(tt.saved)
		c.settings.SetDefaultUsername(tt.def)
		req, ok := ui.ParseConnectURL(tt.link)
		if !ok {
			t.Fatal(tt.link)
		}
		onMain(func() {
			_, m := c.newRequestManager(req)
			f := m.form
			if f.editing.Name != tt.want || f.hasEditing != (tt.want != "") || f.username() != tt.user {
				t.Errorf("%s: opens %q as %q, want %q as %q", tt.name, f.editing.Name, f.username(), tt.want, tt.user)
			}
			if f.linkNote.Visible() != (tt.note != "") || f.linkNote.Text() != tt.note {
				t.Errorf("%s: says %q", tt.name, f.linkNote.Text())
			}
			title := "Open Link"
			if tt.want != "" {
				title = tt.want
			}
			if got := m.formHead.Title(); got != title {
				t.Errorf("%s: titled %q, want %q", tt.name, got, title)
			}
		})
	}
}

// The connection a link without a username opened comes with all that is
// saved for it, but the password the link brought is used. Screen readers
// hear at the username where it is from, and what the server calls it.
func TestGTKLinkUsesTheOnlySavedConnection(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKLinkUsesTheOnlySavedConnection") {
		return
	}
	for _, tt := range []struct{ link, password string }{{"mumble://b.localhost:2/VIP", "saved"}, {"mumble://:link@b.localhost:2/VIP", "link"}} {
		c, m := newPasswordTestController(t)
		b := editB
		b.Host, b.Port, b.Name, b.RegisteredName = "b.localhost", 2, savedName("b", "b.localhost", 2), "Alex"
		saved, _ := c.saveWhole(t, m, b, editA)
		req, ok := ui.ParseConnectURL(tt.link)
		if !ok {
			t.Fatal(tt.link)
		}
		x := &managerFixture{c: c, m: m}
		onMain(func() {
			x.dialog, x.mgr = c.newRequestManager(req)
			x.f, x.s = x.mgr.form, x.mgr.list
			x.dialog.Present(c.win)
		})
		eventually(t, tt.link+": the form filled", func() (ok bool) {
			onMain(func() { ok = x.f.password.Text() == tt.password && x.f.channels.Subtitle() == "1 saved" })
			return ok
		})
		root := atspitest.Root(t)
		describes := func(name, want string) {
			t.Helper()
			var got []string
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				got = nil
				for _, n := range root.Find("", "Username") {
					if n.Showing() {
						got = append(got, n.Description())
					}
				}
				if slices.Contains(got, want) {
					return
				}
			}
			t.Errorf("%s: the username is described as %q, want %q", name, got, want)
		}
		const note, name = "The link names no username, so your saved connection is used.", "On this server, you are registered as Alex."
		describes("opened", note+" "+name)
		onMain(func() {
			if got := x.f.identityID(); got != saved.entry.IdentityID {
				t.Error("another certificate is selected")
			}
			if got := x.mgr.formHead.Subtitle(); got != "Saved Connection" {
				t.Errorf("subtitle %q", got)
			}
			x.f.user.SetText("Alex")
		})
		describes("as registered", note)
		onMain(func() { x.f.user.SetText("b") })
		// Another connection opened in the same dialog is not the link's.
		onMain(func() { x.mgr.openSaved(saved.entry) })
		describes("opened from the list", name)
		onMain(func() {
			if x.f.linkNote.Visible() {
				t.Error("the note stays for a connection from the list")
			}
			x.f.setFromLink(true)
			x.mgr.openNew()
			if x.f.linkNote.Visible() {
				t.Error("the note stays for a new connection")
			}
			x.dialog.ForceClose()
		})
	}
}

// Editing a connection from the start page reads its passwords once.
func TestGTKEditFromTheStartPageReadsOnce(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	c.saveWhole(t, m, editB)
	var f *connectForm
	onMain(func() { f = c.editSaved(c.settings.Servers()[0]) })
	eventually(t, "the form filled", func() (ok bool) { onMain(func() { ok = f.password.Text() == "saved" }); return ok })
	settle(t)
	if n := m.lookupCount(); n != 1 {
		t.Errorf("looked up %d times", n)
	}
}

// refusedName is a session whose server refuses the name as registered to
// somebody else, for a connection that is saved whole.
type refusedName struct {
	*session
	m     *murmur
	store *memStore
	e     settings.ServerEntry
	saved savedAccount
	last  string
}

func newRefusedName(t *testing.T) *refusedName {
	t.Helper()
	r := &refusedName{session: newSession(t), m: startMurmur(t)}
	r.trust(t, r.m)
	r.store = r.ctrl.passwords.(connPasswords).Passwords.(*memStore)
	r.e = testerAt(r.m, "Demo")
	r.saved, r.last = r.ctrl.saveWhole(t, r.store, r.e)
	return r
}

// refuse makes the server refuse the next n logins.
func (r *refusedName) refuse(n int) {
	for range n {
		r.m.then(modeReject(MumbleProto.Reject_WrongUserPW))
	}
}

// change answers the prompt with "Change Name or Certificate…" and returns
// the Server Manager that opens.
func (r *refusedName) change(t *testing.T) *managerFixture {
	t.Helper()
	alert := shownPrompt(t, r.session, "Name Already Registered")
	pressPrompt(t, r.session, alert, "Change _Name or Certificate…")
	x := &managerFixture{c: r.ctrl, m: r.store}
	waitUntil(t, "the Server Manager", func() (ok bool) {
		onMain(func() {
			d := r.ctrl.win.(*ui.Window).VisibleDialog()
			if ok = d != nil && formTitle(d.Child()) != ""; ok {
				x.dialog = d
			}
		})
		return ok
	})
	return x
}

// press clicks the button labelled label in the open Server Manager.
func (x *managerFixture) press(t *testing.T, label string) {
	t.Helper()
	onMain(func() {
		if b := findButton(x.dialog.Child(), label); b != nil {
			b.Emit("clicked")
		} else {
			t.Errorf("no button %q", label)
		}
	})
}

// shownFields are the certificate and the password in the open Server
// Manager, and the notice that the saved password could not be read.
type shownFields struct{ certificate, password, notice string }

func (x *managerFixture) fields() (s shownFields) {
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		switch r := w.(type) {
		case *adw.ComboRow:
			s.certificate = r.SelectedItem().Cast().(*gtk.StringObject).String()
			return
		case *adw.PasswordEntryRow:
			s.password = r.Text()
			return
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	onMain(func() {
		walk(x.dialog.Child())
		if why := whyUnreadable(errRefused); hasLabel(x.dialog.Child(), why.title) {
			s.notice = why.title
		}
	})
	return s
}

// connectOnly connects to the saved account without saving, as a new
// connection with the certificate used last and a password and an avatar of
// its own.
func (r *refusedName) connectOnly(t *testing.T) {
	t.Helper()
	x := &managerFixture{c: r.ctrl, m: r.store}
	x.openRequest(ui.ConnectRequest{Host: "one.localhost", Username: "new"})
	onMain(func() {
		x.f.host.SetText(r.e.Host)
		x.f.port.SetValue(float64(r.e.Port))
		x.f.user.SetText(r.e.Username)
		x.f.selectIdentity(r.last)
		x.f.password.SetText("typed")
		x.f.avatarRow.SetData([]byte("chosen picture"))
		x.f.avatarChanged = true
		if got := x.mgr.plain.Label(); got != "Connect Only" || !x.f.conflict {
			t.Errorf("the button is %q, conflict %v", got, x.f.conflict)
		}
	})
	x.click(saveButton) // Connect Only stands in its place
}

func (r *refusedName) holds(t *testing.T, when string, want savedAccount) {
	t.Helper()
	settle(t)
	if got := r.ctrl.savedAccount(r.store, r.e); got != want {
		t.Errorf("%s: saved is\n%+v\nwant\n%+v", when, got, want)
	}
	if n := len(r.st.Servers()); n != 1 {
		t.Errorf("%s: %d saved connections", when, n)
	}
}

// Changing a connection after the server refused its name starts with what
// that attempt used: chosen or typed values stay, the others are the saved
// ones. What is saved changes only with a button that saves.
func TestGTKChangeAfterRefusedName(t *testing.T) {
	needGTK(t)
	list := func(t *testing.T, r *refusedName) {
		onMain(func() { r.ctrl.connectSaved(r.st.Servers()[0]) })
	}
	edited := func(password string) func(*testing.T, *refusedName) {
		return func(t *testing.T, r *refusedName) {
			x := &managerFixture{c: r.ctrl, m: r.store}
			x.openRequest(ui.ConnectRequest{})
			x.choose(t, r.e)
			eventually(t, "the saved password", func() (ok bool) { onMain(func() { ok = x.f.password.Text() == "saved" }); return ok })
			onMain(func() { x.f.password.SetText(password) })
			x.click(connectButton)
		}
	}
	only := func(t *testing.T, r *refusedName) { r.connectOnly(t) }
	for _, tt := range []struct {
		name    string
		locked  bool
		refuse  int // with a password and a certificate Murmel tries again without the password
		connect func(*testing.T, *refusedName)
		shows   shownFields
		button  string
		sent    string // the password the server gets then, "-" for no connection
		want    func(r *refusedName, s *savedAccount)
	}{
		{"as saved, Save", false, 2, list, shownFields{"saved", "saved", ""}, "Save", "-", nil},
		{"as saved, Connect", false, 2, list, shownFields{"saved", "saved", ""}, "Connect", "saved", nil},
		{"locked, Save", true, 1, list, shownFields{"saved", "", "Keyring Locked"}, "Save", "-", nil},
		{"locked, Connect", true, 1, list, shownFields{"saved", "", "Keyring Locked"}, "Connect", "", nil},
		{"typed password, Connect", false, 2, edited("typed"), shownFields{"saved", "typed", ""}, "Connect", "typed",
			func(_ *refusedName, s *savedAccount) { s.password = "typed" }},
		{"emptied password, Save", false, 1, edited(""), shownFields{"saved", "", ""}, "Save", "-",
			func(_ *refusedName, s *savedAccount) { s.password = "" }},
		{"not saved, Connect Only", false, 2, only, shownFields{"last", "typed", ""}, "Connect Only", "typed", nil},
		{"not saved, Save and Connect", false, 2, only, shownFields{"last", "typed", ""}, "Save and Connect", "typed",
			func(r *refusedName, s *savedAccount) {
				s.password, s.avatar, s.entry.IdentityID = "typed", "chosen picture", r.last
			}},
	} {
		r := newRefusedName(t)
		if tt.locked {
			r.store.lock(false)
		}
		r.refuse(tt.refuse)
		tt.connect(t, r)
		for range tt.refuse {
			r.m.next(t)
		}
		x := r.change(t)
		waitUntil(t, tt.name+": the form filled", func() bool { return x.fields() == tt.shows })
		r.holds(t, tt.name+", before", r.saved)

		x.press(t, tt.button)
		if tt.sent != "-" {
			conn := r.m.next(t)
			conn.waitSynced(t)
			r.waitConnected(t)
			if got := conn.sentPassword(); got != tt.sent {
				t.Errorf("%s: the server got %q", tt.name, got)
			}
			certificate, avatar := r.saved.entry.IdentityID, r.saved.avatar
			if tt.shows.certificate == "last" {
				certificate, avatar = r.last, "chosen picture"
			}
			r.ctrl.mu.Lock()
			p := r.ctrl.lastDial
			r.ctrl.mu.Unlock()
			if p.identity == nil || p.identity.Meta.ID != certificate || string(p.texture) != avatar {
				t.Errorf("%s: connected with %+v and the avatar %q", tt.name, p.identity, p.texture)
			}
		}
		want := r.saved
		if tt.want != nil {
			tt.want(r, &want)
		}
		r.holds(t, tt.name+", after", want)
	}
}

// Connected without saving, remembering the password the server asks for
// saves that password only.
func TestGTKRememberedPasswordKeepsTheCertificate(t *testing.T) {
	needGTK(t)
	r := newRefusedName(t)
	r.m.then(modeReject(MumbleProto.Reject_WrongServerPW))
	r.connectOnly(t)
	r.m.next(t)
	alert := shownPrompt(t, r.session, "Wrong Password")
	typePassword(alert, "right")
	pressPrompt(t, r.session, alert, "C_onnect")
	r.m.next(t).waitSynced(t)
	waitUntil(t, "the password remembered", func() bool { pw, _ := r.store.stored(accountOf(r.e)); return pw == "right" })
	want := r.saved
	want.password = "right"
	r.holds(t, "after", want)
}
