package secrets

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/ui/bustest"
)

// lockedServiceXML is as much of the Secret Service API as libsecret needs
// from a locked keyring.
const lockedServiceXML = `<node>
<interface name="org.freedesktop.Secret.Service">
  <method name="OpenSession"><arg type="s" direction="in"/><arg type="v" direction="in"/><arg type="v" direction="out"/><arg type="o" direction="out"/></method>
  <method name="ReadAlias"><arg type="s" direction="in"/><arg type="o" direction="out"/></method>
  <method name="SearchItems"><arg type="a{ss}" direction="in"/><arg type="ao" direction="out"/><arg type="ao" direction="out"/></method>
  <method name="Unlock"><arg type="ao" direction="in"/><arg type="ao" direction="out"/><arg type="o" direction="out"/></method>
</interface>
<interface name="org.freedesktop.Secret.Prompt">
  <method name="Prompt"><arg type="s" direction="in"/></method>
</interface>
<interface name="org.freedesktop.DBus.Properties">
  <method name="GetAll"><arg type="s" direction="in"/><arg type="a{sv}" direction="out"/></method>
</interface>
</node>`

const (
	secretsPath    = "/org/freedesktop/secrets"
	collectionPath = secretsPath + "/collection/login"
	itemPath       = collectionPath + "/1"
	promptPath     = secretsPath + "/prompt/1"
	propertiesName = "org.freedesktop.DBus.Properties"
)

// lockedService runs a locked keyring on the session bus until it is
// killed. MURMEL_LOCKED_SHOWS: it lists the matching secret as locked (else
// it finds nothing, as some services do while locked); MURMEL_LOCKED_OPENS:
// the user unlocks it when asked (and then it is empty), else refuses;
// MURMEL_LOCKED_ELSEWHERE: only the secret is locked, in another keyring.
// Every request that would change something ends it.
func lockedService() int {
	shows, opens, locked := os.Getenv("MURMEL_LOCKED_SHOWS") != "", os.Getenv("MURMEL_LOCKED_OPENS") != "", true
	elsewhere := os.Getenv("MURMEL_LOCKED_ELSEWHERE") != ""
	ctx := context.Background()
	conn, err := gio.NewDBusConnectionForAddressSync(ctx, os.Getenv("DBUS_SESSION_BUS_ADDRESS"),
		gio.DBusConnectionFlagsAuthenticationClient|gio.DBusConnectionFlagsMessageBusConnection, nil)
	if err != nil {
		return 3
	}
	node, err := gio.NewDBusNodeInfoForXML(lockedServiceXML)
	if err != nil {
		return 3
	}
	tuple := func(v ...*glib.Variant) *glib.Variant { return glib.NewVariantTuple(v) }
	call := func(_ *gio.DBusConnection, _, path, _, method string, params *glib.Variant, inv *gio.DBusMethodInvocation) {
		switch method {
		case "OpenSession":
			if params.ChildValue(0).String() != "plain" {
				inv.ReturnDBusError("org.freedesktop.DBus.Error.NotSupported", "plain only")
				return
			}
			inv.ReturnValue(tuple(glib.NewVariantVariant(glib.NewVariantString("")), glib.NewVariantObjectPath(secretsPath+"/session/1")))
		case "ReadAlias":
			inv.ReturnValue(tuple(glib.NewVariantObjectPath(collectionPath)))
		case "SearchItems":
			var found []string
			if shows && locked {
				found = []string{itemPath}
			}
			inv.ReturnValue(tuple(glib.NewVariantObjv(nil), glib.NewVariantObjv(found)))
		case "Unlock":
			inv.ReturnValue(tuple(glib.NewVariantObjv(nil), glib.NewVariantObjectPath(promptPath)))
		case "GetAll": // the bindings cannot answer for a declared property
			var props []*glib.Variant
			for name, value := range map[string]*glib.Variant{
				"Collections": glib.NewVariantObjv([]string{collectionPath}),
				"Items":       glib.NewVariantObjv(nil),
				"Label":       glib.NewVariantString("Login"),
				"Locked":      glib.NewVariantBoolean(locked && (!elsewhere || path != collectionPath)),
				"Attributes":  glib.NewVariantArray(glib.NewVariantType("{ss}"), nil),
			} {
				props = append(props, glib.NewVariantDictEntry(glib.NewVariantString(name), glib.NewVariantVariant(value)))
			}
			inv.ReturnValue(tuple(glib.NewVariantArray(glib.NewVariantType("{sv}"), props)))
		case "Prompt":
			_, _ = os.Stdout.WriteString("prompt\n")
			inv.ReturnValue(nil)
			var unlocked []string
			if opens {
				locked = false
				unlocked = []string{collectionPath}
			}
			_ = conn.EmitSignal("", promptPath, "org.freedesktop.Secret.Prompt", "Completed",
				tuple(glib.NewVariantBoolean(!opens), glib.NewVariantVariant(glib.NewVariantObjv(unlocked))))
		}
	}
	for _, o := range [][2]string{
		{secretsPath, "org.freedesktop.Secret.Service"}, {promptPath, "org.freedesktop.Secret.Prompt"},
		{secretsPath, propertiesName}, {collectionPath, propertiesName}, {itemPath, propertiesName}, {promptPath, propertiesName},
	} {
		if _, err := conn.RegisterObjectWithClosures2(o[0], node.LookupInterface(o[1]), call, func() {}, func() {}); err != nil {
			return 3
		}
	}
	if _, err := conn.CallSync(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName",
		tuple(glib.NewVariantString(secretServiceName), glib.NewVariantUint32(4)), nil, gio.DBusCallFlagsNone, 5000); err != nil {
		return 3
	}
	_, _ = os.Stdout.WriteString("ready\n")
	glib.NewMainLoop(nil, false).Run()
	return 0
}

// startLocked starts a lockedService on a bus of its own; asked counts how
// often it asked the user.
func startLocked(t *testing.T, env ...string) (addr string, asked func() int) {
	t.Helper()
	addr = bustest.Start(t, "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append([]string{helperEnv + "=locked-service", "HOME=" + t.TempDir(), "GDK_DEBUG=no-portals", "DBUS_SESSION_BUS_ADDRESS=" + addr}, env...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(out)
	if !sc.Scan() || sc.Text() != "ready" {
		_ = cmd.Process.Kill()
		t.Fatalf("the service did not start: %q, %v", sc.Text(), cmd.Wait())
	}
	ended := false
	asked = func() (n int) {
		ended = true
		_ = cmd.Process.Kill()
		for sc.Scan() {
			n++
		}
		_ = cmd.Wait()
		return n
	}
	t.Cleanup(func() {
		if !ended {
			asked()
		}
	})
	return addr, asked
}

// While the keyring stays locked, nothing reads as "no password": neither
// from a service that tells of a locked secret nor from one that finds
// nothing then. Writing and removing change nothing and say why.
func TestLockedKeyringIsRefused(t *testing.T) {
	for _, shows := range []string{"", "1"} {
		addr, asked := startLocked(t, "MURMEL_LOCKED_SHOWS="+shows)
		got := runHelper(t, "locked", "DBUS_SESSION_BUS_ADDRESS="+addr, "SECRET_BACKEND=service")
		for _, call := range []string{"unlock", "lookup", "channels", "save", "delete", "save channels", "remove channels"} {
			if r, ok := got[call]; !ok || r.Err == "" || r.Kind != Refused {
				t.Errorf("lists locked secrets %q, %s: %+v (reported %v), want Refused", shows, call, r, ok)
			}
		}
		// Reading asks only where a locked secret is known.
		want := 5
		if shows != "" {
			want += 2
		}
		if n := asked(); n != want {
			t.Errorf("lists locked secrets %q: asked the user %d times, want %d", shows, n, want)
		}
	}
}

// A secret locked in another keyring than the default one is not taken for
// none either, and removing it is not reported as done.
func TestSecretLockedElsewhereIsRefused(t *testing.T) {
	addr, _ := startLocked(t, "MURMEL_LOCKED_SHOWS=1", "MURMEL_LOCKED_ELSEWHERE=1")
	got := runHelper(t, "locked", "DBUS_SESSION_BUS_ADDRESS="+addr, "SECRET_BACKEND=service")
	if r := got["unlock"]; r.Err != "" {
		t.Errorf("unlock: %+v, want no failure: the default keyring is open", r)
	}
	for _, call := range []string{"lookup", "channels", "delete", "remove channels"} {
		if r, ok := got[call]; !ok || r.Err == "" || r.Kind != Refused {
			t.Errorf("%s: %+v (reported %v), want Refused", call, r, ok)
		}
	}
}

// Once the user has unlocked the keyring, nothing found is no password.
func TestUnlockedKeyringIsRead(t *testing.T) {
	addr, asked := startLocked(t, "MURMEL_LOCKED_OPENS=1")
	got := runHelper(t, "unlock", "DBUS_SESSION_BUS_ADDRESS="+addr, "SECRET_BACKEND=service")
	for _, call := range []string{"unlock", "lookup", "delete", "unlock again"} {
		if r, ok := got[call]; !ok || r.Err != "" || r.Got != "" {
			t.Errorf("%s: %+v (reported %v)", call, r, ok)
		}
	}
	if n := asked(); n != 1 {
		t.Errorf("asked the user %d times, want once", n)
	}
}

// A locked keyring stops both moves before anything changes, and a
// forgotten account stays in a file left from before as well.
func TestManagerLockedKeyringChangesNothing(t *testing.T) {
	kr, f := newMemKeyring(), fileWithTwo(t)
	kr.locked = true // reads are not marked as failing: Unlock alone must stop it
	before, _ := os.ReadFile(f.Path())
	m := settled(t, NewManager(kr, f, detected(InKeyring), func() {}))
	if err := m.Unlock(); KindOf(err) != Refused {
		t.Errorf("Unlock: %v", err)
	}
	if err := m.MoveToKeyring(); KindOf(err) != Refused || kr.has(k) != "" {
		t.Errorf("MoveToKeyring: %v, keyring has %q", err, kr.has(k))
	}
	third := Key{Host: "three.invalid", Port: 3, Username: "c"}
	if err := m.ChooseFile([]Key{third}); KindOf(err) != Refused || m.File().Fixed {
		t.Errorf("ChooseFile: %v, file chosen %v", err, m.File().Fixed)
	}
	kr.failDelete = refused()
	if err := m.Delete(k); KindOf(err) != Refused {
		t.Errorf("Delete: %v", err)
	}
	if after, _ := os.ReadFile(f.Path()); !slices.Equal(after, before) {
		t.Error("the file changed")
	}

	empty := newTestFile(t)
	m = settled(t, NewManager(kr, empty, detected(InKeyring), func() {}))
	if err := m.ChooseFile([]Key{third}); KindOf(err) != Refused || empty.Exists() {
		t.Errorf("ChooseFile without a file: %v, file there %v", err, empty.Exists())
	}

	// Without a keyring in use there is nothing to unlock.
	for _, m := range []*Manager{NewManager(kr, nil, detected(NoKeyring), func() {}), Open("file", kr, f, detected(InKeyring), func() {})} {
		if err := settled(t, m).Unlock(); err != nil {
			t.Errorf("state %v: Unlock: %v", m.State(), err)
		}
	}
}
