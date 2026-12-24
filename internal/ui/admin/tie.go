package admin

import (
	"fmt"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// tieState is what became of what a dialog shows.
type tieState uint8

const (
	tieHere      tieState = iota // it can be changed
	tieOffline                   // not connected
	tieElsewhere                 // connected to another server
	tieGone                      // the channel no longer exists
)

// tieTexts are the banner's texts; elsewhere has a %s for the server.
type tieTexts struct{ offline, elsewhere string }

// serverTie ties a dialog that holds input to the server it was opened on.
// The dialog stays open when the connection ends, but nothing can be sent
// from it until the same server is back: a banner under its header says
// why.
type serverTie struct {
	server  bus.Server
	conn    bus.ConnRef
	state   tieState
	texts   tieTexts
	channel *bus.ChannelInfo // the channel edited (nil: none)
	banner  *adw.Banner
	changed func()
}

// tieToServer ties dialog, whose header is in toolbar, to the server
// connected to now and, if channel is not nil, to that channel: its serial
// is kept up to date over a reconnect. changed runs after each change of
// the state.
func tieToServer(dialog *adw.Dialog, toolbar *adw.ToolbarView, b *bus.Bus, channel *bus.ChannelInfo,
	texts tieTexts, changed func()) *serverTie {
	st := b.State()
	t := &serverTie{
		server: st.Server, conn: bus.ConnRef{Conn: st.Conn}, texts: texts,
		channel: channel, banner: adw.NewBanner(""), changed: changed,
	}
	t.banner.SetUseMarkup(false) // it names servers
	t.banner.SetVisible(false)
	toolbar.AddTopBar(t.banner)
	subscribeWhileOpen(dialog, b, func(bus.Disconnected) { t.set(tieOffline) })
	subscribeWhileOpen(dialog, b, t.connected)
	subscribeWhileOpen(dialog, b, func(ev bus.ChannelRemoved) {
		if t.channel != nil && t.state == tieHere && ev.ID == t.channel.ID {
			t.set(tieGone)
		}
	})
	return t
}

func (t *serverTie) here() bool { return t.state == tieHere }

// connected looks whether the server, and the channel on it, are the ones
// the dialog was opened for. A server may have given the ID of a removed
// channel to a new one meanwhile, so the name has to be the same too.
func (t *serverTie) connected(ev bus.Connected) {
	if ev.Server.Address != t.server.Address {
		t.set(tieElsewhere)
		return
	}
	if t.channel != nil {
		found := false
		for _, ch := range ev.Channels {
			if ch.ID == t.channel.ID && ch.Name == t.channel.Name {
				t.channel.Serial = ch.Serial
				found = true
			}
		}
		if !found {
			t.set(tieGone)
			return
		}
	}
	t.conn = bus.ConnRef{Conn: ev.Conn}
	t.set(tieHere)
}

func (t *serverTie) set(state tieState) {
	if t.state == tieGone || t.state == state { // gone is for good
		return
	}
	t.state = state
	text := ""
	switch state {
	case tieOffline:
		text = t.texts.offline
	case tieElsewhere:
		text = fmt.Sprintf(t.texts.elsewhere, t.server.Name)
	case tieGone:
		text = i18n.Tr("This channel no longer exists on the server. Copy what you want to keep.")
	}
	// Folded away, a banner would still be there for screen readers.
	t.banner.SetVisible(text != "")
	t.banner.SetRevealed(text != "")
	if text != "" {
		t.banner.SetTitle(text)
		t.banner.Announce(text, gtk.AccessibleAnnouncementPriorityMedium)
	}
	t.changed()
}
