package audiotest

/*
#include <stdlib.h>
#include "guard.h"
*/
import "C"

import "unsafe"

// inactive names a function the guard does not replace, or is "".
func inactive() string {
	if name := C.guard_inactive(); name != nil {
		return C.GoString(name)
	}
	return ""
}

func cstring(s string) (*C.char, func()) {
	c := C.CString(s)
	return c, func() { C.free(unsafe.Pointer(c)) }
}

// probeOpen opens path like a sound library would.
func probeOpen(path string) {
	c, free := cstring(path)
	defer free()
	C.probe_open(c)
}

// probeConnect connects to the local socket path like a sound library
// would.
func probeConnect(path string) {
	c, free := cstring(path)
	defer free()
	C.probe_connect(c)
}

// canLoad reports whether the shared library name can be loaded.
func canLoad(name string) bool {
	c, free := cstring(name)
	defer free()
	return C.probe_library(c) == 1
}
