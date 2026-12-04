package ui

import (
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

const iconServerHold = "changes-prevent-symbolic"

// serverHold is why the server keeps the own voice from being sent,
// whatever the own mute choice: muted or deafened by the server, or not
// allowed to speak in the channel. A lock shows it; the reasons tell them
// apart. No icon when the server holds nothing back.
type serverHold struct {
	icon    string
	reasons []string
}

func serverHoldOf(u bus.UserInfo) serverHold {
	var h serverHold
	// Being deafened by the server comes with being muted by it.
	switch {
	case u.Deafened:
		h.icon = iconServerHold
		h.reasons = append(h.reasons, i18n.Tr("Deafened on the server"))
	case u.Muted:
		h.icon = iconServerHold
		h.reasons = append(h.reasons, i18n.Tr("Muted on the server"))
	}
	if u.Suppressed {
		h.icon = iconServerHold
		h.reasons = append(h.reasons, i18n.Tr("Not allowed to speak in this channel"))
	}
	return h
}

// tooltip lists the reasons one per line; text, for assistive
// technologies, as sentences.
func (h serverHold) tooltip() string { return strings.Join(h.reasons, "\n") }
func (h serverHold) text() string    { return strings.Join(h.reasons, ". ") }

// holdHint is the small icon that shows a serverHold, named like its
// tooltip; hidden while the server holds nothing back.
type holdHint struct {
	image *gtk.Image
}

func newHoldHint() *holdHint {
	h := &holdHint{image: gtk.NewImage()}
	h.image.AddCSSClass("server-hold")
	h.image.SetVisible(false)
	return h
}

func (h *holdHint) show(hold serverHold) {
	if hold.icon == "" {
		h.image.SetVisible(false)
		h.image.SetTooltipText("")
		h.image.ResetProperty(gtk.AccessiblePropertyLabel)
		return
	}
	h.image.SetFromIconName(hold.icon)
	h.image.SetTooltipText(hold.tooltip())
	h.image.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(hold.text())})
	h.image.SetVisible(true)
}

// describeHold gives a widget the hold's reasons as its description for
// assistive technologies, or takes it away.
func describeHold(w gtk.Accessibler, hold serverHold) {
	if hold.icon == "" {
		w.ResetProperty(gtk.AccessiblePropertyDescription)
		return
	}
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(hold.text())})
}
