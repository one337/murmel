package secretstest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// deadPID is an ID no process can have: above the kernel's limit.
func deadPID(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile("/proc/sys/kernel/pid_max")
	if err != nil {
		t.Skip("no /proc:", err)
	}
	max, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return max + 1
}

// leftover makes a directory named like Isolate's for pid in tmp, with
// the given files.
func leftover(t *testing.T, tmp string, pid int, files ...string) string {
	t.Helper()
	dir, err := os.MkdirTemp(tmp, prefix+strconv.Itoa(pid)+"-")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Directories of ended test programs go; those of running ones, those
// holding anything but the keyring file and foreign names stay.
func TestLeftoversOfEndedRunsAreRemoved(t *testing.T) {
	tmp := t.TempDir()
	dead := deadPID(t)
	gone := []string{
		leftover(t, tmp, dead, keyringName),
		leftover(t, tmp, dead),
	}
	kept := []string{
		leftover(t, tmp, os.Getpid(), keyringName),
		leftover(t, tmp, dead, keyringName, "other"),
		leftover(t, tmp, dead, "other"),
	}
	linked := leftover(t, tmp, dead)
	if err := os.Symlink(t.TempDir(), filepath.Join(linked, keyringName)); err != nil {
		t.Fatal(err)
	}
	kept = append(kept, linked)
	foreign := filepath.Join(tmp, "murmel-secrets-test-1234567")
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	kept = append(kept, foreign)

	removeLeftovers(tmp)
	for _, d := range gone {
		if exists(d) {
			t.Errorf("%s was left", filepath.Base(d))
		}
	}
	for _, d := range kept {
		if !exists(d) {
			t.Errorf("%s was removed", filepath.Base(d))
		}
	}
}

// A directory older than the process that now has its ID was made by an
// earlier process with that ID: it goes.
func TestLeftoverOfAReusedIDIsRemoved(t *testing.T) {
	tmp := t.TempDir()
	dir := leftover(t, tmp, os.Getpid(), keyringName)
	started, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	before := started.Add(-time.Hour)
	if err := os.Chtimes(dir, before, before); err != nil {
		t.Fatal(err)
	}
	removeLeftovers(tmp)
	if exists(dir) {
		t.Fatal("the directory of an earlier process with the same ID was left")
	}
}

func TestDirectoryNameCarriesTheProcessID(t *testing.T) {
	if want := prefix + strconv.Itoa(os.Getpid()) + "-"; pattern() != want {
		t.Fatalf("pattern %q, want %q", pattern(), want)
	}
}

// When Isolate gives up, its directory goes before the program ends.
func TestFailRemovesTheDirectory(t *testing.T) {
	if os.Getenv("SECRETSTEST_FAIL_CHILD") == "1" {
		dir, err := os.MkdirTemp("", pattern())
		if err != nil {
			os.Exit(2)
		}
		created = dir
		fail(os.ErrInvalid)
	}
	tmp := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestFailRemovesTheDirectory$") //nolint:gosec // runs this test program itself again
	cmd.Env = append(os.Environ(), "SECRETSTEST_FAIL_CHILD=1", "TMPDIR="+tmp)
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("child ended with %v, want exit status 1", err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, prefix+"*")); len(left) != 0 {
		t.Fatalf("left after fail: %v", left)
	}
}
