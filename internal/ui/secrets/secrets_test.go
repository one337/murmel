package secrets

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/testguard"
	"github.com/one337/murmel/internal/ui/bustest"
	"github.com/one337/murmel/internal/ui/secrets/secretstest"
)

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		name   string
		domain string
		code   int
		want   Kind
	}{
		{"no secret service", dbusDomain, dbusServiceUnknown, Gone},
		{"name without owner", dbusDomain, dbusNameHasNoOwner, Gone},
		{"denied by policy", dbusDomain, dbusAccessDenied, Gone},
		{"service failed to start", dbusDomain, dbusSpawnExecFailed, Gone},
		{"service not found", dbusDomain, dbusSpawnServiceNotFound, Gone},
		{"other D-Bus error", dbusDomain, dbusFailed, Other},
		{"unlock cancelled", ioDomain, ioCancelled, Refused},
		{"keyring locked", secretDomain, secretIsLocked, Refused},
		{"same code, other domain", ioDomain, dbusServiceUnknown, Other},
		{"unknown domain", "g-file-error-quark", ioCancelled, Other},
	} {
		if got := classify(tc.domain, tc.code); got != tc.want {
			t.Errorf("%s: classify(%s, %d) = %d, want %d", tc.name, tc.domain, tc.code, got, tc.want)
		}
	}
}

func TestKindOf(t *testing.T) {
	err := fmt.Errorf("saving: %w", &Error{Kind: Refused, msg: "x"})
	if KindOf(err) != Refused {
		t.Errorf("KindOf(wrapped Refused) = %d", KindOf(err))
	}
	if KindOf(errors.New("plain")) != Other {
		t.Error("a plain error is not Other")
	}
	if KindOf(nil) != Other {
		t.Error("nil is not Other")
	}
}

// The real libsecret calls run in a child process: libsecret picks its
// backend once per process, from the environment the child gets. The
// child never sees the desktop's session bus.
const helperEnv = "MURMEL_SECRETS_TEST_HELPER"

func TestMain(m *testing.M) {
	testguard.Check()
	if mode := os.Getenv(helperEnv); mode != "" {
		// A child of runHelper: its whole environment was set there.
		os.Exit(helper(mode))
	}
	cleanup := secretstest.Isolate()
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// A Keyring call in the test program itself reaches only the throwaway
// file secretstest set up, never the desktop's keyring.
func TestThisProgramUsesTheTestFile(t *testing.T) {
	file := secretstest.File()
	k := Key{Host: "example.invalid", Port: 64738, Username: "isolated"}
	if err := (Keyring{}).Save(k, "pw"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("libsecret did not write the test file: %v", err)
	}
	if pw, err := (Keyring{}).Lookup(k); err != nil || pw != "pw" {
		t.Errorf("Lookup = %q, %v", pw, err)
	}
	if err := (Keyring{}).Delete(k); err != nil {
		t.Error(err)
	}
}

// result is one call of the child, as it reports it.
type result struct {
	Call string
	Got  string // the password a lookup returned
	Err  string
	Kind Kind
}

func helper(mode string) int {
	k := Key{Host: "example.invalid", Port: 64738, Username: "alice"}
	other := Key{Host: "example.invalid", Port: 64739, Username: "alice"}
	var s Store = Keyring{}
	enc := json.NewEncoder(os.Stdout)
	report := func(call, pw string, err error) {
		r := result{Call: call, Got: pw}
		if err != nil {
			r.Err, r.Kind = err.Error(), KindOf(err)
		}
		_ = enc.Encode(r)
	}
	switch mode {
	case "roundtrip":
		report("save", "", s.Save(k, "first"))
		pw, err := s.Lookup(k)
		report("lookup", pw, err)
		report("save again", "", s.Save(k, "second"))
		pw, err = s.Lookup(k)
		report("lookup again", pw, err)
		pw, err = s.Lookup(other)
		report("lookup other", pw, err)
		report("delete", "", s.Delete(k))
		pw, err = s.Lookup(k)
		report("lookup deleted", pw, err)
		report("delete again", "", s.Delete(k))
	case "channels":
		// Each step leaves the other kind of password as it was.
		both := func(when string) {
			pw, err := s.Lookup(k)
			report("server "+when, pw, err)
			list, err := s.Channels(k)
			got := ""
			for _, p := range list {
				got += p.Password + "(" + strings.Join(p.Channels, ",") + ")"
			}
			report("channels "+when, got, err)
		}
		both("at first")
		report("save channels", "", s.SaveChannels(k, []ChannelPassword{{Password: "geh\"eim", Channels: []string{"VIP", "Büro"}}, {Password: "zwei"}}))
		both("with channels only")
		report("save", "", s.Save(k, "server"))
		both("with both")
		report("save channels again", "", s.SaveChannels(k, []ChannelPassword{{Password: "drei"}}))
		both("with other channels")
		report("remove channels", "", s.SaveChannels(k, nil))
		both("without channels")
		report("save channels once more", "", s.SaveChannels(k, []ChannelPassword{{Password: "vier"}}))
		report("delete", "", s.Delete(k))
		both("without server password")
		list, err := s.Channels(other)
		report("channels of another account", fmt.Sprint(len(list)), err)
	case "fail":
		report("unlock", "", s.Unlock())
		report("save", "", s.Save(k, "first"))
		pw, err := s.Lookup(k)
		report("lookup", pw, err)
		report("delete", "", s.Delete(k))
		_, err = s.Channels(k)
		report("channels", "", err)
		report("save channels", "", s.SaveChannels(k, []ChannelPassword{{Password: "a"}}))
		report("remove channels", "", s.SaveChannels(k, nil))
	case "locked":
		report("unlock", "", s.Unlock())
		pw, err := s.Lookup(k)
		report("lookup", pw, err)
		_, err = s.Channels(k)
		report("channels", "", err)
		report("save", "", s.Save(k, "first"))
		report("delete", "", s.Delete(k))
		report("save channels", "", s.SaveChannels(k, []ChannelPassword{{Password: "a"}}))
		report("remove channels", "", s.SaveChannels(k, nil))
	case "unlock":
		report("unlock", "", s.Unlock())
		pw, err := s.Lookup(k)
		report("lookup", pw, err)
		report("delete", "", s.Delete(k))
		report("unlock again", "", s.Unlock())
	case "locked-service":
		return lockedService()
	default:
		return 2
	}
	return 0
}

// runHelper runs the child with only the variables in env (and a HOME and
// XDG directories of its own) and returns its reports by call.
func runHelper(t *testing.T, mode string, env ...string) map[string]result {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append([]string{
		helperEnv + "=" + mode,
		"HOME=" + dir,
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "data"),
		"XDG_CACHE_HOME=" + filepath.Join(dir, "cache"),
		"XDG_RUNTIME_DIR=" + dir,
		// testguard: no portals in the child either.
		"GDK_DEBUG=no-portals",
	}, env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper %s: %v\n%s", mode, err, out)
	}
	got := map[string]result{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		var r result
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("helper output %q: %v", sc.Text(), err)
		}
		got[r.Call] = r
	}
	return got
}

// Passwords go through libsecret and come back, here into libsecret's own
// encrypted file (the backend it uses in a sandbox).
func TestKeyringRoundtrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "test.keyring")
	got := runHelper(t, "roundtrip",
		"DBUS_SESSION_BUS_ADDRESS=disabled:",
		"SECRET_BACKEND=file",
		"SECRET_FILE_TEST_PATH="+file,
		"SECRET_FILE_TEST_PASSWORD=test only")
	for call, want := range map[string]string{
		"save": "", "lookup": "first", "save again": "", "lookup again": "second",
		"lookup other": "", "delete": "", "lookup deleted": "", "delete again": "",
	} {
		r, ok := got[call]
		switch {
		case !ok:
			t.Errorf("%s: no report", call)
		case r.Err != "":
			t.Errorf("%s: %s", call, r.Err)
		case r.Got != want:
			t.Errorf("%s: password %q, want %q", call, r.Got, want)
		}
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("libsecret did not use the test file: %v", err)
	}
}

// Channel passwords go through libsecret too, apart from the server
// password of the same account: saving, replacing or removing one never
// changes or finds the other. libsecret's file does not look at the
// schema's name, so this also shows that the attributes keep them apart.
func TestKeyringChannelsApartFromServerPassword(t *testing.T) {
	got := runHelper(t, "channels",
		"DBUS_SESSION_BUS_ADDRESS=disabled:",
		"SECRET_BACKEND=file",
		"SECRET_FILE_TEST_PATH="+filepath.Join(t.TempDir(), "test.keyring"),
		"SECRET_FILE_TEST_PASSWORD=test only")
	for call, want := range map[string]string{
		"save channels": "", "save": "", "save channels again": "", "remove channels": "", "save channels once more": "", "delete": "",
		"server at first": "", "channels at first": "",
		"server with channels only": "", "channels with channels only": "geh\"eim(VIP,Büro)zwei()",
		"server with both": "server", "channels with both": "geh\"eim(VIP,Büro)zwei()",
		"server with other channels": "server", "channels with other channels": "drei()",
		"server without channels": "server", "channels without channels": "",
		"server without server password": "", "channels without server password": "vier()",
		"channels of another account": "0",
	} {
		if r, ok := got[call]; !ok || r.Err != "" || r.Got != want {
			t.Errorf("%s: %+v (reported %v), want %q", call, r, ok, want)
		}
	}
}

// A file libsecret cannot create is an Other failure.
func TestKeyringOtherFailure(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got := runHelper(t, "fail",
		"DBUS_SESSION_BUS_ADDRESS=disabled:",
		"SECRET_BACKEND=file",
		"SECRET_FILE_TEST_PATH="+filepath.Join(notDir, "test.keyring"),
		"SECRET_FILE_TEST_PASSWORD=test only")
	for _, call := range []string{"save", "lookup", "delete", "channels", "save channels", "remove channels"} {
		if r := got[call]; r.Err == "" || r.Kind != Other {
			t.Errorf("%s: %+v, want an Other failure", call, r)
		}
	}
}

// On a session bus without a Secret Service, and none to start, every call
// fails as Gone.
func TestKeyringWithoutSecretService(t *testing.T) {
	addr := bustest.Start(t, "")
	got := runHelper(t, "fail",
		"DBUS_SESSION_BUS_ADDRESS="+addr,
		"SECRET_BACKEND=service")
	for _, call := range []string{"unlock", "save", "lookup", "delete", "channels", "save channels", "remove channels"} {
		if r := got[call]; r.Err == "" || r.Kind != Gone {
			t.Errorf("%s: %+v, want a Gone failure", call, r)
		}
	}
}
