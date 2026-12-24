package admin

import (
	"crypto/sha1" //nolint:gosec // the protocol's hash
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// at is a connection to a server with Lobby (5) and what else is given.
func at(address, name string, conn uint64, channels ...bus.ChannelInfo) bus.Connected {
	return bus.Connected{Conn: conn, Server: bus.Server{Address: address, Name: name}, SelfSession: 1, ChannelListeners: true,
		Channels: append([]bus.ChannelInfo{{ID: 0, Name: "Root", Serial: conn * 100}}, channels...)}
}

func lobby(serial uint64) bus.ChannelInfo {
	return bus.ChannelInfo{ID: 5, Name: "Lobby", Serial: serial}
}

const (
	offlineText   = "Not connected. Saving works again once the connection is back."
	goneText      = "This channel no longer exists on the server. Copy what you want to keep."
	elsewhereText = "You are now connected to another server. This channel belongs to “Home”."
)

// tiedEditor is a conflictEditor opened at the server Home on the channel
// info.
func tiedEditor(t *testing.T, info bus.ChannelInfo) *conflictEditor {
	t.Helper()
	win := testWindow(t)
	c := &conflictEditor{b: bus.New(nil), server: openedACL}
	t.Cleanup(c.b.Close)
	c.b.Emit(at("home:1", "Home", 1, info))
	waitFor(t, "the connection", func() bool { return c.b.State().Conn == 1 })
	t.Cleanup(bus.Subscribe(c.b, func(ev bus.ACLSaveRequested) { c.mu.Lock(); c.saves = append(c.saves, ev); c.mu.Unlock() }))
	t.Cleanup(bus.Subscribe(c.b, func(ev bus.ChannelEditRequested) { c.mu.Lock(); c.edits = append(c.edits, ev); c.mu.Unlock() }))
	t.Cleanup(bus.Subscribe(c.b, func(ev bus.ACLRequested) {
		c.mu.Lock()
		c.asked++
		hold, now := c.hold, c.server
		c.mu.Unlock()
		if !hold {
			c.b.Emit(now)
		}
	}))
	onMain(func() {
		c.e, c.d = newChannelEditor(c.b, info, "")
		c.d.Present(win)
	})
	waitFor(t, "the ACL to load", func() bool { return c.e.work != nil })
	t.Cleanup(func() {
		onMain(func() {
			for d := win.VisibleDialog(); d != nil; d = win.VisibleDialog() {
				d.ForceClose()
			}
		})
	})
	return c
}

// banner is what c's banner says ("": it is not there).
func (c *conflictEditor) banner() (text string, canSave bool) {
	onMain(func() {
		if b := c.e.tie.banner; b.Visible() != b.Revealed() {
			text = "half shown" // screen readers read what is visible
		} else if b.Visible() {
			text = b.Title()
		}
		canSave = c.e.saveBtn.Sensitive()
	})
	return text, canSave
}

func (c *conflictEditor) emit(events ...bus.Event) {
	for _, ev := range events {
		c.b.Emit(ev)
	}
	delivered(c.b)
}

// delivered waits until everything emitted on b so far was handled.
func delivered(b *bus.Bus) {
	done := make(chan struct{})
	stop := bus.Subscribe(b, func(bus.ChatImagesNotSaved) { close(done) })
	defer stop()
	b.Emit(bus.ChatImagesNotSaved{})
	<-done
	onMain(func() {})
}

// The channel dialog stays open with its input whatever happens to the
// connection; it says why it cannot save, and saves again only to the same
// channel of the same server.
func TestGTKChannelDialogAndItsServer(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name   string
		events []bus.Event
		banner string
		serial uint64 // saving names this channel; 0: it cannot be saved
	}{
		{"nothing", nil, "", 101},
		{"another channel removed", []bus.Event{bus.ChannelRemoved{ID: 6}}, "", 101},
		{"offline", []bus.Event{bus.Disconnected{}}, offlineText, 0},
		{"back again", []bus.Event{bus.Disconnected{}, at("home:1", "Home", 2, lobby(201))}, "", 201},
		{"another server", []bus.Event{bus.Disconnected{}, at("other:1", "Other", 2, lobby(201))}, elsewhereText, 0},
		{"another server and back", []bus.Event{
			bus.Disconnected{}, at("other:1", "Other", 2, lobby(201)), bus.Disconnected{}, at("home:1", "Home", 3, lobby(301)),
		}, "", 301},
		{"the channel removed", []bus.Event{bus.ChannelRemoved{ID: 5}}, goneText, 0},
		{"its number given again", []bus.Event{bus.ChannelRemoved{ID: 5}, bus.ChannelAdded{Channel: bus.ChannelInfo{ID: 5, Name: "New", Serial: 150}}}, goneText, 0},
		{"removed, then a new connection", []bus.Event{bus.ChannelRemoved{ID: 5}, bus.Disconnected{}, at("home:1", "Home", 2, lobby(201))}, goneText, 0},
		{"removed while away", []bus.Event{bus.Disconnected{}, at("home:1", "Home", 2)}, goneText, 0},
		{"replaced while away", []bus.Event{bus.Disconnected{}, at("home:1", "Home", 2, bus.ChannelInfo{ID: 5, Name: "New", Serial: 201})}, goneText, 0},
	} {
		c := tiedEditor(t, lobby(101))
		onMain(func() {
			c.e.name.SetText("Lobby 2")
			c.e.work.ownRules[0].Granted |= permListen
			c.e.work.dirty = true
		})
		c.emit(tc.events...)
		if text, canSave := c.banner(); text != tc.banner || canSave != (tc.serial != 0) {
			t.Errorf("%s: banner %q, Save %v; want %q, %v", tc.name, text, canSave, tc.banner, tc.serial != 0)
		}
		if !c.open() {
			t.Fatalf("%s: the dialog closed", tc.name)
		}
		onMain(func() { c.e.save() })
		saves, edits, _ := c.sent(t)
		if tc.serial == 0 {
			if len(saves)+len(edits) != 0 || !c.open() {
				t.Errorf("%s: sent %+v %+v, open %v", tc.name, saves, edits, c.open())
			}
			onMain(func() {
				if got := c.e.name.Text(); got != "Lobby 2" {
					t.Errorf("%s: the name is %q", tc.name, got)
				}
			})
			continue
		}
		if len(saves) != 1 || len(edits) != 1 || saves[0].ChannelSerial != tc.serial || edits[0].ChannelSerial != tc.serial {
			t.Errorf("%s: sent %+v %+v, want one of each to %d", tc.name, saves, edits, tc.serial)
		}
	}
}

// What somebody else changed meanwhile is not overwritten without a word:
// saving asks, for each value the user changed as well.
func TestGTKChannelChangedElsewhere(t *testing.T) {
	needGTK(t)
	const old, long = "old text", "a new text"
	sum := sha1.Sum([]byte(old))    //nolint:gosec // the protocol's hash
	other := sha1.Sum([]byte(long)) //nolint:gosec // the protocol's hash
	base := bus.ChannelInfo{ID: 5, Name: "Lobby", Serial: 101, Position: 1, MaxUsers: 3, Description: old}
	with := func(f func(ch *bus.ChannelInfo)) bus.ChannelInfo { ch := base; ch.Serial = 201; f(&ch); return ch }
	for _, tc := range []struct {
		name string
		now  bus.ChannelInfo
		mine func(e *channelEditor)
		asks bool
	}{
		{"nothing changed", with(func(*bus.ChannelInfo) {}), func(e *channelEditor) { e.position.SetValue(7) }, false},
		{"position", with(func(ch *bus.ChannelInfo) { ch.Position = 2 }), func(e *channelEditor) { e.position.SetValue(7) }, true},
		{"maximum", with(func(ch *bus.ChannelInfo) { ch.MaxUsers = 9 }), func(e *channelEditor) { e.maxUsers.SetValue(7) }, true},
		{"position there, maximum here", with(func(ch *bus.ChannelInfo) { ch.Position = 2 }), func(e *channelEditor) { e.maxUsers.SetValue(7) }, false},
		{"description", with(func(ch *bus.ChannelInfo) { ch.Description = long }), newDescription, true},
		{"description known by its hash", with(func(ch *bus.ChannelInfo) {
			ch.Description, ch.DescriptionPending, ch.DescriptionHash = "", true, other[:]
		}), newDescription, true},
		{"the same description by its hash", with(func(ch *bus.ChannelInfo) {
			ch.Description, ch.DescriptionPending, ch.DescriptionHash = "", true, sum[:]
		}), newDescription, false},
	} {
		c := tiedEditor(t, base)
		onMain(func() { tc.mine(c.e) })
		c.emit(bus.Disconnected{}, at("home:1", "Home", 2, tc.now))
		c.banner()
		onMain(func() { c.e.saveBtn.Emit("clicked") })
		_, edits, _ := c.sent(t)
		var asks bool
		onMain(func() {
			asks = c.e.conflict != nil
			if asks && c.e.conflict.Heading() != "The Channel Was Changed Elsewhere Meanwhile" {
				t.Errorf("%s: asks %q", tc.name, c.e.conflict.Heading())
			}
		})
		if asks != tc.asks || (len(edits) == 0) != tc.asks {
			t.Errorf("%s: asks %v, sent %+v", tc.name, asks, edits)
		}
	}
}

// A channel renamed elsewhere while the dialog is open keeps its new name
// unless the user decides otherwise.
func TestGTKChannelRenamedElsewhere(t *testing.T) {
	needGTK(t)
	c := tiedEditor(t, lobby(101))
	c.emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 5, Name: "Renamed", Serial: 101}})
	onMain(func() {
		c.e.name.SetText("Mine")
		c.e.saveBtn.Emit("clicked")
		if c.e.conflict == nil {
			t.Error("the new name was overwritten without a question")
		}
	})
	if _, edits, _ := c.sent(t); len(edits) != 0 {
		t.Errorf("sent %+v", edits)
	}
}

func newDescription(e *channelEditor) { e.desc.ed.Buffer().SetText("mine") }

// The question's answers: reload takes over the new values, save anyway
// sends the user's, keep does neither.
func TestGTKChannelChangedElsewhereAnswers(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		answer   string
		position float64
		edits    int
		open     bool
	}{{"keep", 7, 0, true}, {"reload", 2, 0, true}, {"save", 7, 1, false}} {
		c := tiedEditor(t, bus.ChannelInfo{ID: 5, Name: "Lobby", Serial: 101, Position: 1})
		onMain(func() { c.e.position.SetValue(7) })
		c.emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 5, Name: "Lobby", Serial: 101, Position: 2}})
		c.banner()
		onMain(func() { c.e.saveBtn.Emit("clicked") })
		waitFor(t, "the question", func() bool { return c.e.conflict != nil })
		onMain(func() {
			q := c.e.conflict
			q.Emit("response", tc.answer)
			q.ForceClose()
		})
		_, edits, _ := c.sent(t)
		onMain(func() {
			if got := c.e.position.Value(); got != tc.position || len(edits) != tc.edits {
				t.Errorf("%s: position %v, edits %+v", tc.answer, got, edits)
			}
			if tc.answer == "reload" && c.e.unsaved() {
				t.Error("reloaded, there are changes")
			}
		})
		if c.open() != tc.open {
			t.Errorf("%s: open %v", tc.answer, c.open())
		}
	}
}

// Without the server the question before closing offers no Save, and a
// question about changes elsewhere is over; a save that waited for the
// server can be started again once it is back.
func TestGTKQuestionsWithoutTheServer(t *testing.T) {
	needGTK(t)
	c := tiedEditor(t, lobby(101))
	onMain(func() {
		c.e.name.SetText("Lobby 2")
		c.e.askDiscard(nil)
	})
	enabled := func() (on bool) { onMain(func() { on = c.e.discard.ResponseEnabled("save") }); return on }
	if !enabled() {
		t.Error("connected, Save is off")
	}
	c.emit(bus.Disconnected{})
	c.banner()
	if enabled() {
		t.Error("offline, Save is on")
	}
	c.emit(at("home:1", "Home", 2, lobby(201)))
	c.banner()
	if !enabled() {
		t.Error("back again, Save is off")
	}
	onMain(func() { c.e.discard.ForceClose() })

	c.mu.Lock()
	c.hold = true
	c.mu.Unlock()
	onMain(func() {
		c.e.work.ownRules[0].Granted |= permListen
		c.e.work.dirty = true
		c.e.saveBtn.Emit("clicked")
	})
	c.emit(bus.Disconnected{}, at("home:1", "Home", 3, lobby(301)))
	if _, canSave := c.banner(); !canSave {
		t.Error("Save stayed off after the connection ended while saving")
	}
	changed := openedACL
	changed.Inherits = false
	c.mu.Lock()
	c.hold, c.server = false, changed
	c.mu.Unlock()
	onMain(func() { c.e.saveBtn.Emit("clicked") })
	waitFor(t, "the question", func() bool { return c.e.conflict != nil })
	c.emit(bus.Disconnected{})
	waitFor(t, "the question to close", func() bool { return c.e.conflict == nil })
	if saves, edits, _ := c.sent(t); len(saves)+len(edits) != 0 {
		t.Errorf("sent %+v %+v", saves, edits)
	}
}

// listDialog opens the ban list or the registered users at Home, whose
// answers the test gives.
func listDialog(t *testing.T, show func(gtk.Widgetter, *bus.Bus)) (*adw.Window, *bus.Bus) {
	t.Helper()
	win, b := testWindow(t), bus.New(nil)
	t.Cleanup(b.Close)
	b.Emit(at("home:1", "Home", 1))
	waitFor(t, "the connection", func() bool { return b.State().Conn == 1 })
	onMain(func() { show(win, b) })
	delivered(b)
	t.Cleanup(func() {
		onMain(func() {
			for d := win.VisibleDialog(); d != nil; d = win.VisibleDialog() {
				d.ForceClose()
			}
		})
	})
	return win, b
}

// shownBanner is the text of the banner w shows.
func shownBanner(w gtk.Widgetter) (text string) {
	eachWidget(w, func(w gtk.Widgetter) {
		if b, ok := coreglib.BaseObject(w).Cast().(*adw.Banner); ok && b.Visible() && b.Revealed() {
			text = b.Title()
		}
	})
	return text
}

func eachWidget(w gtk.Widgetter, f func(gtk.Widgetter)) {
	f(w)
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		eachWidget(c, f)
	}
}

func buttonsWithTip(w gtk.Widgetter, tip string) (out []*gtk.Button) {
	eachWidget(w, func(w gtk.Widgetter) {
		if b, ok := coreglib.BaseObject(w).Cast().(*gtk.Button); ok && b.TooltipText() == tip {
			out = append(out, b)
		}
	})
	return out
}

func testBan(n byte, reason string) bus.BanEntry {
	return bus.BanEntry{Address: net.IPv4(203, 0, 113, n), Mask: net.CIDRMask(128, 128), Reason: reason, Start: time.Unix(int64(n), 0)}
}

func reasons(list []bus.BanEntry) string {
	var out []string
	for _, e := range list {
		out = append(out, e.Reason)
	}
	return strings.Join(out, " ")
}

// Saving the ban list lifts the marked bans in the list the server has by
// then: bans added or lifted elsewhere meanwhile stay so. If a marked one
// was changed, nothing is written and the new list shows.
func TestGTKBanListKeepsChangesFromElsewhere(t *testing.T) {
	needGTK(t)
	a, z, n := testBan(1, "a"), testBan(2, "z"), testBan(3, "new")
	changed := a
	changed.Reason = "changed"
	for _, tc := range []struct {
		name   string
		mark   bool
		now    []bus.BanEntry
		want   string // what is written; "-": nothing
		closes bool
	}{
		{"unchanged", true, []bus.BanEntry{a, z}, "z", true},
		{"one added", true, []bus.BanEntry{a, z, n}, "z new", true},
		{"one lifted", true, []bus.BanEntry{a}, "", true},
		{"the marked one lifted", true, []bus.BanEntry{z}, "z", true},
		{"the marked one changed", true, []bus.BanEntry{changed, z}, "-", false},
		{"nothing marked", false, []bus.BanEntry{a, z, n}, "-", true},
	} {
		win, b := listDialog(t, ShowBanList)
		var mu sync.Mutex
		writes, asked := []string{}, 0
		t.Cleanup(bus.Subscribe(b, func(ev bus.BanListWriteRequested) {
			mu.Lock()
			writes = append(writes, reasons(ev.Entries))
			mu.Unlock()
		}))
		t.Cleanup(bus.Subscribe(b, func(bus.BanListRequested) { mu.Lock(); asked++; mu.Unlock() }))
		b.Emit(bus.BanListFetched{Entries: []bus.BanEntry{a, z}})
		waitFor(t, "the list", func() bool { return len(buttonsWithTip(win, "Remove ban")) == 2 })
		onMain(func() {
			if tc.mark {
				buttonsWithTip(win, "Remove ban")[0].Emit("clicked")
			}
			findButton(win, "Save").Emit("clicked")
		})
		if tc.mark {
			waitFor(t, tc.name+": the list to be asked for", func() bool { mu.Lock(); defer mu.Unlock(); return asked == 1 })
			b.Emit(bus.BanListFetched{Entries: tc.now})
		}
		delivered(b)
		delivered(b) // what the answer brought about
		mu.Lock()
		got := slices.Clone(writes)
		mu.Unlock()
		if tc.want == "-" && len(got) != 0 || tc.want != "-" && !slices.Equal(got, []string{tc.want}) {
			t.Errorf("%s: wrote %q, want %q", tc.name, got, tc.want)
		}
		if tc.closes {
			waitFor(t, tc.name+": the dialog to close", func() bool { return win.VisibleDialog() == nil })
			continue
		}
		onMain(func() {
			d := win.VisibleDialog()
			if d == nil {
				t.Errorf("%s: the dialog closed", tc.name)
				return
			}
			q, ok := coreglib.BaseObject(d).Cast().(*adw.AlertDialog)
			if !ok || q.Heading() != "The Ban List Was Changed Elsewhere Meanwhile" {
				t.Errorf("%s: not told", tc.name)
			}
			for _, b := range buttonsWithTip(win, "Remove ban") {
				if !b.Sensitive() {
					t.Errorf("%s: a ban of the new list is marked", tc.name)
				}
			}
		})
	}
}

// Both lists stay open without their server and say whose they are;
// nothing can be sent until it is back, then to the new connection.
func TestGTKListsAndTheirServer(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name               string
		show               func(gtk.Widgetter, *bus.Bus)
		list               bus.Event
		offline, elsewhere string
		button             func(w gtk.Widgetter) *gtk.Button
	}{
		{"bans", ShowBanList, bus.BanListFetched{Entries: []bus.BanEntry{testBan(1, "a")}}, offlineText,
			"You are now connected to another server. This ban list belongs to “Home”.",
			func(w gtk.Widgetter) *gtk.Button { return findButton(w, "Save") }},
		{"users", ShowUserList, bus.UserListFetched{Users: []bus.RegisteredUserInfo{{UserID: 4, Name: "Clara"}}},
			"Not connected. Deregistering works again once the connection is back.",
			"You are now connected to another server. These users are registered on “Home”.",
			func(w gtk.Widgetter) *gtk.Button {
				if b := buttonsWithTip(w, "Deregister user"); len(b) == 1 {
					return b[0]
				}
				return nil
			}},
	} {
		win, b := listDialog(t, tc.show)
		dereg := make(chan bus.UserUnregisterRequested, 4)
		t.Cleanup(bus.Subscribe(b, func(ev bus.UserUnregisterRequested) { dereg <- ev }))
		b.Emit(tc.list)
		waitFor(t, "the list", func() bool { btn := tc.button(win); return btn != nil && btn.Sensitive() })
		check := func(what, banner string, on bool) {
			t.Helper()
			delivered(b)
			onMain(func() {
				if got, s := shownBanner(win), tc.button(win).Sensitive(); got != banner || s != on {
					t.Errorf("%s, %s: banner %q, button %v; want %q, %v", tc.name, what, got, s, banner, on)
				}
			})
		}
		check("connected", "", true)
		b.Emit(bus.Disconnected{})
		check("offline", tc.offline, false)
		b.Emit(at("other:1", "Other", 2))
		b.Emit(tc.list) // another dialog's answer from there
		check("another server", tc.elsewhere, false)
		b.Emit(bus.Disconnected{})
		b.Emit(at("home:1", "Home", 3))
		check("back again", "", true)
		if tc.name == "users" {
			onMain(func() { tc.button(win).Emit("clicked") })
			if ev := <-dereg; ev.Conn != 3 || ev.UserID != 4 || ev.Name != "Clara" {
				t.Errorf("deregisters %+v", ev)
			}
		}
	}
}

// A list that had not arrived when the connection ended is asked for again
// once the server is back, not from another server.
func TestGTKListsAskAgain(t *testing.T) {
	needGTK(t)
	_, b := listDialog(t, ShowBanList)
	asked := make(chan uint64, 8)
	t.Cleanup(bus.Subscribe(b, func(ev bus.BanListRequested) { asked <- ev.Conn }))
	b.Emit(bus.Disconnected{})
	b.Emit(at("other:1", "Other", 2))
	b.Emit(bus.Disconnected{})
	b.Emit(at("home:1", "Home", 3))
	select {
	case conn := <-asked:
		if conn != 3 {
			t.Errorf("asked in connection %d", conn)
		}
	case <-time.After(5 * time.Second):
		t.Error("not asked again")
	}
}
