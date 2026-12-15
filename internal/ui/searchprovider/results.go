// Package searchprovider offers the saved connections to the GNOME Shell
// search (org.gnome.Shell.SearchProvider2): a search in the overview lists
// the saved connections whose label or address matches, and choosing one
// connects to it.
//
// The search terms are the user's input: they are never logged.
package searchprovider

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
)

// Shown is the connection the user interface shows: its account and the
// name it goes by.
type Shown struct {
	Host     string
	Port     int
	Username string
	Name     string
}

// is reports whether e is the account of the shown connection.
func (s Shown) is(e settings.ServerEntry) bool {
	return strings.EqualFold(e.Host, s.Host) && e.Port == s.Port && e.Username == s.Username
}

// address is how a saved connection's server is written: its host, with
// the port when it is not Mumble's default.
func address(e settings.ServerEntry) string {
	if e.Port != 0 && e.Port != gumble.DefaultPort {
		return net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
	}
	return e.Host
}

// name is what a result is called: the saved connection's label, without
// one its address.
func name(e settings.ServerEntry) string {
	if e.Label != "" {
		return e.Label
	}
	return address(e)
}

// id names a saved connection in the results: its account, so that a
// result still finds its connection after the list changed. The parts are
// quoted, so no two accounts share an id.
func id(e settings.ServerEntry) string {
	return strconv.Quote(strings.ToLower(e.Host)) + " " + strconv.Itoa(e.Port) + " " + strconv.Quote(e.Username)
}

// lookup finds the saved connection a result id names.
func lookup(list []settings.ServerEntry, resultID string) (settings.ServerEntry, bool) {
	for _, e := range list {
		if id(e) == resultID {
			return e, true
		}
	}
	return settings.ServerEntry{}, false
}

// match returns the ids of the saved connections that match every term,
// in the order of the list. A term matches when the label or the address
// contains it, regardless of case; the username is not searched, as one's
// own name would match every server.
func match(list []settings.ServerEntry, terms []string) []string {
	ids := []string{}
	if len(terms) == 0 {
		return ids
	}
	for _, e := range list {
		label, addr := strings.ToLower(e.Label), strings.ToLower(address(e))
		all := true
		for _, t := range terms {
			t = strings.ToLower(t)
			if !strings.Contains(label, t) && !strings.Contains(addr, t) {
				all = false
				break
			}
		}
		if all {
			ids = append(ids, id(e))
		}
	}
	return ids
}

// description says first what choosing the result does, then which
// server it is: connect, show the window of this connection, or switch
// from the shown one.
func description(e settings.ServerEntry, shown Shown, connected bool) string {
	switch {
	case connected && shown.is(e):
		return i18n.Tr("Connected · Show window")
	case connected:
		// TRANSLATORS: Search result in the GNOME overview. The first %s is the
		// server Murmel is connected to, the second the address of the result.
		return fmt.Sprintf(i18n.Tr("Switch, disconnects “%s” · %s"), shown.Name, address(e))
	case e.Username != "":
		// TRANSLATORS: Search result in the GNOME overview. The first %s is the
		// username, the second the server's address.
		return fmt.Sprintf(i18n.Tr("Connect as %s · %s"), e.Username, address(e))
	default:
		// TRANSLATORS: Search result in the GNOME overview. %s is the server's address.
		return fmt.Sprintf(i18n.Tr("Connect · %s"), address(e))
	}
}
