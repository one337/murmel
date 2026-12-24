package connection

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

func TestRegisteredName(t *testing.T) {
	list := []settings.ServerEntry{
		{Host: "one.example", Port: 1, Username: "a", IdentityID: "id-1"},
		{Host: "one.example", Port: 1, Username: "b", IdentityID: "id-1", RegisteredName: "Alex"},
		{Host: "one.example", Port: 1, Username: "c", RegisteredName: "Nobody"},
	}
	for _, tt := range []struct {
		id   serverIdentity
		want string
	}{
		{serverIdentity{"one.example", 1, "id-1"}, "Alex"},
		{serverIdentity{"ONE.example", 1, "id-1"}, "Alex"},
		{serverIdentity{"one.example", 2, "id-1"}, ""},
		{serverIdentity{"two.example", 1, "id-1"}, ""},
		{serverIdentity{"one.example", 1, "id-2"}, ""},
		{serverIdentity{"one.example", 1, ""}, ""},
	} {
		if got := registeredName(list, tt.id); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.id, got, tt.want)
		}
	}
}

// Saving an entry keeps the name known for its server and certificate, and
// drops that of another certificate or server, however it is saved.
func TestSavingKeepsTheRegisteredName(t *testing.T) {
	old := settings.ServerEntry{Host: "one.example", Port: 1, Username: "a", IdentityID: "id-1", RegisteredName: "Alex"}
	for _, tt := range []struct {
		name   string
		change func(e *settings.ServerEntry)
		want   string
	}{
		{"label", func(e *settings.ServerEntry) { e.Label = "Club" }, "Alex"},
		{"username", func(e *settings.ServerEntry) { e.Username = "b" }, "Alex"},
		{"certificate", func(e *settings.ServerEntry) { e.IdentityID = "id-2" }, ""},
		{"no certificate", func(e *settings.ServerEntry) { e.IdentityID = "" }, ""},
		{"address", func(e *settings.ServerEntry) { e.Host = "two.example" }, ""},
		{"port", func(e *settings.ServerEntry) { e.Port = 2 }, ""},
	} {
		e := old
		e.RegisteredName = "" // the form does not know it
		tt.change(&e)
		out, ok := (&edit{old: accountOf(old), hasOld: true, e: e}).apply([]settings.ServerEntry{old})
		if !ok || out[0].RegisteredName != tt.want {
			t.Errorf("%s, edited: %+v %t, want the name %q", tt.name, out, ok, tt.want)
		}
		out = upsertServer([]settings.ServerEntry{old}, e)
		if got := out[len(out)-1].RegisteredName; got != tt.want {
			t.Errorf("%s, connected: %q, want %q", tt.name, got, tt.want)
		}
		if accountOf(e) != accountOf(old) {
			if out, ok = (&edit{e: e}).apply([]settings.ServerEntry{old}); !ok || out[1].RegisteredName != tt.want {
				t.Errorf("%s, added: %+v %t, want the name %q", tt.name, out, ok, tt.want)
			}
		}
	}
}

// Each connection renews the name the server uses for the certificate, for
// every saved connection there with it. A line tells it where the username
// is another one, once, not after an automatic reconnect.
func TestGTKRegisteredNameIsRemembered(t *testing.T) {
	needGTK(t)
	s, m := newSession(t), startMurmur(t)
	s.fast()
	s.trust(t, m)
	id, err := s.mgr.Generate("Tester", "")
	if err != nil {
		t.Fatal(err)
	}
	one := testerAt(m, "One")
	one.IdentityID = id.Meta.ID
	two, other := one, one
	two.Username, other.Username, other.IdentityID = "Second", "Third", "another"
	s.st.SetServers([]settings.ServerEntry{one, two, other})
	names := func() (out []string) {
		onMain(func() {
			for _, e := range s.st.Servers() {
				out = append(out, e.RegisteredName)
			}
		})
		return out
	}
	told := make(chan bus.RegisteredNameUsed, 9)
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.RegisteredNameUsed) { told <- ev }))
	connect := func(mode connMode, username string, with bool) *murmurConn {
		m.then(mode)
		p := &dialParams{addr: m.addr(), username: username}
		if with {
			p.identity = id
		}
		onMain(func() { s.ctrl.startDial(p) })
		c := m.next(t)
		c.waitSynced(t)
		s.waitConnected(t)
		return c
	}
	stays := func(want ...string) {
		t.Helper()
		waitUntil(t, "the names", func() bool { return slices.Equal(names(), want) })
		time.Sleep(50 * time.Millisecond) // a further change or line would come
		if got := names(); !slices.Equal(got, want) {
			t.Errorf("names %q, want %q", got, want)
		}
	}
	lines := func(want ...bus.RegisteredNameUsed) {
		t.Helper()
		var got []bus.RegisteredNameUsed
		for len(told) > 0 {
			got = append(got, <-told)
		}
		if !slices.Equal(got, want) {
			t.Errorf("told %+v, want %+v", got, want)
		}
	}

	c := connect(connMode{registered: "Alex"}, "Tester", true)
	stays("Alex", "Alex", "")
	lines(bus.RegisteredNameUsed{Name: "Alex", Username: "Tester"})

	m.then(connMode{registered: "Alexandra"})
	c.drop()
	m.next(t).waitSynced(t)
	s.waitConnected(t)
	stays("Alexandra", "Alexandra", "")
	lines()

	connect(connMode{registered: "Tester"}, "Tester", true)
	stays("Tester", "Tester", "")
	lines()

	// Without the certificate the server tells nothing about it.
	connect(connMode{registered: "Alex"}, "Tester", false)
	stays("Tester", "Tester", "")
	lines()

	connect(connMode{}, "Tester", true)
	stays("", "", "")
	lines()

	// A new certificate for a connection is not known on the server yet.
	connect(connMode{registered: "Alex"}, "Tester", true)
	stays("Alex", "Alex", "")
	lines(bus.RegisteredNameUsed{Name: "Alex", Username: "Tester"})
	next, err := s.mgr.Generate("New", "")
	if err != nil {
		t.Fatal(err)
	}
	var after []settings.ServerEntry
	onMain(func() {
		s.ctrl.useNewIdentity(&dialParams{addr: m.addr(), username: "Tester", identity: id}, next.Meta)
		after = s.st.Servers()
	})
	if after[0].IdentityID != next.Meta.ID || after[0].RegisteredName != "" || after[1].RegisteredName != "Alex" {
		t.Errorf("with the new certificate: %+v", after)
	}
	m.next(t).waitSynced(t)
	s.waitConnected(t)
}

// The form tells the name the server uses below the username, for the
// chosen certificate and as long as the username is another one.
func TestGTKRegisteredNameInTheForm(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	var ids []string
	for _, name := range []string{"Card", "Other"} {
		id, err := c.certs.Generate(name, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id.Meta.ID)
	}
	b := editB
	b.IdentityID, b.RegisteredName = ids[0], "Alex"
	x := &managerFixture{c: c, m: m}
	onMain(func() {
		c.settings.SetServers([]settings.ServerEntry{editA, b})
		x.dialog, x.mgr = c.newManager(ui.ConnectRequest{})
		x.f, x.s = x.mgr.form, x.mgr.list
		x.dialog.Present(c.win)
	})
	note := func() (text string) {
		onMain(func() {
			if x.f.nameNote.IsVisible() {
				text = x.f.nameNote.Text()
			}
			if has := gtk.TestAccessibleHasProperty(x.f.user.Delegate(), gtk.AccessiblePropertyDescription); has != (text != "") {
				t.Errorf("the field has a description: %t, note %q", has, text)
			}
		})
		return text
	}
	const want = "On this server, you are registered as Alex."
	step := func(name, want string, do func()) {
		t.Helper()
		onMain(do)
		if got := note(); got != want {
			t.Errorf("%s: note %q, want %q", name, got, want)
		}
	}
	certificate := func(id string) uint {
		return uint(slices.IndexFunc(x.f.idList, func(m certs.IdentityMeta) bool { return m.ID == id }) + 1)
	}
	x.choose(t, b)
	step("opened", want, func() {})
	step("the same name", "", func() { x.f.user.SetText("Alex") })
	step("another name", want, func() { x.f.user.SetText("Simon") })
	step("another certificate", "", func() { x.f.identityRow.SetSelected(certificate(ids[1])) })
	step("no certificate", "", func() { x.f.identityRow.SetSelected(0) })
	step("the certificate again", want, func() { x.f.identityRow.SetSelected(certificate(ids[0])) })
	step("another address", "", func() { x.f.host.SetText("192.0.2.1") })
}
