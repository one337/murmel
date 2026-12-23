package connection

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui"
)

// While the saved connection's certificate cannot be read, the form says so
// and saving leaves it with the connection, however it was opened. Connect
// does not go on without it. The user can still choose none.
func TestGTKUnreadableCertificateStays(t *testing.T) {
	needGTK(t)
	const unread, note = "Couldn't read certificate", "This certificate could not be loaded."
	folder := func(c *Controller) string { return filepath.Join(c.certs.DataDir(), "identities") }
	// A file in the folder's place: unlike permissions, that also stops root.
	whole := func(t *testing.T, c *Controller, _ string) {
		if err := os.Rename(folder(c), folder(c)+".away"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(folder(c), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	one := func(t *testing.T, c *Controller, id string) {
		if err := os.WriteFile(filepath.Join(folder(c), id, "identity.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(x *managerFixture) {
		x.openRequest(ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: "b"})
	}
	edit := func(x *managerFixture) {
		x.openRequest(ui.ConnectRequest{})
		onMain(func() { x.mgr.openSaved(x.c.settings.Servers()[0]); x.mgr.push() })
	}
	for _, tt := range []struct {
		name   string
		spoil  func(*testing.T, *Controller, string)
		open   func(*managerFixture)
		button func(*managerFixture) *gtk.Button
		none   bool // the user chooses no certificate
	}{
		{"list unreadable, Edit, Save", whole, edit, saveButton, false},
		{"list unreadable, link, Save", whole, link, saveButton, false},
		{"list unreadable, Edit, Connect", whole, edit, connectButton, false},
		{"list unreadable, link, Connect", whole, link, connectButton, false},
		{"one unreadable, Edit, Save", one, edit, saveButton, false},
		{"one unreadable, link, Connect", one, link, connectButton, false},
		{"list unreadable, none chosen, Save", whole, edit, saveButton, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, m := newPasswordTestController(t)
			saved, _ := c.saveWhole(t, m, editB)
			tt.spoil(t, c, saved.entry.IdentityID)
			x := &managerFixture{c: c, m: m}
			tt.open(x)
			eventually(t, "the form filled", func() (ok bool) { onMain(func() { ok = x.f.password.Text() == "saved" }); return ok })
			if got := x.fields().certificate; got != unread {
				t.Errorf("the form shows the certificate %q", got)
			}
			onMain(func() {
				x.f.label.SetText("Bea")
				if tt.none {
					x.f.identityRow.SetSelected(0)
				}
			})
			before := c.settings.Servers()[0]
			var connects bool
			onMain(func() { connects = tt.button(x) == x.mgr.suggested })
			x.click(tt.button)
			settle(t)
			want := before
			if tt.none {
				want.IdentityID = ""
			}
			c.mu.Lock()
			if c.lastDial != nil {
				t.Errorf("connects with the certificate %+v", c.lastDial.identity)
			}
			c.mu.Unlock()
			if connects {
				onMain(func() {
					if got := x.f.account.Description(); got != i18n.Tr(note) {
						t.Errorf("the form says %q", got)
					}
				})
			} else {
				want.Label = "Bea"
			}
			if got := c.settings.Servers()[0]; got != want {
				t.Errorf("saved is\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

// The item for the unreadable certificate goes when the form shows another
// connection or a new one.
func TestGTKUnreadableCertificateOnlyWithItsConnection(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	saved, last := c.saveWhole(t, m, editB, editA)
	if err := os.WriteFile(filepath.Join(c.certs.DataDir(), "identities", saved.entry.IdentityID, "identity.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	x := &managerFixture{c: c, m: m}
	x.openRequest(ui.ConnectRequest{})
	servers := c.settings.Servers()
	added := newCertificate(t, c.certs, "added")
	onMain(func() {
		for _, step := range []struct {
			name     string
			do       func()
			selected string
			items    uint
		}{
			{"B", func() { x.mgr.openSaved(servers[1]) }, saved.entry.IdentityID, 3},
			{"A", func() { x.mgr.openSaved(servers[0]) }, "", 2},
			{"B again", func() { x.mgr.openSaved(servers[1]) }, saved.entry.IdentityID, 3},
			{"B twice", func() { x.mgr.openSaved(servers[1]) }, saved.entry.IdentityID, 3},
			{"new", x.mgr.openNew, "", 2},
			{"B, then a certificate added", func() {
				x.mgr.openSaved(servers[1])
				x.f.addIdentity(certs.IdentityMeta{ID: added, Name: "added"})
			}, added, 4},
			{"new with that one", x.mgr.openNew, added, 3},
			{"the last one", func() { x.f.selectIdentity(last) }, last, 3},
		} {
			step.do()
			if got, n := x.f.identityID(), x.f.identityStore.NItems(); got != step.selected || n != step.items || len(x.f.idList) != int(n)-1 {
				t.Errorf("%s: selected %q of %d items (%d known), want %q of %d", step.name, got, n, len(x.f.idList), step.selected, step.items)
			}
		}
	})
}

// A saved certificate that was deleted is none, as before; one that only
// the list misses can be used.
func TestGTKDeletedOrUnlistedCertificate(t *testing.T) {
	needGTK(t)
	for _, deleted := range []bool{true, false} {
		c, m := newPasswordTestController(t)
		saved, _ := c.saveWhole(t, m, editB)
		want := saved.entry.IdentityID
		folder := filepath.Join(c.certs.DataDir(), "identities", want)
		if deleted {
			want = ""
			if err := c.certs.Delete(saved.entry.IdentityID); err != nil {
				t.Fatal(err)
			}
		} else {
			// The list skips a link to a folder, loading follows it.
			moved := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(folder, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, folder); err != nil {
				t.Fatal(err)
			}
			if list, err := c.certs.List(); err != nil || slices.ContainsFunc(list, func(m certs.IdentityMeta) bool { return m.ID == want }) {
				t.Fatalf("the certificate is still listed: %+v, %v", list, err)
			}
		}
		x := &managerFixture{c: c, m: m}
		x.openRequest(ui.ConnectRequest{Host: editB.Host, Port: editB.Port, Username: "b"})
		onMain(func() {
			if got := x.f.identityID(); got != want || x.f.unread != "" {
				t.Errorf("deleted %v: selected %q, want %q; unread %q", deleted, got, want, x.f.unread)
			}
		})
	}
}

// Changing a failed connection stays with the certificate it was tried
// with, also when that cannot be read any more.
func TestGTKChangeKeepsUnreadableCertificate(t *testing.T) {
	needGTK(t)
	c, m := newPasswordTestController(t)
	_, last := c.saveWhole(t, m, editB)
	tried, err := c.certs.Load(last)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.certs.DataDir(), "identities", last, "identity.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	x := &managerFixture{c: c, m: m}
	onMain(func() {
		c.changeConnection(&dialParams{addr: "127.0.0.1:2", username: "b", identity: tried, unsaved: true})
		x.dialog = c.win.(*adw.Window).VisibleDialog()
	})
	if got := x.fields().certificate; got != "Couldn't read certificate" {
		t.Errorf("the form shows the certificate %q", got)
	}
}
