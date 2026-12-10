// Package bustest starts message buses of their own for tests.
package bustest

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// guard runs a dbus-daemon command line in a shell that stops the bus as
// soon as its input closes. The test program holds that input open; the
// kernel closes it when the program ends in any way, also when it is
// killed after a time-out (dbus-daemon drops a parent-death signal).
const guard = `"$0" "$@" & bus=$!; cat >/dev/null; kill "$bus"; wait "$bus"`

// Start starts a session bus for the test and returns its address; the
// bus and its folder go when the test ends. Only the services in
// serviceDir can be started on it (none when ""). Without dbus-daemon the
// test is skipped, except in CI, where it fails.
//
// The bus lives in a short folder of its own below /tmp, not in
// t.TempDir: its socket lies there, and below a long TMPDIR the socket's
// path would pass the limit of 108 bytes.
func Start(t testing.TB, serviceDir string) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("dbus-daemon is needed")
		}
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("/tmp", "murmel-bus-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	conf := filepath.Join(dir, "session.conf")
	// No standard service directories: only serviceDir can be started.
	services := ""
	if serviceDir != "" {
		services = "<servicedir>" + serviceDir + "</servicedir>"
	}
	err = os.WriteFile(conf, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:dir=`+dir+`</listen>
  <auth>EXTERNAL</auth>
  `+services+`
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", guard, daemon, "--config-file="+conf, "--nofork", "--print-address=1") //nolint:gosec // a fixed script running the dbus-daemon found on PATH with the configuration written above
	cmd.Env = []string{"HOME=" + dir}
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
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	line := make(chan string, 1)
	go func() {
		l, _ := bufio.NewReader(stdout).ReadString('\n')
		line <- strings.TrimSpace(l)
	}()
	select {
	case addr := <-line:
		if addr == "" {
			t.Fatal("dbus-daemon printed no address")
		}
		return addr
	case <-time.After(10 * time.Second):
		t.Fatal("dbus-daemon did not start")
	}
	return ""
}
