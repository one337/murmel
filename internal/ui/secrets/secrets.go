// Package secrets stores server passwords, and channel passwords apart
// from them.
//
// Keyring keeps them with libsecret. Inside the Flatpak sandbox libsecret
// keeps them in an encrypted file in the app's own data directory, with a
// key from the Secret portal: Murmel sees only its own secrets, not the
// desktop keyring. Elsewhere (RPM, builds from source) libsecret uses the
// desktop keyring through the Secret Service (GNOME Keyring, KWallet),
// with the same schema and attributes Murmel always used, so stored
// passwords stay found. Without a keyring, File keeps them unencrypted
// when the user chooses that; Manager decides where they go.
//
// Every call blocks (D-Bus, and possibly an unlock prompt): run it off the
// GTK main loop. Errors are returned, never fatal; KindOf tells whether the
// keyring is gone or the user refused to unlock it.
package secrets

/*
#cgo pkg-config: libsecret-1
#include <stdlib.h>
#include <libsecret/secret.h>

// The attribute names and types match what Murmel stored through the
// Secret Service before it used libsecret (the port as a string).
static const SecretSchema *murmel_schema(void) {
	static const SecretSchema schema = {
		"io.github.one337.murmel.ServerPassword", SECRET_SCHEMA_NONE,
		{
			{ "host", SECRET_SCHEMA_ATTRIBUTE_STRING },
			{ "port", SECRET_SCHEMA_ATTRIBUTE_STRING },
			{ "username", SECRET_SCHEMA_ATTRIBUTE_STRING },
			{ NULL, 0 },
		}
	};
	return &schema;
}

// Channel passwords have a schema and attributes of their own: a search
// for an account's server password never finds them, nor the other way
// round, also in a keyring that does not look at the schema's name.
static const SecretSchema *murmel_channel_schema(void) {
	static const SecretSchema schema = {
		"io.github.one337.murmel.ChannelPasswords", SECRET_SCHEMA_NONE,
		{
			{ "channels-host", SECRET_SCHEMA_ATTRIBUTE_STRING },
			{ "channels-port", SECRET_SCHEMA_ATTRIBUTE_STRING },
			{ "channels-username", SECRET_SCHEMA_ATTRIBUTE_STRING },
			{ NULL, 0 },
		}
	};
	return &schema;
}

static const SecretSchema *murmel_schema_for(gboolean channels) {
	return channels ? murmel_channel_schema() : murmel_schema();
}

static GHashTable *murmel_attributes(gboolean channels, const char *host, const char *port, const char *username) {
	GHashTable *a = g_hash_table_new_full(g_str_hash, g_str_equal, NULL, g_free);
	g_hash_table_insert(a, channels ? "channels-host" : "host", g_strdup(host));
	g_hash_table_insert(a, channels ? "channels-port" : "port", g_strdup(port));
	g_hash_table_insert(a, channels ? "channels-username" : "username", g_strdup(username));
	return a;
}

// murmel_error describes a failed call: the GError's domain (a static
// string), code and message (to free).
typedef struct {
	const char *domain;
	int code;
	char *message;
} murmel_error;

// Each function returns FALSE and fills err on failure.
static gboolean murmel_take_error(GError *error, murmel_error *err) {
	if (!error)
		return TRUE;
	err->domain = g_quark_to_string(error->domain);
	err->code = error->code;
	err->message = g_strdup(error->message);
	g_error_free(error);
	return FALSE;
}

static void murmel_set_locked(GError **error) {
	g_set_error_literal(error, SECRET_ERROR, SECRET_ERROR_IS_LOCKED, "the keyring is locked");
}

// murmel_check_unlocked fails while the default keyring is locked; with
// prompt it asks the user to unlock it first. The file libsecret may keep
// the passwords in instead (own_file, see usesOwnFile) is never locked.
static gboolean murmel_check_unlocked(gboolean own_file, gboolean prompt, GError **error) {
	if (own_file)
		return TRUE;
	GError *failed = NULL;
	SecretService *service = secret_service_get_sync(SECRET_SERVICE_NONE, NULL, &failed);
	SecretCollection *keyring = NULL;
	if (service)
		keyring = secret_collection_for_alias_sync(service, SECRET_COLLECTION_DEFAULT,
		                                           SECRET_COLLECTION_NONE, NULL, &failed);
	gboolean locked = keyring && secret_collection_get_locked(keyring);
	if (locked && prompt) {
		GList one = { keyring, NULL, NULL };
		// Refusing the prompt is no error: nothing was unlocked then.
		locked = secret_service_unlock_sync(service, &one, NULL, NULL, &failed) < 1;
	}
	g_clear_object(&keyring);
	g_clear_object(&service);
	if (failed) {
		g_propagate_error(error, failed);
		return FALSE;
	}
	if (locked)
		murmel_set_locked(error);
	return !locked;
}

// murmel_check_none fails when a secret with the attributes a is there,
// although none could be read or all were to be removed: it is locked.
static gboolean murmel_check_none(gboolean channels, GHashTable *a, GError **error) {
	GError *failed = NULL;
	GList *found = secret_password_searchv_sync(murmel_schema_for(channels), a, SECRET_SEARCH_NONE, NULL, &failed);
	if (failed) {
		g_propagate_error(error, failed);
		return FALSE;
	}
	if (!found)
		return TRUE;
	g_list_free_full(found, g_object_unref);
	murmel_set_locked(error);
	return FALSE;
}

static gboolean murmel_unlock(gboolean own_file, murmel_error *err) {
	GError *error = NULL;
	murmel_check_unlocked(own_file, TRUE, &error);
	return murmel_take_error(error, err);
}

static gboolean murmel_store(gboolean own_file, gboolean channels, const char *host, const char *port, const char *username,
                             const char *label, const char *password, murmel_error *err) {
	GError *error = NULL;
	GHashTable *a = murmel_attributes(channels, host, port, username);
	if (murmel_check_unlocked(own_file, TRUE, &error))
		secret_password_storev_sync(murmel_schema_for(channels), a, SECRET_COLLECTION_DEFAULT,
		                            label, password, NULL, &error);
	g_hash_table_unref(a);
	return murmel_take_error(error, err);
}

// A lookup that finds nothing fails when the keyring is locked: libsecret
// reports a secret it may not read as none, and a Secret Service need not
// tell which secrets a locked keyring holds.
static gboolean murmel_lookup(gboolean own_file, gboolean channels, const char *host, const char *port, const char *username,
                              char **password, murmel_error *err) {
	GError *error = NULL;
	GHashTable *a = murmel_attributes(channels, host, port, username);
	gchar *pw = secret_password_lookupv_sync(murmel_schema_for(channels), a, NULL, &error);
	if (!pw && !error && murmel_check_none(channels, a, &error))
		murmel_check_unlocked(own_file, FALSE, &error);
	g_hash_table_unref(a);
	if (error)
		return murmel_take_error(error, err);
	*password = pw ? strdup(pw) : NULL;
	secret_password_free(pw);
	return TRUE;
}

static gboolean murmel_clear(gboolean own_file, gboolean channels, const char *host, const char *port, const char *username,
                             murmel_error *err) {
	GError *error = NULL;
	GHashTable *a = murmel_attributes(channels, host, port, username);
	if (murmel_check_unlocked(own_file, TRUE, &error)) {
		secret_password_clearv_sync(murmel_schema_for(channels), a, NULL, &error);
		if (!error)
			murmel_check_none(channels, a, &error);
	}
	g_hash_table_unref(a);
	return murmel_take_error(error, err);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"unsafe"
)

// Key identifies one server account.
type Key struct {
	Host     string
	Port     int
	Username string
}

// Store keeps server passwords and channel passwords, apart from each
// other: no call for one kind reads or changes the other. Lookup returns ""
// and no error when no password is stored; Delete of a missing password is
// no error. While the store is locked, reading what may be there fails as
// Refused, and writing asks the user to unlock it first; refused, it
// changes nothing.
type Store interface {
	// Unlock asks the user to unlock the store if it is locked. Before a
	// change that reads and then writes, so that both see the same.
	Unlock() error
	Save(k Key, password string) error
	Lookup(k Key) (string, error)
	Delete(k Key) error
	// Channels returns the channel passwords of an account, SaveChannels
	// replaces them all (with none: removes them).
	Channels(k Key) ([]ChannelPassword, error)
	SaveChannels(k Key, list []ChannelPassword) error
}

// Kind sorts the failures of a Store.
type Kind int

const (
	// Other is any failure not listed below.
	Other Kind = iota
	// Gone: there is no keyring to talk to (no Secret Service, the
	// sandbox does not let Murmel reach it).
	Gone
	// Refused: the keyring is there, but locked, or the user cancelled
	// the unlock prompt.
	Refused
	// Damaged: the keyring was read, but what it holds is not what Murmel
	// saves.
	Damaged
)

// Error is a failure of a Store.
type Error struct {
	Kind Kind
	msg  string
}

func (e *Error) Error() string { return "secrets: " + e.msg }

// KindOf returns the Kind of err (Other when it is no *Error).
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return Other
}

// Error domains and codes libsecret reports (see classify).
const (
	dbusDomain   = "g-dbus-error-quark"
	ioDomain     = "g-io-error-quark"
	secretDomain = "secret-error"

	ioCancelled    = C.G_IO_ERROR_CANCELLED
	secretIsLocked = C.SECRET_ERROR_IS_LOCKED

	dbusFailed               = C.G_DBUS_ERROR_FAILED
	dbusServiceUnknown       = C.G_DBUS_ERROR_SERVICE_UNKNOWN
	dbusNameHasNoOwner       = C.G_DBUS_ERROR_NAME_HAS_NO_OWNER
	dbusAccessDenied         = C.G_DBUS_ERROR_ACCESS_DENIED
	dbusSpawnExecFailed      = C.G_DBUS_ERROR_SPAWN_EXEC_FAILED
	dbusSpawnServiceNotFound = C.G_DBUS_ERROR_SPAWN_SERVICE_NOT_FOUND
)

// goneCodes are the D-Bus errors that say no keyring can be reached: no
// Secret Service on the bus and none to start, or a sandbox or security
// policy that does not let Murmel talk to it.
var goneCodes = map[int]bool{
	dbusServiceUnknown:                       true,
	dbusNameHasNoOwner:                       true,
	dbusAccessDenied:                         true,
	dbusSpawnExecFailed:                      true,
	C.G_DBUS_ERROR_SPAWN_FORK_FAILED:         true,
	C.G_DBUS_ERROR_SPAWN_CHILD_EXITED:        true,
	C.G_DBUS_ERROR_SPAWN_CHILD_SIGNALED:      true,
	C.G_DBUS_ERROR_SPAWN_FAILED:              true,
	C.G_DBUS_ERROR_SPAWN_SETUP_FAILED:        true,
	C.G_DBUS_ERROR_SPAWN_CONFIG_INVALID:      true,
	C.G_DBUS_ERROR_SPAWN_SERVICE_INVALID:     true,
	dbusSpawnServiceNotFound:                 true,
	C.G_DBUS_ERROR_SPAWN_PERMISSIONS_INVALID: true,
	C.G_DBUS_ERROR_SPAWN_FILE_INVALID:        true,
	C.G_DBUS_ERROR_SPAWN_NO_MEMORY:           true,
}

// classify sorts a GError by its domain and code.
func classify(domain string, code int) Kind {
	switch {
	case domain == dbusDomain && goneCodes[code]:
		return Gone
	case domain == ioDomain && code == ioCancelled,
		domain == secretDomain && code == secretIsLocked:
		return Refused
	}
	return Other
}

// cstrings holds C copies of k's attributes; free releases them.
type cstrings struct{ host, port, username *C.char }

func (k Key) c() cstrings {
	return cstrings{
		host:     C.CString(k.Host),
		port:     C.CString(strconv.Itoa(k.Port)),
		username: C.CString(k.Username),
	}
}

func (s cstrings) free() {
	C.free(unsafe.Pointer(s.host))
	C.free(unsafe.Pointer(s.port))
	C.free(unsafe.Pointer(s.username))
}

func takeError(ok C.gboolean, e *C.murmel_error) error {
	if ok != 0 {
		return nil
	}
	defer C.g_free(C.gpointer(e.message))
	domain := C.GoString(e.domain)
	return &Error{
		Kind: classify(domain, int(e.code)),
		msg:  fmt.Sprintf("%s (%s %d)", C.GoString(e.message), domain, int(e.code)),
	}
}

// Keyring is the Store in the desktop keyring (or, in a sandbox, the
// encrypted file libsecret keeps with the Secret portal).
type Keyring struct{}

// usesOwnFile reports whether libsecret keeps passwords in its own file, by
// the rule it chooses with (in a sandbox, or told so by SECRET_BACKEND).
func usesOwnFile() bool {
	if b := os.Getenv("SECRET_BACKEND"); b != "" {
		return b == "file"
	}
	return Sandboxed("/.flatpak-info")
}

func ownFile() C.gboolean {
	if usesOwnFile() {
		return 1
	}
	return 0
}

// kind is which of an account's secrets a call is about.
type kind int

const (
	serverPassword   kind = 0
	channelPasswords kind = 1
)

// label names the secret in the desktop's keyring application.
func (kd kind) label(k Key) string {
	account := fmt.Sprintf("%s@%s:%d", k.Username, k.Host, k.Port)
	if kd == channelPasswords {
		return "Murmel (channel passwords): " + account
	}
	return "Murmel: " + account
}

// Unlock implements Store.
func (Keyring) Unlock() error {
	var e C.murmel_error
	return takeError(C.murmel_unlock(ownFile(), &e), &e)
}

// Save stores (or replaces) the password for k.
func (Keyring) Save(k Key, password string) error { return serverPassword.save(k, password) }

// Lookup returns the stored password for k.
func (Keyring) Lookup(k Key) (string, error) { return serverPassword.lookup(k) }

// Delete removes the stored password for k.
func (Keyring) Delete(k Key) error { return serverPassword.remove(k) }

// Channels implements Store.
func (Keyring) Channels(k Key) ([]ChannelPassword, error) {
	secret, err := channelPasswords.lookup(k)
	if err != nil {
		return nil, err
	}
	return decodeChannels(secret)
}

// SaveChannels implements Store.
func (Keyring) SaveChannels(k Key, list []ChannelPassword) error {
	if len(list) == 0 {
		return channelPasswords.remove(k)
	}
	secret, err := encodeChannels(list)
	if err != nil {
		return err
	}
	return channelPasswords.save(k, secret)
}

func (kd kind) save(k Key, password string) error {
	a := k.c()
	defer a.free()
	label := C.CString(kd.label(k))
	defer C.free(unsafe.Pointer(label))
	pw := C.CString(password)
	defer func() {
		// Overwrite the C copy of the password before freeing it.
		C.memset(unsafe.Pointer(pw), 0, C.size_t(len(password)))
		C.free(unsafe.Pointer(pw))
	}()
	var e C.murmel_error
	return takeError(C.murmel_store(ownFile(), C.gboolean(kd), a.host, a.port, a.username, label, pw, &e), &e)
}

func (kd kind) lookup(k Key) (string, error) {
	a := k.c()
	defer a.free()
	var pw *C.char
	var e C.murmel_error
	if err := takeError(C.murmel_lookup(ownFile(), C.gboolean(kd), a.host, a.port, a.username, &pw, &e), &e); err != nil {
		return "", err
	}
	if pw == nil {
		return "", nil
	}
	defer func() {
		C.memset(unsafe.Pointer(pw), 0, C.strlen(pw))
		C.free(unsafe.Pointer(pw))
	}()
	return C.GoString(pw), nil
}

func (kd kind) remove(k Key) error {
	a := k.c()
	defer a.free()
	var e C.murmel_error
	return takeError(C.murmel_clear(ownFile(), C.gboolean(kd), a.host, a.port, a.username, &e), &e)
}
