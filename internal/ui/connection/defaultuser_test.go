package connection

import (
	"testing"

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
