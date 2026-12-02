#ifndef MURMEL_AUDIOTEST_GUARD_H
#define MURMEL_AUDIOTEST_GUARD_H

// GUARD_EXIT is the exit status of a test program the guard stopped.
#define GUARD_EXIT 97

// guard_inactive returns the name of a guarded function that the global
// symbol lookup does not resolve to the guard, or NULL.
const char *guard_inactive(void);

// Probes for the guard's own tests: open a path, connect to a local socket
// path, load a library (1 if it can be loaded).
int probe_open(const char *path);
int probe_connect(const char *path);
int probe_library(const char *name);

#endif
