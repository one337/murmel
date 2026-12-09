// Package secretstest keeps tests away from the desktop keyring.
//
// Every test program that links libsecret calls Isolate from its TestMain
// before any test runs (a test in this package checks that). Isolate
// takes away the session bus and points libsecret at a throwaway file, so
// no code path a test reaches can read or change the user's keyring, even
// when the tests run in a normal desktop session.
package secretstest

/*
#include <stdlib.h>
#include <unistd.h>
*/
import "C"

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

// prefix starts the name of the throwaway directory; the ID of the test
// process follows, so a later run can tell the directories that ended
// test programs left behind.
const prefix = "murmel-secrets-test-"

// keyringName is the only file Isolate's directory ever holds.
const keyringName = "test.keyring"

// file is the file libsecret uses while isolated.
var file string

// created is the throwaway directory, once made.
var created string

// File returns the file libsecret writes to after Isolate.
func File() string { return file }

// unset are variables that could lead GLib or libsecret elsewhere.
var unset = []string{"DBUS_STARTER_ADDRESS", "DBUS_STARTER_BUS_TYPE", "SNAP_NAME"}

// Isolate sets up the process environment and returns a function that
// removes the throwaway directory. It ends the program when the
// environment cannot be set up: the tests must not run then.
//
// A test program that ends early (timeout, panic, signal) cannot remove
// its directory; Isolate removes such leftovers of earlier runs first.
func Isolate() (cleanup func()) {
	removeLeftovers(os.TempDir())
	dir, err := os.MkdirTemp("", pattern())
	if err != nil {
		fail(err)
	}
	created = dir
	file = filepath.Join(dir, keyringName)
	set := map[string]string{
		// No session bus: neither the Secret Service nor the Secret
		// portal can be reached, and nothing is started on the desktop's
		// bus. GLib does not fall back to $XDG_RUNTIME_DIR/bus for it.
		"DBUS_SESSION_BUS_ADDRESS": "disabled:",
		// Any libsecret call goes to libsecret's own file backend, with
		// a file in dir and a fixed key instead of one from a portal.
		"SECRET_BACKEND":            "file",
		"SECRET_FILE_TEST_PATH":     file,
		"SECRET_FILE_TEST_PASSWORD": "test only",
	}
	for k, v := range set {
		if err := os.Setenv(k, v); err != nil {
			fail(err)
		}
	}
	for _, k := range unset {
		if err := os.Unsetenv(k); err != nil {
			fail(err)
		}
	}
	// libsecret reads the C environment: make sure it sees the same.
	for k, v := range set {
		if got := cgetenv(k); got != v {
			fail(fmt.Errorf("%s is %q for C code, want %q", k, got, v))
		}
	}
	for _, k := range unset {
		if got := cgetenv(k); got != "" {
			fail(fmt.Errorf("%s is still set for C code", k))
		}
	}
	return func() { _ = os.RemoveAll(dir) }
}

// pattern is the os.MkdirTemp pattern of this process's directory.
func pattern() string { return prefix + strconv.Itoa(os.Getpid()) + "-" }

// removeLeftovers removes the directories in tmp that test programs which
// have ended left behind: named after a process that no longer runs (or
// whose ID now belongs to a process started after the directory was
// made), holding nothing but the keyring file. Anything else stays.
func removeLeftovers(tmp string) {
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !e.IsDir() {
			continue
		}
		id, _, ok := strings.Cut(rest, "-")
		pid, err := strconv.Atoi(id)
		if !ok || err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join(tmp, e.Name())
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || ownerRuns(pid, info.ModTime()) {
			continue
		}
		removeIfOnlyKeyring(dir)
	}
}

// ownerRuns reports whether process pid runs and may have made a
// directory last changed at changed. When it cannot tell, it says yes.
func ownerRuns(pid int, changed time.Time) bool {
	started, err := processStart(pid)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	// The start time is known to the second only.
	return !started.After(changed.Add(time.Second))
}

// processStart is when process pid started, from /proc.
func processStart(pid int) (time.Time, error) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return time.Time{}, err
	}
	// The fields after the command name, which ends with the last ')':
	// state is field 3, the start time (clock ticks since boot) field 22.
	i := bytes.LastIndexByte(stat, ')')
	fields := strings.Fields(string(stat[i+1:]))
	if i < 0 || len(fields) < 20 {
		return time.Time{}, fmt.Errorf("process %d: unexpected stat %q", pid, stat)
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	boot, err := bootTime()
	if err != nil {
		return time.Time{}, err
	}
	hz := int64(C.sysconf(C._SC_CLK_TCK))
	if hz <= 0 {
		return time.Time{}, errors.New("no clock tick rate")
	}
	return boot.Add(time.Duration(ticks) * time.Second / time.Duration(hz)), nil
}

// bootTime is when the system started, from /proc/stat.
func bootTime() (time.Time, error) {
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	for line := range strings.Lines(string(stat)) {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, err
			}
			return time.Unix(sec, 0), nil
		}
	}
	return time.Time{}, errors.New("no btime in /proc/stat")
}

// removeIfOnlyKeyring removes dir when it is empty or holds only the
// keyring file as a regular file.
func removeIfOnlyKeyring(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() != keyringName || !e.Type().IsRegular() {
			return
		}
	}
	if len(entries) == 1 {
		if err := os.Remove(filepath.Join(dir, keyringName)); err != nil {
			return
		}
	}
	_ = os.Remove(dir)
}

func cgetenv(k string) string {
	ck := C.CString(k)
	defer C.free(unsafe.Pointer(ck))
	return C.GoString(C.getenv(ck))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "secretstest: cannot keep the tests away from the keyring:", err)
	if created != "" {
		_ = os.RemoveAll(created)
	}
	os.Exit(1)
}
