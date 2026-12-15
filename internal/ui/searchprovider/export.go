package searchprovider

import (
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/settings"
)

// ObjectPath is where the provider answers on Murmel's bus name, as the
// search provider file names it.
const ObjectPath = "/io/github/one337/murmel/SearchProvider"

const iface = "org.gnome.Shell.SearchProvider2"

const introspection = `<node><interface name="` + iface + `">
  <method name="GetInitialResultSet"><arg type="as" name="terms" direction="in"/><arg type="as" name="results" direction="out"/></method>
  <method name="GetSubsearchResultSet"><arg type="as" name="previous_results" direction="in"/><arg type="as" name="terms" direction="in"/><arg type="as" name="results" direction="out"/></method>
  <method name="GetResultMetas"><arg type="as" name="identifiers" direction="in"/><arg type="aa{sv}" name="metas" direction="out"/></method>
  <method name="ActivateResult"><arg type="s" name="identifier" direction="in"/><arg type="as" name="terms" direction="in"/><arg type="u" name="timestamp" direction="in"/></method>
  <method name="LaunchSearch"><arg type="as" name="terms" direction="in"/><arg type="u" name="timestamp" direction="in"/></method>
</interface></node>`

// icon stands for every result: a server.
const icon = "network-server"

// Provider answers the shell's search. Every function is called on the
// main loop.
type Provider struct {
	// Servers returns the saved connections.
	Servers func() []settings.ServerEntry
	// Shown returns the connection the user interface shows (ok false:
	// none).
	Shown func() (s Shown, ok bool)
	// Activate brings the window forward and connects to e; ok is false
	// when the chosen connection is no longer saved.
	Activate func(e settings.ServerEntry, ok bool)
	// Launch brings the window forward with the Server Manager.
	Launch func()
	// Hold and Release keep the application running while a call is
	// answered (a search may start Murmel without a window).
	Hold, Release func()
}

// Export registers the provider on conn at ObjectPath. Register it before
// the application owns its name: the shell may call as soon as the name
// is there, when it started Murmel for a search.
func (p *Provider) Export(conn *gio.DBusConnection) error {
	node, err := gio.NewDBusNodeInfoForXML(introspection)
	if err != nil {
		return err
	}
	_, err = conn.RegisterObjectWithClosures2(ObjectPath, node.LookupInterface(iface),
		func(_ *gio.DBusConnection, _, _, _, method string, params *glib.Variant, inv *gio.DBusMethodInvocation) {
			p.Hold()
			defer p.Release()
			p.call(method, params, inv)
		},
		func(*gio.DBusConnection, string, string, string, string) *glib.Variant { return nil },
		func(*gio.DBusConnection, string, string, string, string, *glib.Variant) bool { return false })
	return err
}

// call answers one method call.
func (p *Provider) call(method string, params *glib.Variant, inv *gio.DBusMethodInvocation) {
	switch method {
	case "GetInitialResultSet":
		inv.ReturnValue(tuple(strv(match(p.Servers(), params.ChildValue(0).Strv()))))
	case "GetSubsearchResultSet":
		inv.ReturnValue(tuple(strv(match(p.Servers(), params.ChildValue(1).Strv()))))
	case "GetResultMetas":
		inv.ReturnValue(tuple(p.metas(params.ChildValue(0).Strv())))
	case "ActivateResult":
		e, ok := lookup(p.Servers(), params.ChildValue(0).String())
		inv.ReturnValue(nil)
		p.Activate(e, ok)
	case "LaunchSearch":
		inv.ReturnValue(nil)
		p.Launch()
	default:
		inv.ReturnDBusError("org.freedesktop.DBus.Error.UnknownMethod", "unknown method")
	}
}

// metas describes the results the shell shows, skipping ids of connections
// that are no longer saved.
func (p *Provider) metas(ids []string) *glib.Variant {
	list := p.Servers()
	shown, connected := p.Shown()
	var metas []*glib.Variant
	for _, rid := range ids {
		e, ok := lookup(list, rid)
		if !ok {
			continue
		}
		metas = append(metas, glib.NewVariantArray(glib.NewVariantType("{sv}"), []*glib.Variant{
			entry("id", glib.NewVariantString(rid)),
			entry("name", glib.NewVariantString(name(e))),
			entry("description", glib.NewVariantString(description(e, shown, connected))),
			entry("gicon", glib.NewVariantString(icon)),
		}))
	}
	return glib.NewVariantArray(glib.NewVariantType("a{sv}"), metas)
}

func entry(key string, value *glib.Variant) *glib.Variant {
	return glib.NewVariantDictEntry(glib.NewVariantString(key), glib.NewVariantVariant(value))
}

func strv(s []string) *glib.Variant { return glib.NewVariantStrv(s) }

func tuple(v *glib.Variant) *glib.Variant { return glib.NewVariantTuple([]*glib.Variant{v}) }
