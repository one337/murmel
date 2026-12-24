package connection

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/secrets"
)

// savedName is the display name of a saved connection: username@address,
// with the port appended only when it is not the Mumble default so two
// servers on one host stay distinguishable.
func savedName(username, host string, port int) string {
	addr := host
	if port != 0 && port != ui.DefaultPort {
		addr = fmt.Sprintf("%s:%d", host, port)
	}
	if username == "" {
		return addr
	}
	return username + "@" + addr
}

// sameAccount reports whether e describes the same server account.
func sameAccount(e settings.ServerEntry, host string, port int, username string) bool {
	return strings.EqualFold(e.Host, host) && e.Port == port && e.Username == username
}

// serverLabel returns the label of the saved connection to addr
// (host:port) as username, "" when there is none.
func serverLabel(list []settings.ServerEntry, addr, username string) string {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	port, _ := strconv.Atoi(portStr)
	if i := serverIndex(list, host, port, username); i >= 0 {
		return list[i].Label
	}
	return ""
}

// upsertServer stores entry: a saved entry for the same account is
// replaced where it is, a new one is added at the end. The order is the
// user's (see moveServer); connecting does not change it.
func upsertServer(list []settings.ServerEntry, entry settings.ServerEntry) []settings.ServerEntry {
	entry = withRegisteredName(list, entry)
	out := slices.Clone(list)
	for i, e := range out {
		if sameAccount(e, entry.Host, entry.Port, entry.Username) {
			out[i] = entry
			return out
		}
	}
	return append(out, entry)
}

// moveServer moves the entry at index from so that it ends up at index to.
// Out-of-range indexes leave the list unchanged.
func moveServer(list []settings.ServerEntry, from, to int) []settings.ServerEntry {
	out := slices.Clone(list)
	if from < 0 || from >= len(out) || to < 0 || to >= len(out) || from == to {
		return out
	}
	e := out[from]
	out = slices.Delete(out, from, from+1)
	return slices.Insert(out, to, e)
}

// serverIndex returns the index of the account in list, or -1.
func serverIndex(list []settings.ServerEntry, host string, port int, username string) int {
	return slices.IndexFunc(list, func(e settings.ServerEntry) bool { return sameAccount(e, host, port, username) })
}

// onlySaved returns the connection saved for the server at host and port, if
// there is exactly one.
func onlySaved(list []settings.ServerEntry, host string, port int) (e settings.ServerEntry, ok bool) {
	for _, s := range list {
		if !strings.EqualFold(s.Host, host) || s.Port != port {
			continue
		}
		if ok {
			return settings.ServerEntry{}, false
		}
		e, ok = s, true
	}
	return e, ok
}

// insertServer puts entry at index at of list (at the end when at is out
// of range).
func insertServer(list []settings.ServerEntry, at int, entry settings.ServerEntry) []settings.ServerEntry {
	out := slices.Clone(list)
	if at < 0 || at > len(out) {
		at = len(out)
	}
	return slices.Insert(out, at, entry)
}

// removeServer drops the saved entry for the given account.
func removeServer(list []settings.ServerEntry, host string, port int, username string) []settings.ServerEntry {
	out := make([]settings.ServerEntry, 0, len(list))
	for _, e := range list {
		if !sameAccount(e, host, port, username) {
			out = append(out, e)
		}
	}
	return out
}

// accountOf is the account a saved entry stands for; its password and
// avatar are kept under it.
func accountOf(e settings.ServerEntry) secrets.Key {
	return secrets.Key{Host: e.Host, Port: e.Port, Username: e.Username}
}

// replaceServer puts entry at the place of the saved entry for the account
// old. ok is false, and the list unchanged, when old is not saved or when
// entry's account belongs to another saved entry.
func replaceServer(list []settings.ServerEntry, old secrets.Key, entry settings.ServerEntry) (out []settings.ServerEntry, ok bool) {
	i := serverIndex(list, old.Host, old.Port, old.Username)
	if i < 0 {
		return list, false
	}
	if j := serverIndex(list, entry.Host, entry.Port, entry.Username); j >= 0 && j != i {
		return list, false
	}
	out = slices.Clone(list)
	out[i] = withRegisteredName(list, entry)
	return out, true
}
