// Package atspitest lets a test ask its own widgets over AT-SPI, the
// interface screen readers use: the test runs again in a process of its
// own whose GTK talks to an accessibility bus of the test's own.
package atspitest

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/ui/bustest"
)

const (
	ownBusEnv = "MURMEL_TEST_OWN_ATSPI_BUS"
	registryd = "/usr/libexec/at-spi2-registryd"
)

// Own reports whether this run of the test named name is the one with an
// accessibility bus of its own. Otherwise it starts that bus, runs the
// test again in a process of its own, fails unless that run passed and
// returns false: the caller returns then. A process finds its
// accessibility bus once, so the bus must be there when it starts.
func Own(t *testing.T, name string) bool {
	t.Helper()
	if os.Getenv(ownBusEnv) != "" {
		return true
	}
	// Like bustest: without the registry (package at-spi2-core) the test
	// is skipped, except in CI, where it fails.
	if _, err := os.Stat(registryd); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("the accessibility registry %s is needed (package at-spi2-core)", registryd)
		}
		t.Skipf("no accessibility registry (%s)", registryd)
	}
	addr := bustest.Start(t, "")
	// The registry, as in every desktop session: GTK announces its
	// windows to it.
	registry := exec.Command(registryd, "--use-gnome-session=0")
	registry.Env = append(os.Environ(), "AT_SPI_BUS_ADDRESS="+addr, "DBUS_SESSION_BUS_ADDRESS="+addr)
	if err := registry.Start(); err != nil {
		t.Fatalf("accessibility registry: %v", err)
	}
	t.Cleanup(func() { _ = registry.Process.Kill(); _ = registry.Wait() })
	waitForRegistry(t, addr)
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.count=1") //nolint:gosec // runs this test program itself again
	cmd.Env = append(os.Environ(), ownBusEnv+"=1", "AT_SPI_BUS_ADDRESS="+addr, "GTK_A11Y=atspi")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: "+name) {
		t.Fatalf("the test with its own accessibility bus failed (%v):\n%s", err, out)
	}
	return false
}

// waitForRegistry waits until the registry owns its name on the bus at
// addr: GTK announces itself to it once, at its start.
func waitForRegistry(t *testing.T, addr string) {
	t.Helper()
	conn, err := gio.NewDBusConnectionForAddressSync(context.Background(), addr,
		gio.DBusConnectionFlagsAuthenticationClient|gio.DBusConnectionFlagsMessageBusConnection, nil)
	if err != nil {
		t.Fatalf("accessibility bus: %v", err)
	}
	defer func() { _ = conn.CloseSync(context.Background()) }()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		reply, err := conn.CallSync(context.Background(), "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
			"NameHasOwner", glib.NewVariantTuple([]*glib.Variant{glib.NewVariantString("org.a11y.atspi.Registry")}),
			nil, gio.DBusCallFlagsNone, 5000)
		if err == nil && reply.ChildValue(0).Boolean() {
			return
		}
	}
	t.Fatal("the accessibility registry did not start")
}

// Node is an accessible object on the bus. Its methods block on the bus:
// call them off the main loop, which answers them.
type Node struct {
	conn *gio.DBusConnection
	bus  string
	path string
}

const (
	accessibleIface = "org.a11y.atspi.Accessible"
	rootPath        = "/org/a11y/atspi/accessible/root"
	// Bits of AT-SPI's state set.
	stateChecked = 4
	stateShowing = 25
	stateVisible = 30
)

// Root returns the root of this process's accessible objects.
func Root(t *testing.T) Node {
	t.Helper()
	conn, err := gio.NewDBusConnectionForAddressSync(context.Background(), os.Getenv("AT_SPI_BUS_ADDRESS"),
		gio.DBusConnectionFlagsAuthenticationClient|gio.DBusConnectionFlagsMessageBusConnection, nil)
	if err != nil {
		t.Fatalf("accessibility bus: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseSync(context.Background()) })
	// Like a screen reader, ask the registry for the applications: GTK is
	// listed once it has announced itself, and only then is its tree ready.
	registry := Node{conn: conn, bus: "org.a11y.atspi.Registry", path: rootPath}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for _, app := range registry.Children() {
			if app.bus != conn.UniqueName() {
				return app
			}
		}
	}
	t.Fatal("no accessible root of this process on the accessibility bus")
	return Node{}
}

func (n Node) call(iface, method string, args *glib.Variant) (*glib.Variant, error) {
	return n.conn.CallSync(context.Background(), n.bus, n.path, iface, method, args, nil, gio.DBusCallFlagsNone, 5000)
}

// Name is the accessible name ("" when the bus does not answer).
func (n Node) Name() string {
	v, err := n.call("org.freedesktop.DBus.Properties", "Get",
		glib.NewVariantTuple([]*glib.Variant{glib.NewVariantString(accessibleIface), glib.NewVariantString("Name")}))
	if err != nil {
		return ""
	}
	return v.ChildValue(0).Variant().String()
}

// Description is the accessible description ("" when the bus does not
// answer).
func (n Node) Description() string {
	v, err := n.call("org.freedesktop.DBus.Properties", "Get",
		glib.NewVariantTuple([]*glib.Variant{glib.NewVariantString(accessibleIface), glib.NewVariantString("Description")}))
	if err != nil {
		return ""
	}
	return v.ChildValue(0).Variant().String()
}

// Role is the role's name, as screen readers read it ("list item").
func (n Node) Role() string {
	v, err := n.call(accessibleIface, "GetRoleName", nil)
	if err != nil {
		return ""
	}
	return v.ChildValue(0).String()
}

// Children are the object's children.
func (n Node) Children() []Node {
	v, err := n.call(accessibleIface, "GetChildren", nil)
	if err != nil {
		return nil
	}
	list := v.ChildValue(0)
	out := make([]Node, 0, list.NChildren())
	for i := range list.NChildren() {
		c := list.ChildValue(i)
		out = append(out, Node{conn: n.conn, bus: c.ChildValue(0).String(), path: c.ChildValue(1).String()})
	}
	return out
}

// Showing reports AT-SPI's showing and visible states: both are what a
// screen reader takes for "on screen".
func (n Node) Showing() bool { return n.has(stateShowing) && n.has(stateVisible) }

// Checked reports AT-SPI's checked state.
func (n Node) Checked() bool { return n.has(stateChecked) }

// has reports whether the object has the state, one of the first 32.
func (n Node) has(state uint) bool {
	v, err := n.call(accessibleIface, "GetState", nil)
	if err != nil {
		return false
	}
	set := v.ChildValue(0)
	return set.NChildren() > 0 && set.ChildValue(0).Uint32()&(1<<state) != 0
}

// Actions are the names of the actions the object offers, in order: a
// screen reader's default action is the first.
func (n Node) Actions() []string {
	v, err := n.call("org.a11y.atspi.Action", "GetActions", nil)
	if err != nil {
		return nil
	}
	list := v.ChildValue(0)
	out := make([]string, 0, list.NChildren())
	for i := range list.NChildren() {
		out = append(out, list.ChildValue(i).ChildValue(0).String())
	}
	return out
}

// DoAction runs the action at index i, as a screen reader does.
func (n Node) DoAction(i int32) error {
	_, err := n.call("org.a11y.atspi.Action", "DoAction", glib.NewVariantTuple([]*glib.Variant{glib.NewVariantInt32(i)}))
	return err
}

// Find returns every object below n with this name and role (any role
// when role is "").
func (n Node) Find(role, name string) []Node {
	var out []Node
	for _, c := range n.Children() {
		if c.Name() == name && (role == "" || c.Role() == role) {
			out = append(out, c)
		}
		out = append(out, c.Find(role, name)...)
	}
	return out
}

// Announcements listens to what the process asks screen readers to say.
// The returned function gives the texts so far.
func (n Node) Announcements(t *testing.T) func() []string {
	t.Helper()
	var (
		mu    sync.Mutex
		texts []string
	)
	n.conn.SignalSubscribe(n.bus, "org.a11y.atspi.Event.Object", "Announcement", "", "", gio.DBusSignalFlagsNone,
		func(_ *gio.DBusConnection, _, _, _, _ string, args *glib.Variant) {
			mu.Lock()
			defer mu.Unlock()
			texts = append(texts, args.ChildValue(3).Variant().String())
		})
	// GTK only sends events somebody registered for.
	registry := Node{conn: n.conn, bus: "org.a11y.atspi.Registry", path: "/org/a11y/atspi/registry"}
	if _, err := registry.call("org.a11y.atspi.Registry", "RegisterEvent", glib.NewVariantTuple([]*glib.Variant{
		glib.NewVariantString("object:announcement"), glib.NewVariantStrv(nil), glib.NewVariantString("")})); err != nil {
		t.Fatalf("listening to announcements: %v", err)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(texts)
	}
}
