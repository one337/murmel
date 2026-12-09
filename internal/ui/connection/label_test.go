package connection

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/secrets"
)

// labelEntry is a saved connection with a label on a port nobody listens
// on: connecting to it fails at once.
var labelEntry = settings.ServerEntry{Name: "a@127.0.0.1:1", Host: "127.0.0.1", Port: 1, Username: "a", Label: "Radio Club"}

// A row shows the label, or without one the host, over username@address
// (the port only when it is not the default).
func TestRowTitles(t *testing.T) {
	for _, c := range []struct {
		e               settings.ServerEntry
		title, subtitle string
	}{
		{settings.ServerEntry{Name: "alice@talk.example.com", Host: "talk.example.com", Port: 64738, Username: "alice", Label: "Radio Club"},
			"Radio Club", "alice@talk.example.com"},
		{settings.ServerEntry{Name: "alice@talk.example.com:64740", Host: "talk.example.com", Port: 64740, Username: "alice", Label: "Radio Club"},
			"Radio Club", "alice@talk.example.com:64740"},
		{settings.ServerEntry{Name: "alice@talk.example.com", Host: "talk.example.com", Port: 64738, Username: "alice"},
			"talk.example.com", "alice@talk.example.com"},
		{settings.ServerEntry{Name: "alice@127.0.0.1:55277", Host: "127.0.0.1", Port: 55277, Username: "alice"},
			"127.0.0.1", "alice@127.0.0.1:55277"},
		{settings.ServerEntry{Name: "talk.example.com", Host: "talk.example.com", Port: 64738},
			"talk.example.com", ""},
		{settings.ServerEntry{Name: "talk.example.com:64740", Host: "talk.example.com", Port: 64740},
			"talk.example.com", "talk.example.com:64740"},
	} {
		title, subtitle := rowTitles(c.e)
		if title != c.title || subtitle != c.subtitle {
			t.Errorf("%+v: %q / %q, want %q / %q", c.e, title, subtitle, c.title, c.subtitle)
		}
	}
}

// The saved list shows a connection's label; choosing the row puts the
// label into the form, and connecting saves the label as typed.
func TestGTKLabelIsShownFilledAndSaved(t *testing.T) {
	needGTK(t)
	c, _ := newPasswordTestController(t)
	c.settings.SetServers([]settings.ServerEntry{labelEntry})
	var f *connectForm
	var saved *savedList
	var connect gtk.Widgetter
	onMain(func() {
		dialog, form, list := c.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(c.win)
		f, saved, connect = form, list, dialog.DefaultWidget()
		if title := saved.rows[0].row.Title(); title != "Radio Club" {
			t.Errorf("row title %q, want the label", title)
		}
		saved.rows[0].row.Activate()
	})
	eventually(t, "the label in the form", func() bool {
		var text string
		onMain(func() { text = f.label.Text() })
		return text == "Radio Club"
	})
	onMain(func() {
		f.label.SetText("  Radio Club West ")
		connect.(*gtk.Button).Emit("clicked") // the Connect button
	})
	eventually(t, "the new label saved", func() bool {
		s := c.settings.Servers()
		return len(s) == 1 && s[0].Label == "Radio Club West"
	})
}

// Remembering the password of an accepted connection keeps the label of
// the saved entry.
func TestRememberAcceptedKeepsTheLabel(t *testing.T) {
	m := &memStore{}
	c := &Controller{settings: settings.NewMemory(), passwords: m}
	c.settings.SetServers([]settings.ServerEntry{labelEntry})
	c.rememberAccepted(&dialParams{addr: "127.0.0.1:1", username: "a", password: "pw"})
	eventually(t, "password stored", func() bool {
		pw, _ := m.stored(secrets.Key{Host: "127.0.0.1", Port: 1, Username: "a"})
		return pw == "pw"
	})
	if s := c.settings.Servers(); len(s) != 1 || s[0].Label != "Radio Club" {
		t.Errorf("saved %+v, want the label kept", s)
	}
}
