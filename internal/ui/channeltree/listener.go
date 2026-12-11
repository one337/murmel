package channeltree

import (
	"fmt"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/rowmenu"
)

// iconListening marks a listener's row, iconListeningAdjusted one's own
// row with a volume set for the channel: the ear without its outer sound
// wave, room for the wrench (both shipped in the GResource, see
// data/icons/symbolic).
const (
	iconListening         = "listen-symbolic"
	iconListeningAdjusted = "murmel-listen-adjusted-symbolic"
)

// keyListening names the listener part of a listener row's description.
const keyListening = "listening"

// listenerKey names a listener row: the user and the channel listened to.
type listenerKey struct {
	session, channel uint32
}

// listenerRowWidgets is the row of a user who listens to a channel without
// being in it: their greyed-out avatar and name, the ear where a user row
// shows being muted and deafened, and whether they record.
type listenerRowWidgets struct {
	root      *gtk.ListBoxRow
	avatar    *adw.Avatar
	name      *gtk.Label
	recording *gtk.Image
	// ear shows listening, with the wrench on one's own row while the
	// channel's volume is not 100 %.
	ear *emblemUnit
	tip *hoverTip
	// lines are the row's tree lines.
	lines rowLines

	self bool
	user bus.UserInfo
	// listenVolume is the volume of the channel, for one's own row
	// (1 = 100 %).
	listenVolume float64
	text         rowText

	box   *gtk.Box // the row's content, with its indent
	depth int
}

func newListenerRow(m *treeModel, key listenerKey, menu func(x, y float64), open func()) *listenerRowWidgets {
	u := m.users[key.session]
	r := &listenerRowWidgets{self: key.session == m.self, listenVolume: 1}

	r.avatar = adw.NewAvatar(avatarSizePx, u.Name, true)
	r.avatar.AddCSSClass("listener-avatar")
	r.name = gtk.NewLabel(u.Name)
	r.name.AddCSSClass("user-name")
	r.name.AddCSSClass("dimmed")
	r.name.SetXAlign(0.0)
	r.name.SetHExpand(false)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.recording = gtk.NewImageFromIconName(iconRecording)

	// The ear sits where a user row shows being muted and deafened, in a
	// unit of the same size; the row's description names it.
	r.ear = newEmblemUnit(presentationImage(iconListening), emblemAdjusted)
	r.ear.root.SetVisible(true)

	box := gtk.NewBox(gtk.OrientationHorizontal, 6)
	// An invisible twin of the channel chevron: the avatar starts where
	// a user row's does.
	box.Append(chevronSpacer())
	box.Append(r.avatar)
	box.Append(r.name)
	box.Append(expander())
	box.Append(r.recording)
	box.Append(r.ear.root)
	r.box = box
	content, host := rowContent(box)
	r.lines.host = host
	r.tip = newHoverTip(content)
	r.root = newTreeRow()
	r.depth = -1
	r.setDepth(depthOf(m, key.channel))
	r.root.SetChild(content)
	r.root.SetActivatable(true)
	r.root.SetSelectable(true)
	r.root.AddCSSClass("listener-row")
	if r.self {
		r.root.AddCSSClass("self-user")
	}
	if menu != nil {
		rowmenu.Attach(r.root, menu)
	}
	// A click opens the conversation with the user, as on the user's row.
	if open != nil {
		onClick(r.root, open)
	}
	r.update(u)
	return r
}

// setDepth indents the row like its channel's row (depth is the
// channel's); the listener lies one level below the channel.
func (r *listenerRowWidgets) setDepth(depth int) {
	if r.depth != depth {
		r.depth = depth
		r.box.SetMarginStart(indentPerDepthPx * depth)
		setLevel(r.root, depth+2)
	}
}

func (r *listenerRowWidgets) update(u bus.UserInfo) {
	if r.name.Text() != u.Name {
		r.name.SetText(u.Name)
		r.avatar.SetText(u.Name)
	}
	r.recording.SetVisible(u.Recording)
	setTooltip(r.recording, iconTooltip(stateIf{u.Recording, stateRecording}))
	r.user = u
	r.describe()
}

// setVolume shows the volume of the channel on one's own row: the ear
// with the wrench while it is not 100 %, with the value in the row's
// tooltip and description.
func (r *listenerRowWidgets) setVolume(v float64) {
	if !r.self {
		return
	}
	r.listenVolume = v
	changed := !isDefaultVolume(v)
	if changed {
		r.ear.image.SetFromIconName(iconListeningAdjusted)
	} else {
		r.ear.image.SetFromIconName(iconListening)
	}
	r.ear.emblem.SetVisible(changed)
	r.describe()
}

// describe sets the row's tooltip and description: that the user
// listens and, on one's own row, a volume other than 100 %.
func (r *listenerRowWidgets) describe() {
	r.tip.set(listeningText(r.user.Name, r.self, r.listenVolume))
	r.text.apply(r.root, r.user.Name, listenerParts(r.user, r.self, r.listenVolume))
}

// listeningText says that name (oneself if self, then with a volume
// other than 100 %) listens to the row's channel.
func listeningText(name string, self bool, volume float64) string {
	if self && !isDefaultVolume(volume) {
		// TRANSLATORS: Tooltip and screen reader description of one's own
		// row in a channel one listens to without being in it, with the
		// volume set for that channel; %d is the volume in percent.
		return fmt.Sprintf(i18n.Tr("You are listening in on this channel, volume %d%%"), percent(volume))
	}
	if self {
		// TRANSLATORS: Tooltip and screen reader description of one's own
		// row in a channel one listens to without being in it.
		return i18n.Tr("You are listening in on this channel")
	}
	// TRANSLATORS: Tooltip and screen reader description of a user's row
	// in a channel they listen to without being in it; %s is the name.
	return fmt.Sprintf(i18n.Tr("%s is listening in on this channel"), name)
}

// listenerParts is a listener row's description for assistive
// technologies: that the user listens (on one's own row with a listening
// volume other than 100 %) and whether they record.
func listenerParts(u bus.UserInfo, self bool, volume float64) []part {
	parts := []part{{keyListening, listeningText(u.Name, self, volume)}}
	if u.Recording {
		parts = append(parts, part{keyRecording, stateRecording.text()})
	}
	return parts
}

// minListenVolumePercent is the left end of the listening volume slider:
// servers take a factor of 0 for "not set" and play the voice at 100 %
// (MumbleProtocol.cpp, decoding volume_adjustment).
const minListenVolumePercent = 5

// buildListenerMenu is the menu of one's own listener row: the volume of
// the channel (built like the user menu's "Volume for me", with its reset
// entry), then the entry that stops listening. set gets each new volume.
func buildListenerMenu(volume float64, set func(float64), stop func()) *gtk.PopoverMenu {
	group := gio.NewSimpleActionGroup()
	act := gio.NewSimpleAction("stop-listening", nil)
	act.ConnectActivate(func(*glib.Variant) { stop() })
	group.AddAction(act)
	root := gio.NewMenu()
	section := gio.NewMenu()
	// TRANSLATORS: Title of the volume slider in the menu of one's own row
	// in a channel one listens to.
	slider := addVolumeControl(section, group, "listen-volume", i18n.Tr("Listening Volume"), minListenVolumePercent, volume, set)
	root.AppendSection("", section)
	stopSection := gio.NewMenu()
	// TRANSLATORS: Context menu entry on one's own row in a channel one
	// listens to without being in it.
	stopSection.Append(i18n.Tr("Stop Listening"), "ctx.stop-listening")
	root.AppendSection("", stopSection)
	pm := gtk.NewPopoverMenuFromModel(root)
	pm.InsertActionGroup("ctx", group)
	pm.AddChild(slider, "listen-volume")
	return pm
}
