package ui

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/presence"
)

func newTestNotifier(t *testing.T) (*notifier, *[]string) {
	t.Helper()
	st := settings.NewMemory()
	b := bus.New(nil)
	t.Cleanup(b.Close)

	n := &notifier{
		app:          &App{bus: b},
		settings:     st,
		bus:          b,
		windowActive: func() bool { return false },
	}
	sent := []string{}
	n.sendNotification = func(id, title, body, target string) {
		sent = append(sent, id+"|"+title+"|"+body+"|"+target)
	}
	return n, &sent
}

func seedState(n *notifier, self uint32, users ...bus.UserInfo) {
	// Emit alone is async (pump goroutine); Close drains it, so the store
	// is deterministically seeded once it returns.
	n.bus.Emit(bus.Connected{SelfSession: self, Users: users})
	n.bus.Close()
}

func TestNotifierPMWhileUnfocused(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1, bus.UserInfo{Session: 1, Name: "me"}, bus.UserInfo{Session: 7, Name: "peerbot"})

	n.onTextMessage(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: "hello <b>QA</b> &amp; friends"})

	if len(*sent) != 1 {
		t.Fatalf("want 1 notification, got %d: %v", len(*sent), *sent)
	}
	got := (*sent)[0]
	for _, want := range []string{"pm-7", "peerbot", "hello QA & friends", "7"} {
		if !strings.Contains(got, want) {
			t.Errorf("notification %q missing %q", got, want)
		}
	}
}

func TestNotifierChannelMessageNeverNotifies(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1, bus.UserInfo{Session: 1, Name: "me"}, bus.UserInfo{Session: 7, Name: "peerbot"})

	n.onTextMessage(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{0}, Message: "channel hi"})
	n.onTextMessage(bus.TextMessage{Sender: 7, TreeIDs: []uint32{0}, Message: "tree hi"})
	n.onTextMessage(bus.TextMessage{Sender: 7, Message: "no target list"})

	if len(*sent) != 0 {
		t.Fatalf("channel message must not notify, got %v", *sent)
	}
}

func TestNotifierOwnMessageNeverNotifies(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1, bus.UserInfo{Session: 1, Name: "me"})

	n.onTextMessage(bus.TextMessage{Sender: 1, UserSessions: []uint32{1}, Message: "echo"})

	if len(*sent) != 0 {
		t.Fatalf("own message must not notify, got %v", *sent)
	}
}

func TestNotifierFocusedSuppressesPM(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1, bus.UserInfo{Session: 7, Name: "peerbot"})
	n.windowActive = func() bool { return true }

	n.onTextMessage(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: "hi"})

	if len(*sent) != 0 {
		t.Fatalf("focused window must suppress notification, got %v", *sent)
	}
}

func TestNotifierSettingGate(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1, bus.UserInfo{Session: 7, Name: "peerbot"})
	n.settings.SetNotifyPrivateMessages(false)
	n.onTextMessage(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: "hi"})
	if len(*sent) != 0 {
		t.Fatalf("private messages switched off, got %v", *sent)
	}

	n.settings.SetNotifyReconnect(false)
	n.onDisconnected(bus.Disconnected{Reason: bus.DisconnectError})
	n.onConnected(bus.Connected{})
	if len(*sent) != 0 {
		t.Fatalf("reconnect switched off, got %v", *sent)
	}

	// Each switch only covers its own event.
	n.settings.SetNotifyReconnect(true)
	n.onDisconnected(bus.Disconnected{Reason: bus.DisconnectError})
	n.onConnected(bus.Connected{})
	if len(*sent) != 1 {
		t.Fatalf("reconnect on, private messages off: want 1 notification, got %v", *sent)
	}
}

func TestNotifierUnsyncedSelfNeverPM(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 0)
	n.onTextMessage(bus.TextMessage{Sender: 7, UserSessions: []uint32{0, 1}, Message: "hi"})

	if len(*sent) != 0 {
		t.Fatalf("unsynced self session must not classify as PM, got %v", *sent)
	}
}

func TestNotifierReconnectAfterDrop(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1)

	n.onConnected(bus.Connected{})
	n.onDisconnected(bus.Disconnected{Reason: bus.DisconnectUser})
	n.onConnected(bus.Connected{})
	if len(*sent) != 0 {
		t.Fatalf("user disconnect cycle must not notify, got %v", *sent)
	}

	n.onDisconnected(bus.Disconnected{Reason: bus.DisconnectError, Text: "reset by peer"})
	if n.wasDropped != true {
		t.Fatal("error disconnect must arm the reconnect marker")
	}
	n.onConnected(bus.Connected{})

	if len(*sent) != 1 || !strings.Contains((*sent)[0], "reconnect|") {
		t.Fatalf("want 1 reconnect notification, got %v", *sent)
	}
	// A later connect without an intervening drop stays silent.
	n.onConnected(bus.Connected{})
	if len(*sent) != 1 {
		t.Fatalf("reconnect notification must fire once per drop, got %v", *sent)
	}
}

// "Reconnected" is only for a connection restored on its own: after the
// user stopped the reconnect (or it gave up, or was off) and connected by
// hand, nothing is announced.
func TestNotifierNoReconnectedAfterConnectingByHand(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1)

	n.onConnected(bus.Connected{})
	n.onDisconnected(bus.Disconnected{Reason: bus.DisconnectError, Text: "reset by peer"})
	n.onConnectionStarting(bus.ConnectionStarting{Reconnect: true}) // an attempt fails
	n.onConnectionStarting(bus.ConnectionStarting{Reconnect: false})
	n.onConnected(bus.Connected{})
	if len(*sent) != 0 {
		t.Fatalf("connecting by hand after a drop announced %v", *sent)
	}

	// The automatic reconnect itself still announces.
	n.onDisconnected(bus.Disconnected{Reason: bus.DisconnectError, Text: "reset by peer"})
	n.onConnectionStarting(bus.ConnectionStarting{Reconnect: true})
	n.onConnected(bus.Connected{})
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "reconnect|") {
		t.Fatalf("want 1 reconnect notification, got %v", *sent)
	}
}

// The same through the application's bus: the notifier hears the start
// of a connection.
func TestGTKNoReconnectedAfterConnectingByHand(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	var sent []string
	onMain(func() {
		app.notifier.windowActive = func() bool { return false }
		app.notifier.sendNotification = func(id, title, body, target string) {
			sent = append(sent, id)
		}
	})
	// The bus delivers in order: once the last event is in, all are.
	var done atomic.Bool
	stop := bus.Subscribe(b, func(bus.ConnectError) { done.Store(true) })
	defer stop()
	for _, ev := range []bus.Event{
		bus.Connected{},
		bus.Disconnected{Reason: bus.DisconnectError},
		bus.ConnectionStarting{Reconnect: true},
		bus.ReconnectEnded{},
		bus.Disconnected{Reason: bus.DisconnectUser},
		bus.ConnectionStarting{Reconnect: false}, // connected by hand
		bus.Connected{},
		bus.Disconnected{Reason: bus.DisconnectError},
		bus.ConnectionStarting{Reconnect: true},
		bus.Connected{}, // restored on its own: announced
		bus.ConnectError{Text: "end of test"},
	} {
		b.Emit(ev)
	}
	waitMain(t, "the events to arrive", done.Load)
	var got []string
	onMain(func() { got = append(got, sent...) })
	if len(got) != 1 || got[0] != notificationIDReconnect {
		t.Fatalf("notifications %v, want only the one for the restored connection", got)
	}
}

func TestNotifierSenderFallbackName(t *testing.T) {
	n, sent := newTestNotifier(t)
	seedState(n, 1, bus.UserInfo{Session: 1, Name: "me"})

	n.onTextMessage(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: "hi"})

	if len(*sent) != 1 || !strings.Contains((*sent)[0], "session-7") {
		t.Fatalf("unknown sender needs a stable fallback title, got %v", *sent)
	}
}

func TestMessagePreview(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plain", "hello world", "hello world"},
		{"tags", "<b>bold</b> and <a href='x'>link</a>", "bold and link"},
		{"entities", "a &amp; b &lt;c&gt; &#39;q&#39;", "a & b <c> 'q'"},
		{"whitespace", "  lots\t\tof\n\nspaces  ", "lots of spaces"},
		{"unclosed tag", "<i>italic", "italic"},
		{"empty", "", ""},
		{"only tags", "<br/><hr>", ""},
		{"line breaks separate words", "a<br>b<p>c</p><div>d</div>", "a b c d"},
		{"text after a block is a new word", "<p>Absatz zwei</p>Zeile", "Absatz zwei Zeile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := messagePreview(tc.in); got != tc.want {
				t.Errorf("messagePreview(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMessagePreviewTruncation(t *testing.T) {
	long := strings.Repeat("ä", previewMaxRunes+50)
	got := messagePreview(long)
	runes := []rune(got)
	if len(runes) != previewMaxRunes {
		t.Fatalf("want %d runes, got %d", previewMaxRunes, len(runes))
	}
	if runes[len(runes)-1] != '…' {
		t.Errorf("truncated preview must end with ellipsis, got %q", got)
	}
}

func presenceNotifier(t *testing.T, channel, server bool) (*notifier, *[]string, *presence.Tracker) {
	t.Helper()
	n, sent := newTestNotifier(t)
	n.settings.SetNotifyChannelPresence(channel)
	n.settings.SetNotifyServerPresence(server)
	ev := bus.Connected{
		SelfSession: 1,
		Channels:    []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 5, Name: "Gaming"}},
		Users: []bus.UserInfo{
			{Session: 1, Name: "me", Channel: 5},
			{Session: 7, Name: "peer", Channel: 0},
		},
	}
	n.bus.Emit(ev)
	n.bus.Close()
	pt := presence.NewTracker()
	pt.Listen(n.onPresence)
	n.onConnected(ev)
	pt.OnConnected(ev)
	return n, sent, pt
}

func TestPresenceOffByDefault(t *testing.T) {
	st := settings.NewMemory()
	if st.NotifyChannelPresence() || st.NotifyServerPresence() {
		t.Fatal("presence notifications must default to off")
	}
	_, sent, pt := presenceNotifier(t, false, false)
	pt.OnUserAdded(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "new", Channel: 5}})
	pt.OnUserUpdated(bus.UserUpdated{User: bus.UserInfo{Session: 7, Name: "peer", Channel: 5}, Changed: bus.UserChangeChannel})
	pt.OnUserRemoved(bus.UserRemoved{Session: 7})
	if len(*sent) != 0 {
		t.Fatalf("notified while disabled: %v", *sent)
	}
}

func TestPresenceChannelJoinLeave(t *testing.T) {
	_, sent, pt := presenceNotifier(t, true, false)
	pt.OnUserUpdated(bus.UserUpdated{User: bus.UserInfo{Session: 7, Name: "peer", Channel: 5}, Changed: bus.UserChangeChannel})
	pt.OnUserUpdated(bus.UserUpdated{User: bus.UserInfo{Session: 7, Name: "peer", Channel: 0}, Changed: bus.UserChangeChannel})
	pt.OnUserAdded(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "elsewhere", Channel: 0}})
	pt.OnUserAdded(bus.UserAdded{User: bus.UserInfo{Session: 10, Name: "direct", Channel: 5}})
	pt.OnUserRemoved(bus.UserRemoved{Session: 10})
	want := []string{
		"presence-7|peer joined your channel|From Root|",
		"presence-7|peer left your channel|Moved to Root|",
		"presence-10|direct joined your channel|In Gaming|",
		"presence-10|direct left your channel||",
	}
	if strings.Join(*sent, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(*sent, "\n"), strings.Join(want, "\n"))
	}
}

func TestPresenceOwnMoveSilent(t *testing.T) {
	n, sent, pt := presenceNotifier(t, true, true)
	pt.OnUserUpdated(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 0}, Changed: bus.UserChangeChannel})
	if len(*sent) != 0 {
		t.Fatalf("own move notified: %v", *sent)
	}
	// After moving, peer (channel 0) is in our channel: leaving the
	// server now counts.
	n.settings.SetNotifyServerPresence(false)
	pt.OnUserRemoved(bus.UserRemoved{Session: 7, Kicked: true, Reason: "spam"})
	if len(*sent) != 1 || (*sent)[0] != "presence-7|peer left your channel|Kicked from the server: spam|" {
		t.Fatalf("got %v", *sent)
	}
}

func TestPresenceServer(t *testing.T) {
	_, sent, pt := presenceNotifier(t, true, true)
	pt.OnUserAdded(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "new", Channel: 5}})
	pt.OnUserRemoved(bus.UserRemoved{Session: 7})
	want := "presence-9|new connected|In Gaming|\npresence-7|peer disconnected||"
	if strings.Join(*sent, "\n") != want {
		t.Fatalf("got %v", *sent)
	}
}

func TestPresenceIgnoresInitialSync(t *testing.T) {
	n, sent := newTestNotifier(t)
	n.settings.SetNotifyServerPresence(true)
	pt := presence.NewTracker()
	pt.Listen(n.onPresence)
	pt.OnUserAdded(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "early"}})
	if len(*sent) != 0 {
		t.Fatalf("sync users notified: %v", *sent)
	}
}

func TestPresenceQuietWhileFocused(t *testing.T) {
	n, sent, pt := presenceNotifier(t, true, true)
	n.windowActive = func() bool { return true }
	pt.OnUserAdded(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "new", Channel: 5}})
	pt.OnUserRemoved(bus.UserRemoved{Session: 7})
	if len(*sent) != 0 {
		t.Fatalf("notified while Murmel is in the foreground: %v", *sent)
	}
}

// Without a session bus a notification is not sent: there is nobody to
// show it, and GLib's fallback backend would report a critical error (a
// crash under G_DEBUG=fatal-criticals).
func TestGTKNoNotificationWithoutSessionBus(t *testing.T) {
	needGTK(t)
	if !strings.Contains(os.Getenv("G_DEBUG"), "fatal-criticals") {
		t.Skip("needs G_DEBUG=fatal-criticals (tools/verify.sh sets it)")
	}
	app, _ := startApp(t)
	onMain(func() {
		if app.DBusConnection() != nil {
			t.Fatal("the test has a session bus (run it with DBUS_SESSION_BUS_ADDRESS=disabled:, as tools/verify.sh does)")
		}
		app.notifier.sendViaGio("test", "Title", "Body", "")
		app.notifier.sendViaGio("test-pm", "Title", "Body", "1")
	})
}

// With a session bus, a notification goes out to the desktop's
// notification service: here a stand-in for org.freedesktop.Notifications,
// the service GIO sends to when no other one is on the bus. The test runs
// again in a process of its own with a session bus of its own (a process
// sets up its session bus once and keeps it).
func TestGTKNotificationIsSentWithSessionBus(t *testing.T) {
	needGTK(t)
	if os.Getenv("MURMEL_TEST_OWN_SESSION_BUS") == "" {
		addr := startSessionBus(t)
		cmd := exec.Command(os.Args[0], "-test.run=^TestGTKNotificationIsSentWithSessionBus$", "-test.v", "-test.count=1") //nolint:gosec // runs this test program itself again
		cmd.Env = append(os.Environ(), "MURMEL_TEST_OWN_SESSION_BUS=1", "DBUS_SESSION_BUS_ADDRESS="+addr)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestGTKNotificationIsSentWithSessionBus") {
			t.Fatalf("the test with its own session bus failed (%v):\n%s", err, out)
		}
		return
	}

	type sent struct{ summary, body string }
	var got []sent
	onMain(func() {
		conn, err := gio.NewDBusConnectionForAddressSync(context.Background(), os.Getenv("DBUS_SESSION_BUS_ADDRESS"),
			gio.DBusConnectionFlagsAuthenticationClient|gio.DBusConnectionFlagsMessageBusConnection, nil)
		if err != nil {
			t.Fatalf("stand-in service: %v", err)
		}
		node, err := gio.NewDBusNodeInfoForXML(`<node><interface name="org.freedesktop.Notifications">
  <method name="Notify"><arg type="s" direction="in"/><arg type="u" direction="in"/><arg type="s" direction="in"/>
    <arg type="s" direction="in"/><arg type="s" direction="in"/><arg type="as" direction="in"/>
    <arg type="a{sv}" direction="in"/><arg type="i" direction="in"/><arg type="u" direction="out"/></method>
</interface></node>`)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.RegisterObjectWithClosures2("/org/freedesktop/Notifications", node.LookupInterface("org.freedesktop.Notifications"),
			func(_ *gio.DBusConnection, _, _, _, method string, params *glib.Variant, inv *gio.DBusMethodInvocation) {
				if method == "Notify" {
					got = append(got, sent{params.ChildValue(3).String(), params.ChildValue(4).String()})
				}
				inv.ReturnValue(glib.NewVariantTuple([]*glib.Variant{glib.NewVariantUint32(1)}))
			}, func() {}, func() {}) // the interface has no properties
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.CallSync(context.Background(), "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
			"RequestName", glib.NewVariantTuple([]*glib.Variant{glib.NewVariantString("org.freedesktop.Notifications"), glib.NewVariantUint32(4)}),
			nil, gio.DBusCallFlagsNone, 5000); err != nil {
			t.Fatalf("stand-in service: %v", err)
		}
		t.Cleanup(func() { onMain(func() { _ = conn.CloseSync(context.Background()) }) })
	})
	app, _ := startApp(t)
	onMain(func() {
		if app.DBusConnection() == nil {
			t.Fatal("no session bus")
		}
		app.notifier.sendViaGio("test", "Title", "Body", "")
	})
	waitMain(t, "the notification at the service", func() bool { return len(got) > 0 })
	onMain(func() {
		if got[0] != (sent{"Title", "Body"}) {
			t.Errorf("the service got %+v, want Title and Body", got[0])
		}
	})
}

// busGuard runs a dbus-daemon command line in a shell that stops the bus
// as soon as its input closes. The test program holds that input open;
// the kernel closes it when the program ends in any way, also when it is
// killed after a time-out (dbus-daemon drops a parent-death signal).
const busGuard = `"$0" "$@" & bus=$!; cat >/dev/null; kill "$bus"; wait "$bus"`

// startSessionBus starts a message bus of the test's own and returns its
// address; it ends with the test.
func startSessionBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not installed")
	}
	dir, err := os.MkdirTemp("", "bus")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	conf := filepath.Join(dir, "session.conf")
	if err := os.WriteFile(conf, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>unix:dir=`+dir+`</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy>
</busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", busGuard, "dbus-daemon", "--config-file="+conf, "--nofork", "--print-address=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	addr, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("dbus-daemon: %v", err)
	}
	return strings.TrimSpace(addr)
}
