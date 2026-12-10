package bustest

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A test program that is killed (as on a time-out) takes its message bus
// with it: no dbus-daemon is left running.
func TestBusEndsOnAbort(t *testing.T) {
	if os.Getenv("BUSTEST_CHILD") == "1" {
		addr := Start(t, "")
		if _, err := os.Stdout.WriteString("BUS " + addr + "\n"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute) // until the parent kills this program
		return
	}
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon not installed")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestBusEndsOnAbort$") //nolint:gosec // runs this test program itself again
	// A short folder: the bus socket's path must stay below the limit of
	// 108 bytes.
	tmp, err := os.MkdirTemp("", "bus")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	cmd.Env = append(os.Environ(), "BUSTEST_CHILD=1", "TMPDIR="+tmp)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if a, ok := strings.CutPrefix(sc.Text(), "BUS "); ok {
				addr <- a
				return
			}
		}
		close(addr)
	}()
	var a string
	select {
	case a = <-addr:
	case <-time.After(20 * time.Second):
		t.Fatal("the child started no bus")
	}
	busDir := folder(a)
	// The killed child cannot remove its bus folder itself.
	t.Cleanup(func() { _ = os.RemoveAll(busDir) })
	pid := busDaemon(t, busDir)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	for deadline := time.Now().Add(5 * time.Second); daemonRuns(pid); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("dbus-daemon %d still runs after its test program was killed", pid)
		}
	}
}

// busDaemon finds the dbus-daemon whose configuration lies in dir.
func busDaemon(t *testing.T, dir string) int {
	t.Helper()
	want := "--config-file=" + filepath.Join(dir, "session.conf")
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		data, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(data), want) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(p))); err == nil {
			return pid
		}
	}
	t.Fatalf("no dbus-daemon with %s", want)
	return 0
}

// daemonRuns reports whether process pid exists and has not ended.
func daemonRuns(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	// pid (comm) state …
	_, rest, ok := strings.Cut(string(data), ") ")
	return ok && !strings.HasPrefix(rest, "Z")
}

// A test's bus folder goes with the test.
func TestBusFolderIsRemoved(t *testing.T) {
	var dir string
	t.Run("bus", func(t *testing.T) {
		addr := Start(t, "")
		dir = folder(addr)
		if _, err := os.Stat(filepath.Join(dir, "session.conf")); err != nil {
			t.Fatalf("no bus folder: %v", err)
		}
	})
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s is left after the test (%v)", dir, err)
	}
}

// folder returns the folder of the bus at addr (unix:path=<folder>/dbus-…),
// where its configuration lies too.
func folder(addr string) string {
	path, _, _ := strings.Cut(strings.TrimPrefix(addr, "unix:path="), ",")
	return filepath.Dir(path)
}
