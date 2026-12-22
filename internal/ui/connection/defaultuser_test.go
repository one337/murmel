package connection

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/standardname"
)

// A new connection starts with the default username, also one from a link
// that names none; a link's own username and saved connections stay.
func TestGTKDefaultUsernameFillsNewConnections(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name, def string
		req       ui.ConnectRequest
		want      string
	}{
		{"new", "Alex", ui.ConnectRequest{}, "Alex"},
		{"new, no default", "", ui.ConnectRequest{}, "Murmel"},
		{"link without a username, no default", "", ui.ConnectRequest{Host: "one.localhost"}, "Murmel"},
		{"link without a username", "Alex", ui.ConnectRequest{Host: "one.localhost"}, "Alex"},
		{"link with a username", "Alex", ui.ConnectRequest{Host: "one.localhost", Username: "ben"}, "ben"},
	} {
		c, _ := newPasswordTestController(t)
		c.settings.SetServers([]settings.ServerEntry{editA, editB})
		c.settings.SetDefaultUsername(tt.def)
		onMain(func() {
			_, m := c.newManager(tt.req)
			f := m.form
			if got := f.user.Text(); got != tt.want {
				t.Errorf("%s: username %q, want %q", tt.name, got, tt.want)
			}
			m.openSaved(editB)
			if got := f.user.Text(); got != editB.Username {
				t.Errorf("%s: editing shows username %q, want %q", tt.name, got, editB.Username)
			}
			m.openNew()
			if got, want := f.user.Text(), standardname.Or(tt.def); got != want {
				t.Errorf("%s: a new one after editing has username %q, want %q", tt.name, got, want)
			}
		})
		if s := c.settings.Servers(); len(s) != 2 || s[0] != editA || s[1] != editB {
			t.Errorf("%s: saved connections changed: %+v", tt.name, s)
		}
	}
}

// A link without a username finds the connection saved with the default
// one.
func TestGTKLinkFindsTheDefaultUsernamesConnection(t *testing.T) {
	needGTK(t)
	c, _ := newPasswordTestController(t)
	c.settings.SetServers([]settings.ServerEntry{editA, editB})
	c.settings.SetDefaultUsername(editB.Username)
	onMain(func() {
		_, f, _ := c.newConnectDialog(ui.ConnectRequest{Host: editB.Host, Port: editB.Port})
		if !f.hasEditing || f.editing != editB {
			t.Errorf("edits %+v (%v), want the saved connection", f.editing, f.hasEditing)
		}
	})
}

// A new certificate starts with the username of the form as its name, but
// not with the one Murmel fills in.
func TestGTKCertificateNameIsTheUsersOwn(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct{ def, typed, want string }{
		{"", "", ""},
		{"", " ben ", "ben"},
		{"", "Murmel", ""},
		{"Alex", "", "Alex"},
	} {
		c, _ := newPasswordTestController(t)
		c.settings.SetServers(nil) // opens the form
		c.settings.SetDefaultUsername(tt.def)
		x := &managerFixture{c: c}
		onMain(func() {
			x.dialog, x.mgr = c.newManager(ui.ConnectRequest{})
			x.f = x.mgr.form
			x.dialog.Present(c.win)
			if tt.typed != "" {
				x.f.user.SetText(tt.typed)
			}
		})
		var create *gtk.Button
		eventually(t, "the button for a new certificate", func() bool {
			onMain(func() { create = buttonWithTooltip(x.f.identityRow, "Create a new certificate") })
			return create != nil
		})
		var name *adw.EntryRow
		onMain(func() { create.Activate() })
		eventually(t, "the dialog for a new certificate", func() bool {
			onMain(func() {
				if d := c.win.(*adw.Window).VisibleDialog(); d != nil && d.Title() == "New Certificate" {
					name = entryRowTitled(d, "Name")
				}
			})
			return name != nil
		})
		onMain(func() {
			if got := name.Text(); got != tt.want {
				t.Errorf("%+v: the certificate's name starts as %q", tt, got)
			}
			if got := buttonLabelled(c.win.(*adw.Window).VisibleDialog(), "Create").Sensitive(); got != (tt.want != "") {
				t.Errorf("%+v: Create can be pressed: %v", tt, got)
			}
		})
	}
}

// entryRowTitled is the first entry row below w with this title.
func entryRowTitled(w gtk.Widgetter, title string) *adw.EntryRow {
	if r, ok := w.(*adw.EntryRow); ok && r.Title() == title {
		return r
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r := entryRowTitled(c, title); r != nil {
			return r
		}
	}
	return nil
}
