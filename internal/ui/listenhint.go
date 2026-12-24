package ui

import (
	"fmt"
	"slices"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// iconListening is the ear of the channel list's listener rows (shipped in
// the GResource).
const iconListening = "listen-symbolic"

// listenedChannel is a channel one listens in on without being in it.
type listenedChannel struct {
	bus.ChannelRef
	name string
}

// listenedChannels lists the channels the own user listens in on, in the
// order the server keeps them; channels not (yet) known are left out.
func listenedChannels(st bus.State) []listenedChannel {
	self, ok := st.Users[st.SelfSession]
	if !ok || st.SelfSession == 0 {
		return nil
	}
	var out []listenedChannel
	for _, id := range self.Listening {
		if ch, ok := st.Channels[id]; ok {
			out = append(out, listenedChannel{ChannelRef: ch.Ref(), name: ch.Name})
		}
	}
	return out
}

// listenHint is the ear next to the voice meter (and in the narrow chat
// header) while one listens in on channels: a flat button whose menu stops
// listening in one channel or, from two on, in all of them. Hidden while
// one listens nowhere.
type listenHint struct {
	button *gtk.MenuButton
	shown  []bus.ChannelRef
}

func newListenHint(direction gtk.ArrowType, stop func(channels []bus.ChannelRef)) *listenHint {
	h := &listenHint{button: gtk.NewMenuButton()}
	h.button.SetIconName(iconListening)
	h.button.AddCSSClass("flat")
	h.button.SetDirection(direction)
	h.button.SetVAlign(gtk.AlignCenter)
	h.button.SetVisible(false)
	group := gio.NewSimpleActionGroup()
	one := gio.NewSimpleAction("stop", glib.NewVariantType("u"))
	one.ConnectActivate(func(p *glib.Variant) {
		if p == nil {
			return
		}
		for _, ch := range h.shown {
			if ch.ChannelID == p.Uint32() {
				stop([]bus.ChannelRef{ch})
			}
		}
	})
	all := gio.NewSimpleAction("stop-all", nil)
	all.ConnectActivate(func(*glib.Variant) { stop(slices.Clone(h.shown)) })
	group.AddAction(one)
	group.AddAction(all)
	h.button.InsertActionGroup("listen", group)
	return h
}

// show lists the channels one listens in on (none hides the ear).
func (h *listenHint) show(channels []listenedChannel) {
	h.shown = h.shown[:0]
	if len(channels) == 0 {
		h.button.SetVisible(false)
		h.button.SetTooltipText("")
		h.button.ResetProperty(gtk.AccessiblePropertyLabel)
		h.button.SetMenuModel(nil)
		return
	}
	names := make([]string, len(channels))
	sec := gio.NewMenu()
	for i, c := range channels {
		names[i] = c.name
		h.shown = append(h.shown, c.ChannelRef)
		// TRANSLATORS: Menu entry of the ear in the status bar; %s is a
		// channel one listens in on.
		item := gio.NewMenuItem(fmt.Sprintf(i18n.Tr("Stop Listening: %s"), c.name), "")
		item.SetActionAndTargetValue("listen.stop", glib.NewVariantUint32(c.ChannelID))
		sec.AppendItem(item)
	}
	menu := gio.NewMenu()
	menu.AppendSection("", sec)
	if len(channels) >= 2 {
		all := gio.NewMenu()
		all.Append(i18n.Tr("Stop Listening in All Channels"), "listen.stop-all")
		menu.AppendSection("", all)
	}
	h.button.SetMenuModel(menu)
	// TRANSLATORS: Tooltip and screen reader name of the ear in the status
	// bar; %s is a comma-separated list of channels.
	text := fmt.Sprintf(i18n.Tr("You are listening in on: %s"), strings.Join(names, ", "))
	h.button.SetTooltipText(text)
	h.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(text)})
	h.button.SetVisible(true)
}
