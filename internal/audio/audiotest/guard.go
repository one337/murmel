// Package audiotest keeps tests away from the computer's sound system and
// gives them a synthetic microphone instead (Opener).
//
// Linking this package into a test program guards the whole program: from
// its start, any attempt of C code to open a node under /dev/snd or to
// connect to a PulseAudio or PipeWire server ends the program with exit
// status 97 and a message naming the device or server. The sound libraries
// are C code, so this covers every way a test could reach a real device.
// Every test program that links package device calls Install from TestMain
// and passes its exit code through Done (a test checks that).
//
// Product code never imports this package (a test checks that).
package audiotest

/*
#cgo LDFLAGS: -ldl
#include <stdlib.h>
#include "guard.h"
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

// ExitCode is the exit status of a test program the guard stopped.
const ExitCode = C.GUARD_EXIT

// fence points the sound libraries at servers that do not exist, should a
// test reach them in spite of the guard.
var fence = map[string]string{
	"PULSE_SERVER":    "unix:/nonexistent/murmel-test-no-pulse/native",
	"PIPEWIRE_REMOTE": "murmel-test-no-pipewire",
}

// Install checks that the guard is in effect and sets the fence. It ends
// the program when either fails: the tests must not run then.
func Install() {
	if name := inactive(); name != "" {
		fail(fmt.Errorf("the guard does not replace %s", name))
	}
	for k, v := range fence {
		if err := os.Setenv(k, v); err != nil {
			fail(err)
		}
		// The sound libraries read the C environment.
		ck := C.CString(k)
		got := C.GoString(C.getenv(ck))
		C.free(unsafe.Pointer(ck))
		if got != v {
			fail(fmt.Errorf("%s is %q for C code, want %q", k, got, v))
		}
	}
}

// Done returns code, or 1 when the program still holds a sound device
// open (Go code opens files without the C library).
func Done(code int) int {
	if dev := openSoundDevice(); dev != "" {
		fmt.Fprintf(os.Stderr, "audiotest: a sound device is open: %s\n", dev)
		return 1
	}
	return code
}

func openSoundDevice() string {
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
		if err == nil && strings.HasPrefix(target, "/dev/snd/") {
			return target
		}
	}
	return ""
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "audiotest: cannot keep the tests away from the sound system:", err)
	os.Exit(1)
}
