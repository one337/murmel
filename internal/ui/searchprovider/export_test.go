package searchprovider

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/testguard"
	"github.com/one337/murmel/internal/ui/bustest"
)

// TestMain runs the tests beside the main loop, which answers the calls
// to the exported provider.
func TestMain(m *testing.M) {
	testguard.Check()
	loop := glib.NewMainLoop(nil, false)
	code := 0
	go func() {
		code = m.Run()
		glib.IdleAdd(func() bool { loop.Quit(); return false })
	}()
	loop.Run()
	os.Exit(code)
}

func onMain(f func()) {
	done := make(chan struct{})
	glib.IdleAdd(func() bool { f(); close(done); return false })
	<-done
}

// fixture is a provider exported on a bus of the test's own and a second
// connection that calls it, as the shell does.
type fixture struct {
	t      *testing.T
	client *gio.DBusConnection
	dest   string

	mu        sync.Mutex
	shown     Shown
	connected bool
	servers   []settings.ServerEntry
	activated []string // name of each activated connection, "-" for one not saved
	launched  int
	holds     int // Hold calls not yet released
	maxHolds  int
	released  int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	addr := bustest.Start(t, "")
	x := &fixture{t: t, servers: list}
	dial := func() *gio.DBusConnection {
		conn, err := gio.NewDBusConnectionForAddressSync(context.Background(), addr,
			gio.DBusConnectionFlagsAuthenticationClient|gio.DBusConnectionFlagsMessageBusConnection, nil)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	var err error
	onMain(func() {
		owner := dial()
		p := &Provider{
			Servers: func() []settings.ServerEntry { x.mu.Lock(); defer x.mu.Unlock(); return slices.Clone(x.servers) },
			Shown:   func() (Shown, bool) { x.mu.Lock(); defer x.mu.Unlock(); return x.shown, x.connected },
			Activate: func(e settings.ServerEntry, ok bool) {
				x.mu.Lock()
				defer x.mu.Unlock()
				if ok {
					x.activated = append(x.activated, name(e))
				} else {
					x.activated = append(x.activated, "-")
				}
			},
			Launch: func() { x.mu.Lock(); x.launched++; x.mu.Unlock() },
			Hold: func() {
				x.mu.Lock()
				x.holds++
				x.maxHolds = max(x.maxHolds, x.holds)
				x.mu.Unlock()
			},
			Release: func() { x.mu.Lock(); x.holds--; x.released++; x.mu.Unlock() },
		}
		err = p.Export(owner)
		x.dest = owner.UniqueName()
	})
	if err != nil {
		t.Fatal(err)
	}
	x.client = dial()
	return x
}

// call calls method on the provider and returns the reply.
func (x *fixture) call(method string, args ...*glib.Variant) *glib.Variant {
	x.t.Helper()
	reply, err := x.client.CallSync(context.Background(), x.dest, ObjectPath, iface, method,
		glib.NewVariantTuple(args), nil, gio.DBusCallFlagsNoAutoStart, 5000)
	if err != nil {
		x.t.Fatalf("%s: %v", method, err)
	}
	return reply
}

// results calls a result set method and names the connections it returns.
func (x *fixture) results(method string, args ...*glib.Variant) []string {
	x.t.Helper()
	return names(x.t, x.call(method, args...).ChildValue(0).Strv())
}

// metas returns the shell's result descriptions as maps of their entries.
func (x *fixture) metas(ids ...string) []map[string]string {
	x.t.Helper()
	reply := x.call("GetResultMetas", glib.NewVariantStrv(ids)).ChildValue(0)
	var out []map[string]string
	for i := uint(0); i < reply.NChildren(); i++ {
		dict := reply.ChildValue(i)
		m := map[string]string{}
		for j := uint(0); j < dict.NChildren(); j++ {
			kv := dict.ChildValue(j)
			v := kv.ChildValue(1).Variant()
			if v.TypeString() != "s" {
				x.t.Errorf("meta %q has type %s, want s", kv.ChildValue(0).String(), v.TypeString())
				continue
			}
			m[kv.ChildValue(0).String()] = v.String()
		}
		out = append(out, m)
	}
	return out
}

func TestResultSetsOverTheBus(t *testing.T) {
	x := newFixture(t)
	want := []string{"Spieleabend", "Spielgruppe Nord", "Donnerstagsrunde Brettspiele und Rollenspiele"}
	if got := x.results("GetInitialResultSet", glib.NewVariantStrv([]string{"spiel"})); !slices.Equal(got, want) {
		t.Errorf("initial results %q, want %q", got, want)
	}
	// A narrower search takes the new terms, not the previous results.
	prev := match(list, []string{"spiel"})
	if got := x.results("GetSubsearchResultSet", glib.NewVariantStrv(prev), glib.NewVariantStrv([]string{"spiel", "nord"})); !slices.Equal(got, []string{"Spielgruppe Nord"}) {
		t.Errorf("subsearch results %q, want only Spielgruppe Nord", got)
	}
	if got := x.results("GetInitialResultSet", glib.NewVariantStrv([]string{"anna"})); len(got) != 0 {
		t.Errorf("a username found %q, want nothing", got)
	}
}

func TestResultMetasOverTheBus(t *testing.T) {
	x := newFixture(t)
	x.mu.Lock()
	x.shown, x.connected = Shown{Host: long.Host, Port: long.Port, Username: long.Username, Name: long.Label}, true
	x.mu.Unlock()
	gone := id(settings.ServerEntry{Host: "gone.example", Port: 1})
	got := x.metas(id(long), gone, id(north))
	want := []map[string]string{
		{"id": id(long), "name": long.Label, "description": "Connected · Show window", "gicon": "network-server"},
		{"id": id(north), "name": north.Label, "description": "Switch, disconnects “Donnerstagsrunde Brettspiele und Rollenspiele” · mumble.example.net:64740", "gicon": "network-server"},
	}
	if len(got) != len(want) {
		t.Fatalf("metas %v, want %v (a connection that is no longer saved is left out)", got, want)
	}
	for i := range want {
		for k, v := range want[i] {
			if got[i][k] != v {
				t.Errorf("meta %d %s = %q, want %q", i, k, got[i][k], v)
			}
		}
	}
}

func TestActivateAndLaunchOverTheBus(t *testing.T) {
	x := newFixture(t)
	x.call("ActivateResult", glib.NewVariantString(id(north)), glib.NewVariantStrv([]string{"nord"}), glib.NewVariantUint32(1))
	// The list changed after the search: the result no longer names a
	// saved connection.
	x.mu.Lock()
	x.servers = []settings.ServerEntry{gameNight}
	x.mu.Unlock()
	x.call("ActivateResult", glib.NewVariantString(id(north)), glib.NewVariantStrv([]string{"nord"}), glib.NewVariantUint32(2))
	x.call("LaunchSearch", glib.NewVariantStrv([]string{"nord"}), glib.NewVariantUint32(3))
	// The reply goes out before the provider acts on the call: wait until
	// the main loop has finished handling it.
	onMain(func() {})
	x.mu.Lock()
	defer x.mu.Unlock()
	if !slices.Equal(x.activated, []string{"Spielgruppe Nord", "-"}) || x.launched != 1 {
		t.Errorf("activated %q, launched %d; want Spielgruppe Nord, then one not saved, and one launch", x.activated, x.launched)
	}
	if x.holds != 0 || x.maxHolds != 1 || x.released != 3 {
		t.Errorf("holds %d (max %d, released %d): want each call held once and released", x.holds, x.maxHolds, x.released)
	}
}

// lockedBuffer collects log output from any goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Search terms are the user's input: no log line carries them, at any
// level, whatever the call.
func TestSearchTermsAreNotLogged(t *testing.T) {
	x := newFixture(t)
	var out lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	const term = "secretterm"
	terms := glib.NewVariantStrv([]string{term})
	x.call("GetInitialResultSet", terms)
	x.call("GetSubsearchResultSet", glib.NewVariantStrv(nil), terms)
	x.call("GetResultMetas", glib.NewVariantStrv([]string{term}))
	x.call("ActivateResult", glib.NewVariantString(term), terms, glib.NewVariantUint32(1))
	x.call("LaunchSearch", terms, glib.NewVariantUint32(2))
	onMain(func() {}) // everything the calls queued has run
	if strings.Contains(out.String(), term) {
		t.Errorf("a log line carries the search term:\n%s", out.String())
	}
}
