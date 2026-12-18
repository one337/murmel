// Package testguard keeps test programs off the desktop session of the
// person running them. A test program that links GTK, GIO or libadwaita
// calls Check first in its TestMain: it stops when the environment would
// let GTK open windows on the running desktop, talk to its session bus or
// to its portals. tools/verify.sh sets an environment that passes. It also
// gives every test GTK's own input method, whatever the person uses.
package testguard

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Check stops the test program when its environment reaches the desktop
// session (see Problems). Before GTK starts it selects GTK's built-in input
// method: the desktop's (IBus, for example) can keep every text view alive
// that was ever shown, which hides what happens when one is freed.
func Check() {
	if err := os.Setenv("GTK_IM_MODULE", "gtk-im-context-simple"); err != nil {
		fmt.Fprintf(os.Stderr, "testguard: %v\n", err)
		os.Exit(2)
	}
	problems := Problems(os.Getenv)
	if len(problems) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "testguard: these tests would reach your desktop session:\n")
	for _, p := range problems {
		fmt.Fprintf(os.Stderr, "  - %s\n", p)
	}
	fmt.Fprintf(os.Stderr, "Run them with tools/verify.sh, or with the environment it sets for go test: "+
		"WAYLAND_DISPLAY and DISPLAY unset, DBUS_SESSION_BUS_ADDRESS=disabled: (or a bus of the test's own), "+
		"GDK_BACKEND=x11 and GDK_DEBUG=no-portals, under xvfb-run.\n")
	os.Exit(2)
}

// Problems lists what in the environment (getenv) lets a test reach the
// desktop session; none means the tests may run:
//   - no session bus address (GLib would look for the desktop's bus), or
//     one in /run/user/ or an abstract one: only "disabled:" or a socket
//     elsewhere (a bus the tests start themselves) is allowed;
//   - WAYLAND_DISPLAY set: GTK would open its windows on the desktop;
//   - DISPLAY below :10, where desktops run their X servers (test servers
//     use higher numbers);
//   - GDK_DEBUG without no-portals: GTK would use the desktop's portals.
func Problems(getenv func(string) string) []string {
	var out []string
	switch bus := getenv("DBUS_SESSION_BUS_ADDRESS"); {
	case bus == "":
		out = append(out, "DBUS_SESSION_BUS_ADDRESS is not set")
	case bus == "disabled:":
	case strings.Contains(bus, "/run/user/") || strings.Contains(bus, "abstract=") || !strings.HasPrefix(bus, "unix:path="):
		out = append(out, "DBUS_SESSION_BUS_ADDRESS is a desktop session bus: "+bus)
	}
	if w := getenv("WAYLAND_DISPLAY"); w != "" {
		out = append(out, "WAYLAND_DISPLAY is set: "+w)
	}
	if d := getenv("DISPLAY"); d != "" && desktopDisplay(d) {
		out = append(out, "DISPLAY is a desktop display: "+d)
	}
	if !hasFlag(getenv("GDK_DEBUG"), "no-portals") {
		out = append(out, "GDK_DEBUG does not contain no-portals")
	}
	return out
}

// desktopDisplay reports whether an X display name ("host:N.S") is one a
// desktop uses (N below 10) or cannot be read.
func desktopDisplay(d string) bool {
	i := strings.LastIndex(d, ":")
	if i < 0 {
		return true
	}
	num := d[i+1:]
	if j := strings.Index(num, "."); j >= 0 {
		num = num[:j]
	}
	n, err := strconv.Atoi(num)
	return err != nil || n < 10
}

// hasFlag reports whether a GDK_DEBUG-style list (separated by commas,
// colons or spaces) holds flag.
func hasFlag(list, flag string) bool {
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ':' || r == ' ' }) {
		if f == flag {
			return true
		}
	}
	return false
}
