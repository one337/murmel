package chat

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// The hold card stands below the messages of the channel chat while the
// user is in a channel they may not speak in although they could allow it
// themselves: one who may change a channel's permissions gets in where
// others are kept out (a channel password, for example), but the server
// does not let them speak. Its button does what "Allow speaking" in the
// user's menu does. It stands in place of the log line that says one may
// not speak here.

// mayLiftHold reports whether the user is kept from speaking in a channel
// not everyone may enter and may lift that. The server's SuperUser may
// speak everywhere.
func mayLiftHold(st bus.State) bool {
	self, ok := st.Users[st.SelfSession]
	if !ok || st.SelfSession == 0 || !self.Suppressed {
		return false
	}
	ch, ok := st.Channels[self.Channel]
	return ok && ch.EnterRestricted && ch.Permissions != nil &&
		gumble.Permission(*ch.Permissions).Has(gumble.PermissionWrite|gumble.PermissionMuteDeafen)
}

// holdCard is the card's widgets; refreshHold shows and hides it.
type holdCard struct {
	root   *adw.Clamp
	line   *gtk.Box
	button *gtk.Button
}

func newHoldCard(allow func()) *holdCard {
	h := &holdCard{root: adw.NewClamp(), line: gtk.NewBox(gtk.OrientationHorizontal, 12)}
	icon := gtk.NewImageFromIconName("microphone-disabled-symbolic")
	title := gtk.NewLabel(i18n.Tr("You cannot speak here"))
	// TRANSLATORS: Under "You cannot speak here", next to the button
	// "Allow speaking".
	why := gtk.NewLabel(i18n.Tr("Not everyone may enter this channel. You got in because you may change its permissions."))
	why.AddCSSClass("caption")
	why.AddCSSClass("dimmed")
	texts := gtk.NewBox(gtk.OrientationVertical, 4)
	for _, l := range []*gtk.Label{title, why} {
		l.SetWrap(true)
		l.SetWrapMode(pango.WrapWordChar)
		l.SetXAlign(0)
		texts.Append(l)
	}
	texts.SetHExpand(true)
	texts.SetVAlign(gtk.AlignCenter)
	about := gtk.NewBox(gtk.OrientationHorizontal, 12)
	about.Append(icon)
	about.Append(texts)

	h.button = gtk.NewButtonWithLabel(i18n.Tr("Allow speaking"))
	h.button.SetVAlign(gtk.AlignCenter)
	h.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(title.Text() + ". " + why.Text())})
	h.button.ConnectClicked(allow)

	h.line.AddCSSClass("card")
	h.line.AddCSSClass("hold-card")
	h.line.Append(about)
	h.line.Append(h.button)
	h.root.SetMaximumSize(holdCardMaxPx)
	h.root.SetChild(h.line)
	h.root.SetVisible(false)
	return h
}

// holdCardMaxPx is how wide the card gets in a wide chat.
const holdCardMaxPx = 600

// setNarrow puts the button below the text (narrow) or beside it.
func (h *holdCard) setNarrow(narrow bool) {
	if narrow {
		h.line.SetOrientation(gtk.OrientationVertical)
	} else {
		h.line.SetOrientation(gtk.OrientationHorizontal)
	}
}

// refreshHold shows or hides the hold card. A hidden card's focus goes to
// the message field.
func (v *View) refreshHold(st bus.State) {
	h, show := v.channel.hold, mayLiftHold(st)
	if show == h.root.Visible() {
		return
	}
	if !show && h.button.HasFocus() {
		v.channel.composer.view.GrabFocus()
	}
	h.root.SetVisible(show)
	if show && v.silentLine && v.silentIn == st.Users[st.SelfSession].Channel {
		// The line came first: the permissions were not known yet.
		v.silentLine = false
		v.channel.removeLast(func(r rowStyle) bool { return r.silent })
	}
}
