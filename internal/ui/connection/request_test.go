package connection

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"google.golang.org/protobuf/proto"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/admin"
)

// clientUsers are the functions that may reach the live client without the
// check of request: they keep the connection itself and one's own state.
var clientUsers = []string{
	"disconnectLocked", "onConnectionDropped", "onDialSuccess", "onDisconnectRequested",
	"onSelfDeafenToggle", "onSelfMuteToggle", "request", "switchAttempt", "updateConnLabel", "withClient",
}

// Only request hands the client to what the user asked for: whatever else
// starts using it fails here.
func TestClientOnlyThroughRequest(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var users []string
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".go") || strings.HasSuffix(file.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "client" || sel.Sel.Name == "withClient") &&
					!slices.Contains(users, fn.Name.Name) {
					users = append(users, fn.Name.Name)
				}
				return true
			})
		}
	}
	slices.Sort(users)
	want := slices.Clone(clientUsers)
	want = slices.DeleteFunc(want, func(n string) bool { return n == "withClient" })
	users = slices.DeleteFunc(users, func(n string) bool { return n == "withClient" })
	if !slices.Equal(users, want) {
		t.Errorf("the client is used in\n%v, want\n%v", users, want)
	}
}

// notSentTexts records the notices of things that were not sent.
func notSentTexts(t *testing.T, s *session) func() []string {
	var mu sync.Mutex
	var got []string
	t.Cleanup(bus.Subscribe(s.b, func(ev bus.NotSent) { mu.Lock(); got = append(got, ev.Text); mu.Unlock() }))
	return func() []string { onMain(func() {}); mu.Lock(); defer mu.Unlock(); return slices.Clone(got) }
}

// messages is the kinds of messages the client sent since the login,
// without pings and voice.
func (c *murmurConn) messages() []uint16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.kinds)
}

// everyRequest is each request to the server, about user, channel and conn.
func everyRequest(user bus.UserRef, channel bus.ChannelRef, conn bus.ConnRef) []bus.ServerRequest {
	name := "x"
	return []bus.ServerRequest{
		bus.UserMoveRequested{UserRef: user, ChannelRef: channel, ToChannel: true},
		bus.UserMuteRequested{UserRef: user, Muted: true},
		bus.UserUnsuppressRequested{UserRef: user},
		bus.UserDeafenRequested{UserRef: user, Deafened: true},
		bus.UserPriorityRequested{UserRef: user, Priority: true},
		bus.UserRegisterRequested{UserRef: user},
		bus.UserStatsRequested{UserRef: user},
		bus.UserKickRequested{UserRef: user},
		bus.UserBanRequested{UserRef: user},
		bus.ChannelJoinRequested{ChannelRef: channel},
		bus.ListeningStartRequested{ChannelRef: channel},
		bus.ListeningStopRequested{Channels: []bus.ChannelRef{channel}},
		bus.ChannelCreateRequested{ChannelRef: channel, Name: name},
		bus.ChannelEditRequested{ChannelRef: channel, Name: &name},
		bus.ACLRequested{ChannelRef: channel},
		bus.ACLSaveRequested{ChannelRef: channel},
		bus.ChannelPermissionRequested{ChannelRef: channel},
		bus.AccessTokenAdded{ChannelRef: channel, Token: "nur-fuer-A", Remember: true},
		bus.ChannelDeleteRequested{ChannelRef: channel},
		bus.BanListRequested{ConnRef: conn},
		bus.UserListRequested{ConnRef: conn},
		bus.BanListWriteRequested{ConnRef: conn, Entries: []bus.BanEntry{{Address: net.IPv4(203, 0, 113, 1), Mask: net.CIDRMask(128, 128)}}},
		bus.UserUnregisterRequested{ConnRef: conn, UserID: 5, Name: name},
	}
}

// sendNine lets a user with session 9 come in and returns who they are.
func (c *murmurConn) sendNine(t *testing.T, s *session, name string) bus.UserRef {
	t.Helper()
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(9), Name: proto.String(name), ChannelId: proto.Uint32(0)})
	waitUntil(t, name, func() bool { return s.b.State().Users[9].Name == name })
	return s.b.State().Users[9].Ref()
}

// Asked for on one server, nothing reaches another one that has the same
// numbers; asked for there, everything does.
func TestGTKNothingReachesAnotherServer(t *testing.T) {
	needGTK(t)
	s, a, b := newSession(t), startMurmur(t), startMurmur(t)
	notices := notSentTexts(t, s)
	a.then(connMode{locked: 7, lockToken: "geheim"})
	b.then(connMode{locked: 7, lockToken: "geheim"})
	old := everyRequest(connectLocked(t, s, a, 7).sendNine(t, s, "Anna"), s.channel(7), bus.ConnRef{Conn: s.b.State().Conn})
	c := s.connect(t, b)
	c.waitSynced(t)
	waitUntil(t, "server B", func() bool { return s.b.State().Server.Address == b.addr() && s.channel(7).ChannelSerial != 0 })
	now := everyRequest(c.sendNine(t, s, "Berta"), s.channel(7), bus.ConnRef{Conn: s.b.State().Conn})
	time.Sleep(200 * time.Millisecond) // what the login itself sends
	before := c.messages()
	for _, ev := range old {
		s.b.Emit(ev)
	}
	onMain(func() {})
	time.Sleep(300 * time.Millisecond)
	if got := c.messages(); len(got) != len(before) {
		t.Errorf("server B got messages of the kinds %v", got[len(before):])
	}
	// All but the five that only read say so.
	if got := notices(); len(got) != len(old)-5 {
		t.Errorf("%d notices for %d requests", len(got), len(old))
	}
	if got := c.tokenLists(); len(got) != 0 {
		t.Errorf("server B got the access tokens %q", got)
	}
	s.ctrl.mu.Lock()
	tokens := slices.Clone(s.ctrl.lastDial.tokens)
	s.ctrl.mu.Unlock()
	if len(tokens) != 0 {
		t.Errorf("the connection to B keeps %q", tokens)
	}
	for _, ev := range now {
		n := len(c.messages())
		s.b.Emit(ev)
		waitUntil(t, "a message for "+fmt.Sprintf("%T", ev), func() bool { return len(c.messages()) > n })
		time.Sleep(20 * time.Millisecond) // the password's join is a second one
	}
}

// Without a change of the server: the number of a user who left, or of a
// removed channel, belongs to somebody else later.
func TestGTKNumbersGivenAgain(t *testing.T) {
	needGTK(t)
	s, m := newSession(t), startMurmur(t)
	m.then(connMode{locked: 7, lockToken: "geheim"})
	c := connectLocked(t, s, m, 7)
	anna, locked := c.sendNine(t, s, "Anna"), s.channel(7)
	c.send(t, &MumbleProto.UserRemove{Session: proto.Uint32(9)})
	c.send(t, &MumbleProto.ChannelRemove{ChannelId: proto.Uint32(7)})
	c.send(t, &MumbleProto.ChannelState{ChannelId: proto.Uint32(7), Parent: proto.Uint32(0), Name: proto.String("New")})
	c.sendNine(t, s, "Berta")
	if s.channel(7) == locked || s.channel(7).ChannelSerial == 0 {
		t.Fatalf("the new channel counts as the removed one: %+v", s.channel(7))
	}
	time.Sleep(200 * time.Millisecond)
	before := c.messages()
	for _, ev := range everyRequest(anna, locked, bus.ConnRef{}) {
		s.b.Emit(ev)
	}
	onMain(func() {})
	time.Sleep(300 * time.Millisecond)
	if got := c.messages(); len(got) != len(before) {
		t.Errorf("sent to Berta or the new channel: kinds %v", got[len(before):])
	}
}

// A channel's password is asked for on one server; over a change to
// another the question closes, the password goes nowhere and a notice in
// the window says so.
func TestGTKPasswordPromptClosesWithItsServer(t *testing.T) {
	needGTK(t)
	s, a, b := newSession(t), startMurmur(t), startMurmur(t)
	notices := notSentTexts(t, s)
	a.then(connMode{locked: 7, lockToken: "geheim"})
	b.then(connMode{locked: 7, lockToken: "geheim"})
	connectLocked(t, s, a, 7)
	s.b.Emit(bus.ChannelJoinRequested{ChannelRef: s.channel(7)})
	var alert *adw.AlertDialog
	waitUntil(t, "the prompt", func() bool { alert = shownAlert(s); return alert != nil })
	onMain(func() { findPasswordEntry(alert).SetText("geheim") })
	c := s.connect(t, b)
	c.waitSynced(t)
	waitUntil(t, "the prompt to close", func() bool { return visibleDialog(s) == nil })
	if got := notices(); !slices.Equal(got, []string{"Password not sent: connection ended"}) {
		t.Errorf("notices %q", got)
	}
	if got := c.tokenLists(); len(got) != 0 {
		t.Errorf("server B got %q", got)
	}
}

// A password given on one server just before a change is not kept for the
// account of the other one when the user enters its channel of that number.
func TestGTKPasswordNotKeptForAnotherServer(t *testing.T) {
	needGTK(t)
	s, m, store, key := lockedServer(t)
	a := startMurmur(t)
	a.then(connMode{locked: 7, lockToken: "nur-fuer-A"})
	s.save(m)
	connectLocked(t, s, a, 7)
	s.ctrl.mu.Lock()
	s.ctrl.lastJoin = joinAttempt{to: s.channel(7), at: time.Now(), token: "nur-fuer-A", remember: true}
	s.ctrl.mu.Unlock()
	c := s.connect(t, m)
	c.waitSynced(t)
	waitUntil(t, "server B", func() bool { return s.b.State().Server.Address == m.addr() && s.channel(7).ChannelSerial != 0 })
	c.send(t, &MumbleProto.UserState{Session: proto.Uint32(murmurSession), ChannelId: proto.Uint32(7)})
	waitUntil(t, "the move", func() bool { return s.inChannel(7) })
	onMain(func() {})
	time.Sleep(100 * time.Millisecond) // a wrong save would be there
	if got := store.kept(key); len(got) != 0 {
		t.Errorf("kept for B: %+v", got)
	}
}

// The password of a server is asked for, or on its way to that server, when
// a connection to another one starts: it goes neither there nor into the
// keyring for either of them.
func TestGTKServerPasswordStaysWithItsServer(t *testing.T) {
	needGTK(t)
	for _, sent := range []bool{false, true} {
		s, a, b := newSession(t), startMurmur(t), startMurmur(t)
		s.trust(t, a)
		s.st.SetServers([]settings.ServerEntry{testerAt(a, "A"), testerAt(b, "B")})
		a.then(modeReject(MumbleProto.Reject_WrongServerPW), connMode{silent: true})
		onMain(func() { s.ctrl.startDial(&dialParams{addr: a.addr(), username: "Tester"}) })
		a.next(t)
		alert := shownPrompt(t, s, "Password Required")
		typePassword(alert, "nur-fuer-A")
		if sent {
			pressPrompt(t, s, alert, "C_onnect")
			a.next(t) // still logging in there
		}
		c := s.connect(t, b)
		c.waitSynced(t)
		s.waitConnected(t)
		waitUntil(t, "the prompt to close", func() bool { return visibleDialog(s) == nil })
		time.Sleep(100 * time.Millisecond) // a wrong save would be there
		if got := c.sentPassword(); got != "" {
			t.Errorf("sent to A %v: server B got the password %q", sent, got)
		}
		store := s.ctrl.passwords.(connPasswords).Passwords.(*memStore)
		for name, m := range map[string]*murmur{"A": a, "B": b} {
			if pw, there := store.stored(accountOf(testerAt(m, ""))); there {
				t.Errorf("sent to A %v: %q kept for %s", sent, pw, name)
			}
		}
	}
}

// Deregistering asks for the server's list first: it goes ahead only while
// the ID still belongs to the name in the list the user saw.
func TestGTKDeregisterChecksTheName(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name string
		now  string
		want int // messages: the request for the list, the deregistering
	}{{"still the same", "Clara", 2}, {"the ID was given to another", "Dora", 1}} {
		s, m := newSession(t), startMurmur(t)
		notices := notSentTexts(t, s)
		c := s.connect(t, m)
		c.waitSynced(t)
		s.waitConnected(t)
		time.Sleep(200 * time.Millisecond)
		before := len(c.messages())
		s.b.Emit(bus.UserUnregisterRequested{ConnRef: bus.ConnRef{Conn: s.b.State().Conn}, UserID: 5, Name: "Clara"})
		waitUntil(t, "the request for the list", func() bool { return len(c.messages()) == before+1 })
		c.send(t, &MumbleProto.UserList{Users: []*MumbleProto.UserList_User{{UserId: proto.Uint32(5), Name: proto.String(tc.now)}}})
		time.Sleep(300 * time.Millisecond)
		if got := len(c.messages()) - before; got != tc.want {
			t.Errorf("%s: %d messages, want %d", tc.name, got, tc.want)
		}
		if got := len(notices()); got != 2-tc.want {
			t.Errorf("%s: %d notices", tc.name, got)
		}
	}
}

// The short questions of the channel list close with their server.
func TestGTKQuestionsCloseWithTheirServer(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name, notice string
		show         func(s *session, user bus.UserRef, channel bus.ChannelRef)
	}{
		{"kick", "Not kicked: connection ended", func(s *session, u bus.UserRef, _ bus.ChannelRef) {
			admin.ShowKick(s.app.Window(), s.b, u, "Anna")
		}},
		{"ban", "Not banned: connection ended", func(s *session, u bus.UserRef, _ bus.ChannelRef) {
			admin.ShowBan(s.app.Window(), s.b, u, "Anna")
		}},
		{"create", "Not created: connection ended", func(s *session, _ bus.UserRef, ch bus.ChannelRef) {
			admin.ShowCreateSub(s.app.Window(), s.b, ch)
		}},
		{"remove", "Not removed: connection ended", func(s *session, _ bus.UserRef, ch bus.ChannelRef) {
			admin.ShowDelete(s.app.Window(), s.b, ch, "Locked")
		}},
	} {
		s, a, b := newSession(t), startMurmur(t), startMurmur(t)
		notices := notSentTexts(t, s)
		a.then(connMode{locked: 7, lockToken: "geheim"})
		user := connectLocked(t, s, a, 7).sendNine(t, s, "Anna")
		channel := s.channel(7)
		onMain(func() { tc.show(s, user, channel) })
		if visibleDialog(s) == nil {
			t.Fatalf("%s: no question", tc.name)
		}
		s.connect(t, b).waitSynced(t)
		waitUntil(t, tc.name+": the question to close", func() bool { return visibleDialog(s) == nil })
		if got := notices(); !slices.Equal(got, []string{tc.notice}) {
			t.Errorf("%s: notices %q", tc.name, got)
		}
	}
}

func visibleDialog(s *session) (d *adw.Dialog) {
	onMain(func() { d = s.app.Window().VisibleDialog() })
	return d
}
