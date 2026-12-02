// The guard replaces the C library's open and connect functions for the
// whole test program: the program's own definitions come first in the
// global symbol lookup, so the sound libraries (ALSA, PulseAudio,
// PipeWire, loaded later by miniaudio) call these. A call that would open
// a sound device node or reach a sound server ends the program before it
// is passed on.

#define _GNU_SOURCE
// The definitions below replace the functions; fortified inline versions
// from the headers would clash with them.
#undef _FORTIFY_SOURCE
#include <dlfcn.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <stdarg.h>
#include <stddef.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>

#include "guard.h"

#define PULSE_TCP_PORT 4713

static void *next(const char *name) {
	void *f = dlsym(RTLD_NEXT, name);
	if (f == NULL) {
		static const char msg[] = "audiotest: the C library function is missing\n";
		(void)!write(2, msg, sizeof msg - 1);
		_exit(GUARD_EXIT);
	}
	return f;
}

static void stop(const char *what, const char *detail) {
	char msg[512];
	int n = snprintf(msg, sizeof msg,
		"audiotest: this test program tried to %s %s; tests must not reach a sound device or sound server\n",
		what, detail);
	if (n > 0) {
		(void)!write(2, msg, (size_t)n < sizeof msg ? (size_t)n : sizeof msg - 1);
	}
	_exit(GUARD_EXIT);
}

static void check_path(const char *path) {
	if (path != NULL && strncmp(path, "/dev/snd", 8) == 0 && (path[8] == '/' || path[8] == 0)) {
		stop("open", path);
	}
}

// mode is only passed on when the flags use it.
static int wants_mode(int flags) {
	return (flags & O_CREAT) != 0 || (flags & O_TMPFILE) == O_TMPFILE;
}

#define OPEN_LIKE(name)                                                   \
	int name(const char *path, int flags, ...) {                      \
		static int (*real)(const char *, int, ...);               \
		mode_t mode = 0;                                          \
		check_path(path);                                         \
		if (wants_mode(flags)) {                                  \
			va_list ap;                                       \
			va_start(ap, flags);                              \
			mode = (mode_t)va_arg(ap, int);                   \
			va_end(ap);                                       \
		}                                                         \
		if (real == NULL) {                                       \
			real = (int (*)(const char *, int, ...))next(#name); \
		}                                                         \
		return real(path, flags, mode);                           \
	}

#define OPENAT_LIKE(name)                                                         \
	int name(int dir, const char *path, int flags, ...) {                     \
		static int (*real)(int, const char *, int, ...);                  \
		mode_t mode = 0;                                                  \
		check_path(path);                                                 \
		if (wants_mode(flags)) {                                          \
			va_list ap;                                               \
			va_start(ap, flags);                                      \
			mode = (mode_t)va_arg(ap, int);                           \
			va_end(ap);                                               \
		}                                                                 \
		if (real == NULL) {                                               \
			real = (int (*)(int, const char *, int, ...))next(#name); \
		}                                                                 \
		return real(dir, path, flags, mode);                              \
	}

OPEN_LIKE(open)
OPEN_LIKE(open64)
OPENAT_LIKE(openat)
OPENAT_LIKE(openat64)

// The fortified variants that _FORTIFY_SOURCE builds call.
#define OPEN_2(name)                                                \
	int name(const char *path, int flags) {                     \
		static int (*real)(const char *, int);              \
		check_path(path);                                   \
		if (real == NULL) {                                 \
			real = (int (*)(const char *, int))next(#name); \
		}                                                   \
		return real(path, flags);                           \
	}

#define OPENAT_2(name)                                                   \
	int name(int dir, const char *path, int flags) {                 \
		static int (*real)(int, const char *, int);              \
		check_path(path);                                        \
		if (real == NULL) {                                      \
			real = (int (*)(int, const char *, int))next(#name); \
		}                                                        \
		return real(dir, path, flags);                           \
	}

OPEN_2(__open_2)
OPEN_2(__open64_2)
OPENAT_2(__openat_2)
OPENAT_2(__openat64_2)

FILE *fopen(const char *path, const char *mode) {
	static FILE *(*real)(const char *, const char *);
	check_path(path);
	if (real == NULL) {
		real = (FILE * (*)(const char *, const char *)) next("fopen");
	}
	return real(path, mode);
}

FILE *fopen64(const char *path, const char *mode) {
	static FILE *(*real)(const char *, const char *);
	check_path(path);
	if (real == NULL) {
		real = (FILE * (*)(const char *, const char *)) next("fopen64");
	}
	return real(path, mode);
}

static int contains(const char *s, size_t n, const char *word) {
	size_t w = strlen(word);
	for (size_t i = 0; i + w <= n; i++) {
		if (memcmp(s + i, word, w) == 0) {
			return 1;
		}
	}
	return 0;
}

// A sound server is a local socket named after PulseAudio or PipeWire
// (their default sockets, the ones the test environment points them at,
// and abstract ones), or PulseAudio's TCP port.
static void check_address(const struct sockaddr *addr, socklen_t len) {
	if (addr == NULL) {
		return;
	}
	if (addr->sa_family == AF_UNIX && len > offsetof(struct sockaddr_un, sun_path)) {
		const struct sockaddr_un *un = (const struct sockaddr_un *)addr;
		size_t n = len - offsetof(struct sockaddr_un, sun_path);
		if (n > sizeof un->sun_path) {
			n = sizeof un->sun_path;
		}
		const char *p = un->sun_path;
		if (n > 0 && p[0] == 0) { // abstract socket
			p++;
			n--;
		} else {
			n = strnlen(p, n);
		}
		if (contains(p, n, "pulse") || contains(p, n, "pipewire")) {
			char name[sizeof un->sun_path + 1];
			memcpy(name, p, n);
			name[n] = 0;
			stop("connect to", name);
		}
	}
	if (addr->sa_family == AF_INET && len >= sizeof(struct sockaddr_in) &&
		ntohs(((const struct sockaddr_in *)addr)->sin_port) == PULSE_TCP_PORT) {
		stop("connect to", "the PulseAudio TCP port");
	}
	if (addr->sa_family == AF_INET6 && len >= sizeof(struct sockaddr_in6) &&
		ntohs(((const struct sockaddr_in6 *)addr)->sin6_port) == PULSE_TCP_PORT) {
		stop("connect to", "the PulseAudio TCP port");
	}
}

int connect(int fd, const struct sockaddr *addr, socklen_t len) {
	static int (*real)(int, const struct sockaddr *, socklen_t);
	check_address(addr, len);
	if (real == NULL) {
		real = (int (*)(int, const struct sockaddr *, socklen_t))next("connect");
	}
	return real(fd, addr, len);
}

static const char *const guarded[] = {
	"open", "open64", "openat", "openat64",
	"__open_2", "__open64_2", "__openat_2", "__openat64_2",
	"fopen", "fopen64", "connect",
};

const char *guard_inactive(void) {
	void *own[] = {
		(void *)open, (void *)open64, (void *)openat, (void *)openat64,
		(void *)__open_2, (void *)__open64_2, (void *)__openat_2, (void *)__openat64_2,
		(void *)fopen, (void *)fopen64, (void *)connect,
	};
	for (size_t i = 0; i < sizeof guarded / sizeof guarded[0]; i++) {
		if (dlsym(RTLD_DEFAULT, guarded[i]) != own[i]) {
			return guarded[i];
		}
	}
	return NULL;
}

// The probes call the guarded functions the way a shared library does,
// through the global symbol lookup, so the guard's own tests see what the
// sound libraries would trigger.

int probe_open(const char *path) {
	int (*f)(const char *, int, ...) = (int (*)(const char *, int, ...))dlsym(RTLD_DEFAULT, "open64");
	int fd = f(path, O_RDONLY);
	if (fd >= 0) {
		close(fd);
	}
	return fd;
}

int probe_connect(const char *path) {
	int (*f)(int, const struct sockaddr *, socklen_t) =
		(int (*)(int, const struct sockaddr *, socklen_t))dlsym(RTLD_DEFAULT, "connect");
	struct sockaddr_un addr = {.sun_family = AF_UNIX};
	strncpy(addr.sun_path, path, sizeof addr.sun_path - 1);
	int fd = socket(AF_UNIX, SOCK_STREAM, 0);
	if (fd < 0) {
		return -1;
	}
	int r = f(fd, (const struct sockaddr *)&addr, sizeof addr);
	close(fd);
	return r;
}

int probe_library(const char *name) {
	void *h = dlopen(name, RTLD_LAZY | RTLD_LOCAL);
	if (h == NULL) {
		return 0;
	}
	dlclose(h);
	return 1;
}
