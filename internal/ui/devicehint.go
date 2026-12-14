package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// deviceHint stands in for the mute or deafen toggle of the status bar
// while there is no microphone or no output: the toggle's
// crossed-out icon, greyed out. It stays focusable; activating it does not
// mute or deafen but opens a short note with a button to the preferences
// (or, for a microphone Murmel may not use, to the instructions). While the
// sound system does not answer there is nothing to choose: no button.
type deviceHint struct {
	button *gtk.MenuButton
	title  *gtk.Label
	body   *gtk.Label
	action *gtk.Button
	input  bool
	// shown is shared with the action button's closure, which must not
	// hold the widgets (see internal/ui/weakref).
	shown *hintShown
}

// hintShown is what a device hint shows: its state and the preferences
// page its button opens; toast is the window's notice about the missing
// device, closed when the hint opens (its own button says the same).
type hintShown struct {
	state bus.AudioDeviceState
	page  string
	toast *deviceToast
}

// deviceToast holds the window's notice about a missing device while it
// shows.
type deviceToast struct{ t *adw.Toast }

// dismiss closes the notice if it shows.
func (d *deviceToast) dismiss() {
	if d != nil && d.t != nil {
		d.t.Dismiss()
		d.t = nil
	}
}

// newDeviceHint makes the hint for the microphone (input) or the output;
// its note opens in direction (up below the channel tree, down in the
// chat header).
func newDeviceHint(b *bus.Bus, input bool, direction gtk.ArrowType) *deviceHint {
	h := &deviceHint{input: input, button: gtk.NewMenuButton(), shown: &hintShown{}}
	icon := iconDeafened
	if input {
		icon = iconMicOff
	}
	img := gtk.NewImageFromIconName(icon)
	img.AddCSSClass("dimmed")
	h.button.SetChild(img)
	h.button.SetDirection(direction)
	h.button.AddCSSClass("device-hint")
	h.button.SetVisible(false)

	box := gtk.NewBox(gtk.OrientationVertical, 6)
	box.SetMarginTop(6)
	box.SetMarginBottom(6)
	box.SetMarginStart(6)
	box.SetMarginEnd(6)
	h.title = gtk.NewLabel("")
	h.title.SetXAlign(0)
	h.title.AddCSSClass("heading")
	h.body = gtk.NewLabel("")
	h.body.SetXAlign(0)
	h.body.SetWrap(true)
	h.body.SetMaxWidthChars(28)
	h.body.AddCSSClass("dimmed")
	h.action = gtk.NewButton()
	h.action.SetHAlign(gtk.AlignEnd)
	h.action.SetMarginTop(6)
	box.Append(h.title)
	box.Append(h.body)
	box.Append(h.action)
	pop := gtk.NewPopover()
	pop.SetChild(box)
	h.button.SetPopover(pop)
	// The preferences open by the app's action; the instructions come
	// from the connection.
	shown, popRef := h.shown, weakref.New(pop)
	pop.ConnectShow(func() { shown.toast.dismiss() })
	h.action.ConnectClicked(func() {
		popRef.Do(func(p *gtk.Popover) {
			p.Popdown()
			if shown.state != bus.AudioDeviceNotAllowed {
				_ = p.ActivateAction("app.preferences-page", glib.NewVariantString(shown.page))
			}
		})
		if shown.state == bus.AudioDeviceNotAllowed {
			b.Emit(bus.AudioPermissionHelpRequested{})
		}
	})
	return h
}

// show puts the hint for state in place of toggle (bus.AudioDeviceOK: the
// toggle again).
func (h *deviceHint) show(state bus.AudioDeviceState, toggle *gtk.ToggleButton) {
	h.shown.state = state
	if state == bus.AudioDeviceOK {
		h.button.SetVisible(false)
		toggle.SetVisible(true)
		return
	}
	var title, body string
	page := PrefsOutputPage
	switch {
	case state == bus.AudioDeviceNotAllowed:
		title = i18n.Tr("Microphone Not Allowed")
		body = i18n.Tr("As a Snap, Murmel needs your permission to use the microphone.")
	case state == bus.AudioSystemSilent:
		// TRANSLATORS: Heading of the note at the microphone and speaker
		// buttons while the computer's sound system is stuck.
		title = i18n.Tr("No sound possible")
		body = i18n.Tr("This computer’s sound system is not responding. Murmel keeps trying.")
	case h.input:
		title = i18n.Tr("No microphone found")
		body = i18n.Tr("The others hear you once a microphone is connected.")
		page = PrefsInputPage
	default:
		title = i18n.Tr("No sound output found")
		body = i18n.Tr("You hear the others once speakers or headphones are connected.")
	}
	h.title.SetLabel(title)
	h.body.SetLabel(body)
	// GTK names a button that shows only an icon by its tooltip; the note
	// is its description.
	h.button.SetTooltipText(title)
	h.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(body)})
	h.shown.page = page
	if state == bus.AudioDeviceNotAllowed {
		h.action.SetLabel(i18n.Tr("Instructions"))
	} else {
		h.action.SetLabel(i18n.Tr("Preferences"))
	}
	h.action.SetVisible(state != bus.AudioSystemSilent)
	toggle.SetVisible(false)
	h.button.SetVisible(true)
}

// missingDeviceToast tells, once per connection, that the microphone or
// the output (or both) is missing, with a button to their preferences; nil
// when nothing is missing. A microphone Murmel may not use gets the
// instructions instead (see the connection).
func missingDeviceToast(ev bus.AudioDevices) *adw.Toast {
	in, out := ev.Input == bus.AudioDeviceMissing, ev.Output == bus.AudioDeviceMissing
	var text string
	page := PrefsInputPage
	switch {
	case in && out:
		// TRANSLATORS: One-line notification with a button; keep it under about 20 characters.
		text = i18n.Tr("No audio device")
	case in:
		// TRANSLATORS: One-line notification with a button; keep it under about 20 characters.
		text = i18n.Tr("No microphone")
	case out:
		// TRANSLATORS: One-line notification with a button; keep it under about 20 characters.
		text = i18n.Tr("No sound output")
		page = PrefsOutputPage
	default:
		return nil
	}
	toast := adw.NewToast(text)
	toast.SetTimeout(8)
	toast.SetButtonLabel(i18n.Tr("Preferences"))
	toast.SetActionName("app.preferences-page")
	toast.SetActionTargetValue(glib.NewVariantString(page))
	return toast
}
