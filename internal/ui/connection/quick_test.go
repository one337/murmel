package connection

import (
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// quickSession is a session whose start page shows the quick connections.
func quickSession(t *testing.T, servers ...settings.ServerEntry) *session {
	t.Helper()
	s := newSession(t)
	s.fast()
	s.st.SetServers(servers)
	onMain(func() { s.ctrl.AttachQuickConnections(s.app.Window()) })
	return s
}

// quickTitles lists the rows the start page shows, in order, as
// "title | subtitle".
func (s *session) quickTitles() []string {
	var out []string
	onMain(func() {
		for _, r := range s.ctrl.quick.rows {
			out = append(out, r.row.Title()+" | "+r.row.Subtitle())
		}
	})
	return out
}

// serverManagerSuggested reports whether the start page's Server Manager…
// button is the suggested (blue) one.
func (s *session) serverManagerSuggested(t *testing.T) bool {
	t.Helper()
	var suggested, found bool
	onMain(func() {
		walkButtons(s.app.Window(), func(b *gtk.Button) {
			if b.Label() == "Server Manager…" {
				found, suggested = true, b.HasCSSClass("suggested-action")
			}
		})
	})
	if !found {
		t.Fatal("no Server Manager… button on the start page")
	}
	return suggested
}

func entries(n int) []settings.ServerEntry {
	var out []settings.ServerEntry
	for i := 1; i <= n; i++ {
		out = append(out, settings.ServerEntry{Name: "u@127.0.0.1:" + strconv.Itoa(i), Host: "127.0.0.1", Port: i, Username: "u"})
	}
	return out
}

// The start page lists as many saved connections as the setting says, the
// first ones of the Server Manager's list and with their labels; without
// any, Server Manager… is the suggested action. The list follows changes
// of the setting and of the saved connections.
func TestGTKQuickConnectionsFollowTheSetting(t *testing.T) {
	needGTK(t)
	servers := entries(5)
	servers[1].Label = "Second"
	s := quickSession(t, servers...)
	want := func(what string, titles ...string) {
		t.Helper()
		got := s.quickTitles()
		if !slicesEqual(got, titles) {
			t.Errorf("%s: start page lists %q, want %q", what, got, titles)
		}
		if suggested := s.serverManagerSuggested(t); suggested != (len(titles) == 0) {
			t.Errorf("%s: Server Manager… suggested %v with %d rows", what, suggested, len(titles))
		}
	}
	want("by default", "127.0.0.1 | u@127.0.0.1:1", "Second | u@127.0.0.1:2", "127.0.0.1 | u@127.0.0.1:3")
	onMain(func() { s.st.SetStartPageConnections(0) })
	want("None")
	onMain(func() { s.st.SetStartPageConnections(settings.StartPageAll) })
	want("All", "127.0.0.1 | u@127.0.0.1:1", "Second | u@127.0.0.1:2", "127.0.0.1 | u@127.0.0.1:3", "127.0.0.1 | u@127.0.0.1:4", "127.0.0.1 | u@127.0.0.1:5")
	onMain(func() { s.st.SetStartPageConnections(10) })
	want("10 of 5", "127.0.0.1 | u@127.0.0.1:1", "Second | u@127.0.0.1:2", "127.0.0.1 | u@127.0.0.1:3", "127.0.0.1 | u@127.0.0.1:4", "127.0.0.1 | u@127.0.0.1:5")
	onMain(func() {
		s.st.SetStartPageConnections(2)
		s.ctrl.setServers([]settings.ServerEntry{servers[4], servers[0]})
	})
	want("after a change of the list", "127.0.0.1 | u@127.0.0.1:5", "127.0.0.1 | u@127.0.0.1:1")
	onMain(func() { s.ctrl.setServers(nil) })
	want("without saved connections")
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A quick connection connects as saved, with the stored password, whether
// the row is activated (a click, Enter) or its Connect button pressed; the
// row is the only stop of the Tab key.
func TestGTKQuickConnectionConnects(t *testing.T) {
	needGTK(t)
	for _, how := range []string{"row", "button"} {
		t.Run(how, func(t *testing.T) {
			m := startMurmur(t)
			host, portStr, _ := net.SplitHostPort(m.addr())
			port, _ := strconv.Atoi(portStr)
			e := settings.ServerEntry{Name: savedName("Quick", host, port), Host: host, Port: port, Username: "Quick"}
			s := quickSession(t, e)
			s.trust(t, m)
			if err := s.ctrl.passwords.Save(accountOf(e), "quick-secret"); err != nil {
				t.Fatal(err)
			}
			onMain(func() {
				r := s.ctrl.quick.rows[0]
				var button *gtk.Button
				walkButtons(r.row, func(b *gtk.Button) {
					if b.Label() == "Connect" {
						button = b
					}
				})
				if button == nil || button.CanFocus() || !r.row.CanFocus() {
					t.Error("the row is not the only Tab stop")
					return
				}
				if how == "row" {
					s.ctrl.quick.list.Emit("row-activated", r.row)
				} else {
					button.Emit("clicked")
				}
			})
			c := m.next(t)
			c.waitSynced(t)
			c.mu.Lock()
			user, pw := c.username, c.password
			c.mu.Unlock()
			if user != "Quick" || pw != "quick-secret" {
				t.Errorf("connected as %q with %q, want the saved account and password", user, pw)
			}
		})
	}
}

// The menu of a quick connection opens with a right click, a long press
// and the Menu key; Edit… opens the Server Manager editing it.
func TestGTKQuickConnectionMenuEdits(t *testing.T) {
	needGTK(t)
	for _, how := range []string{"right click", "long press", "Menu key", "Shift+F10"} {
		t.Run(how, func(t *testing.T) {
			e := settings.ServerEntry{Name: "u@127.0.0.1:2", Host: "127.0.0.1", Port: 2, Username: "u", Label: "Edit me"}
			s := quickSession(t, entries(1)[0], e)
			var menu *gtk.PopoverMenu
			found := false
			onMain(func() {
				r := s.ctrl.quick.rows[1]
				switch how {
				case "right click":
					found = emitOnController(r.row, func(c gtk.EventControllerer) bool {
						g, ok := c.(*gtk.GestureClick)
						if ok && g.Button() == gdk.BUTTON_SECONDARY {
							g.Emit("pressed", 1, 10.0, 10.0)
						}
						return ok && g.Button() == gdk.BUTTON_SECONDARY
					})
				case "long press":
					found = emitOnController(r.row, func(c gtk.EventControllerer) bool {
						g, ok := c.(*gtk.GestureLongPress)
						if ok {
							g.Emit("pressed", 10.0, 10.0)
						}
						return ok
					})
				default:
					r.row.GrabFocus()
					key, mods := uint(gdk.KEY_Menu), gdk.ModifierType(0)
					if how == "Shift+F10" {
						key, mods = gdk.KEY_F10, gdk.ShiftMask
					}
					// As the list's key controller does (GTK offers no way
					// to send a real key event here).
					found = s.ctrl.quick.onKey(key, mods)
				}
				for child := r.row.FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
					if pm, ok := child.(*gtk.PopoverMenu); ok && pm.IsVisible() {
						menu = pm
					}
				}
			})
			if !found {
				t.Fatal("no controller for " + how)
			}
			if menu == nil {
				t.Fatal("no menu opened")
			}
			onMain(func() { menu.ActivateAction("quick.edit", nil) })
			eventually(t, "the Server Manager editing it", func() bool {
				found := false
				onMain(func() {
					if d := s.app.Window().VisibleDialog(); d != nil {
						found = hasLabel(d.Child(), "Editing “Edit me”")
					}
				})
				return found
			})
		})
	}
}

// emitOnController calls try on the controllers of w until it returns
// true, and reports whether one did.
func emitOnController(w gtk.Widgetter, try func(gtk.EventControllerer) bool) bool {
	list := gtk.BaseWidget(w).ObserveControllers()
	for i := uint(0); i < list.NItems(); i++ {
		if c, ok := list.Item(i).Cast().(gtk.EventControllerer); ok && try(c) {
			return true
		}
	}
	return false
}

// A quick connection whose certificate cannot be loaded opens the Server
// Manager on it, which says so, instead of connecting without it.
func TestGTKQuickConnectionWithAMissingCertificate(t *testing.T) {
	needGTK(t)
	e := settings.ServerEntry{Name: "u@127.0.0.1:1", Host: "127.0.0.1", Port: 1, Username: "u", IdentityID: "sha256:gone"}
	s := quickSession(t, e)
	onMain(func() { s.ctrl.quick.list.Emit("row-activated", s.ctrl.quick.rows[0].row) })
	eventually(t, "the Server Manager saying why", func() bool {
		found := false
		onMain(func() {
			if d := s.app.Window().VisibleDialog(); d != nil {
				found = hasLabel(d.Child(), "Editing “u@127.0.0.1:1”") && hasLabel(d.Child(), "This certificate could not be loaded.")
			}
		})
		return found
	})
}

// silentServers are UDP sockets that receive pings and never answer; they
// count the pings and remember from where they came.
type silentServers struct {
	mu      sync.Mutex
	conns   []net.PacketConn
	senders map[string]bool // ping sockets seen
	pings   int
}

func startSilent(t *testing.T, n int) *silentServers {
	t.Helper()
	s := &silentServers{senders: map[string]bool{}}
	for range n {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		s.conns = append(s.conns, c)
		go func() {
			buf := make([]byte, 1024)
			for {
				_, from, err := c.ReadFrom(buf)
				if err != nil {
					return
				}
				s.mu.Lock()
				s.pings++
				s.senders[from.String()] = true
				s.mu.Unlock()
			}
		}()
	}
	return s
}

func (s *silentServers) entries() []settings.ServerEntry {
	var out []settings.ServerEntry
	for i, c := range s.conns {
		port := c.LocalAddr().(*net.UDPAddr).Port
		out = append(out, settings.ServerEntry{Name: "s" + strconv.Itoa(i), Host: "127.0.0.1", Port: port, Username: "s"})
	}
	return out
}

func (s *silentServers) counts() (pings, senders int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pings, len(s.senders)
}

// The start page pings its servers only while it is shown, at most as
// many at once as the Server Manager does, and the two together keep to
// that limit; the pings end when a connection replaces the start page.
func TestGTKQuickConnectionsPingWhileShown(t *testing.T) {
	needGTK(t)
	silent := startSilent(t, savedPingLimit+2)
	m := startMurmur(t)
	s := quickSession(t, silent.entries()...)
	onMain(func() { s.st.SetStartPageConnections(settings.StartPageAll) })
	eventually(t, "pings from the start page", func() bool { p, _ := silent.counts(); return p > 0 })
	// The Server Manager pings the same servers: together no more than
	// the limit wait at once (each ping has its own socket).
	var d *adw.Dialog
	onMain(func() {
		dialog, _, _ := s.ctrl.newConnectDialog(ui.ConnectRequest{})
		dialog.Present(s.ctrl.win)
		d = dialog
	})
	time.Sleep(savedPingTimeout / 2)
	if _, senders := silent.counts(); senders > savedPingLimit {
		t.Errorf("%d pings at once, want at most %d", senders, savedPingLimit)
	}
	onMain(func() { d.Close() })

	c1 := s.connect(t, m)
	c1.waitSynced(t)
	s.waitConnected(t)
	// The start page and the Server Manager stay on screen while they fade
	// out; their pings end when they are gone.
	eventually(t, "the start page or the Server Manager stays", func() bool {
		var shown bool
		onMain(func() { shown = s.ctrl.quick.list.Mapped() || d.Mapped() })
		return !shown
	})
	time.Sleep(100 * time.Millisecond) // a ping sent just before may still arrive
	before, _ := silent.counts()
	time.Sleep(2 * savedPingInterval)
	if after, _ := silent.counts(); after != before {
		t.Errorf("%d pings after the start page went, want none", after-before)
	}
	onMain(func() { s.ctrl.setServers(silent.entries()) }) // a change while hidden
	time.Sleep(2 * savedPingInterval)
	if after, _ := silent.counts(); after != before {
		t.Errorf("%d pings while the start page is hidden, want none", after-before)
	}
}

// Rows the start page replaces (the list or the setting changed) are
// freed, also those whose menu was open.
func TestGTKQuickRowsAreFreed(t *testing.T) {
	needGTK(t)
	catchWarnings(t, "still has children left")
	s := quickSession(t, entries(3)...)
	var w leakWatch
	for i := range 10 {
		onMain(func() {
			for _, r := range s.ctrl.quick.rows {
				w.rows.add(r.row)
				watchStruct(&w, r)
			}
			s.ctrl.quick.menu(s.ctrl.quick.rows[0], gdk.NewRectangle(1, 1, 1, 1))
			s.ctrl.setServers(entries(3 + i%2))
		})
	}
	onMain(func() {
		for _, r := range s.ctrl.quick.rows {
			if r.row.Parent() == nil {
				t.Error("a shown row has no list")
			}
		}
	})
	w.check(t, "replaced quick connections")
}
