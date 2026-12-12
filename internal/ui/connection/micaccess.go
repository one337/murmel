package connection

import (
	"errors"
	"log/slog"
	"os"
	"os/exec"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// snapConnectCommand gives a Snap the microphone.
const snapConnectCommand = "snap connect murmel:audio-record"

// snapRecordAllowed reports whether Murmel may use the microphone: outside
// a Snap always; in a Snap when its audio-record plug is connected, as
// snapctl tells. When snapctl gives no answer, the microphone is tried.
func snapRecordAllowed() bool {
	if _, ok := os.LookupEnv("SNAP_NAME"); !ok {
		return true
	}
	err := exec.Command("snapctl", "is-connected", "audio-record").Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false
	default:
		slog.Info("snapctl gave no answer about the microphone", "err", err)
		return true
	}
}

// captureAllowed is the voice engine's question whether the microphone may
// be used. It runs off the main loop.
func (c *Controller) captureAllowed() bool { return c.recordAllowed() }

// subscribeMicAccess shows the instructions when a connection may not use
// the microphone (once per connection) and when the user asks for them
// again.
func (c *Controller) subscribeMicAccess() {
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev bus.AudioDevices) {
		if ev.Input != bus.AudioDeviceNotAllowed || c.micAccessShown {
			return
		}
		c.micAccessShown = true
		c.showMicAccess()
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, func(bus.AudioPermissionHelpRequested) { c.showMicAccess() })
}

// showMicAccess says how to allow the microphone. Check Again asks once
// more; allowed by then, the connection's voice engine opens the
// microphone, otherwise the instructions show again.
func (c *Controller) showMicAccess() {
	alert := adw.NewAlertDialog(i18n.Tr("Microphone Not Allowed"),
		i18n.Tr("The others can’t hear you: as a Snap, Murmel needs your permission to use the microphone. Allow “Record audio” in your system settings’ app permissions, or run this command in a terminal:"))
	box := gtk.NewBox(gtk.OrientationVertical, 12)
	cmdBox := gtk.NewBox(gtk.OrientationHorizontal, 0)
	cmdBox.AddCSSClass("card")
	cmdBox.SetHAlign(gtk.AlignCenter)
	cmd := gtk.NewLabel(snapConnectCommand)
	cmd.AddCSSClass("monospace")
	cmd.SetWrap(true)
	cmd.SetWrapMode(pango.WrapWordChar)
	cmd.SetMaxWidthChars(20)
	cmd.SetXAlign(0)
	cmd.SetSelectable(true)
	// Selectable with the mouse; the keyboard reaches the copy button
	// instead, so the dialog does not open with the command selected.
	cmd.SetFocusable(false)
	cmd.SetMarginTop(6)
	cmd.SetMarginBottom(6)
	cmd.SetMarginStart(10)
	cmd.SetMarginEnd(4)
	cmdBox.Append(cmd)
	copyBtn := gtk.NewButtonFromIconName("edit-copy-symbolic")
	copyBtn.AddCSSClass("flat")
	copyBtn.SetVAlign(gtk.AlignCenter)
	copyText := i18n.Tr("Copy Command")
	copyBtn.SetTooltipText(copyText)
	copyBtn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(copyText)})
	copyBtn.ConnectClicked(func() {
		gtk.BaseWidget(c.win).Clipboard().SetText(snapConnectCommand)
	})
	cmdBox.Append(copyBtn)
	box.Append(cmdBox)
	then := gtk.NewLabel(i18n.Tr("Then choose Check Again."))
	then.SetWrap(true)
	then.SetJustify(gtk.JustifyCenter)
	box.Append(then)
	alert.SetExtraChild(box)
	alert.AddResponse("close", i18n.Tr("_Close"))
	alert.AddResponse("check", i18n.Tr("Check _Again"))
	alert.SetResponseAppearance("check", adw.ResponseSuggested)
	alert.SetDefaultResponse("check")
	alert.SetCloseResponse("close")
	alert.ConnectResponse(func(response string) {
		if response != "check" {
			return
		}
		go func() {
			allowed := c.recordAllowed()
			glib.IdleAdd(func() bool {
				if !allowed {
					c.showMicAccess()
					return false
				}
				c.mu.Lock()
				eng := c.voiceEngine
				c.mu.Unlock()
				if eng != nil {
					eng.AllowCapture()
				}
				return false
			})
		}()
	})
	alert.Present(c.win)
}
