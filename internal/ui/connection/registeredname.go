package connection

import (
	"net"
	"strconv"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
)

// A server that knows the user's certificate uses the name it is registered
// under, whatever username the client sends. Saved connections remember that
// name with the certificate; each connection renews it. Passwords, avatar
// and the saved connection itself stay with the username of the form.

// serverIdentity is what a server knows a user by.
type serverIdentity struct {
	host       string
	port       int
	identityID string
}

// registeredName is the name the server uses for id's certificate as far as
// list tells, "" if that is not known.
func registeredName(list []settings.ServerEntry, id serverIdentity) string {
	for _, e := range list {
		if e.RegisteredName != "" && id.of(e) {
			return e.RegisteredName
		}
	}
	return ""
}

// of reports whether e connects to the server with the certificate of id.
func (id serverIdentity) of(e settings.ServerEntry) bool {
	return id.identityID != "" && e.IdentityID == id.identityID && sameAccount(e, id.host, id.port, e.Username)
}

// withRegisteredName is entry as it goes into list: with the name that is
// known for its server and certificate.
func withRegisteredName(list []settings.ServerEntry, entry settings.ServerEntry) settings.ServerEntry {
	entry.RegisteredName = registeredName(list, serverIdentity{entry.Host, entry.Port, entry.IdentityID})
	return entry
}

// selfRegisteredName is the name self is registered under on the server,
// "" without a registration.
func selfRegisteredName(self *gumble.User) string {
	if !self.IsRegistered() {
		return ""
	}
	return self.Name
}

// rememberRegisteredName keeps the name the server uses for p's certificate
// ("" once it is not registered there any more) with the saved connections
// to that server that use the certificate.
func (c *Controller) rememberRegisteredName(p *dialParams, name string) {
	host, portStr, err := net.SplitHostPort(p.addr)
	if err != nil || p.identity == nil {
		return
	}
	port, _ := strconv.Atoi(portStr)
	id := serverIdentity{host, port, p.identity.Meta.ID}
	// Not under c.mu: the settings change handler takes it.
	glib.IdleAdd(func() bool {
		list, changed := c.settings.Servers(), false
		for i := range list {
			if id.of(list[i]) && list[i].RegisteredName != name {
				list[i].RegisteredName, changed = name, true
			}
		}
		if changed {
			c.setServers(list)
		}
		return false
	})
}
