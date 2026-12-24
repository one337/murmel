package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/devicelist"
	"github.com/one337/murmel/internal/ui/levelmeter"
	"github.com/one337/murmel/internal/ui/weakref"
)

const (
	iconMicOn      = "audio-input-microphone-symbolic"
	iconMicOff     = "microphone-disabled-symbolic"
	iconUndeafened = "audio-volume-high-symbolic"
	iconDeafened   = "audio-volume-muted-symbolic"
	iconDropdown   = "pan-down-symbolic"

	popoverWidthPx        = 300
	deviceListMaxHeightPx = 260
	deviceNameMaxChars    = 34
	composerInsetPx       = 8 // .composer-frame margin in style.css
)

// statusBar is the voice strip pinned below the main content: self-mute
// and self-deafen toggles, each with a dropdown for device selection, the
// voice input meter (a button opening the activation threshold), and
// (right-aligned) the connection status dot - green when
// connected, red otherwise - whose tooltip shows the connection details.
// Audio widgets are fed by bus.InputLevel; the status dot by bus events
// routed through Window.
type statusBar struct {
	root       *gtk.Box
	selfMute   *gtk.ToggleButton
	selfDeafen *gtk.ToggleButton
	// micHint and outHint stand in for the toggles while there is no
	// microphone or no output.
	micHint, outHint *deviceHint
	// micMenu and outMenu pick the input and output device.
	micMenu, outMenu *gtk.MenuButton
	meter            *voiceMeter
	meterBtn         *gtk.MenuButton
	// hold shows next to the meter why the server keeps the voice from
	// being sent; the buttons only show the own choice.
	hold      *holdHint
	listen    *listenHint // the channels one listens in on
	idle      *idleMic    // the microphone while not connected
	dot       *gtk.Box
	dotHolder *gtk.Box

	settings settings.Settings
	bus      *bus.Bus
	audio    device.Opener
}

func newStatusBar(st settings.Settings, b *bus.Bus, audio device.Opener) *statusBar {
	s := &statusBar{settings: st, bus: b, audio: audio}

	s.selfMute = gtk.NewToggleButton()
	s.selfMute.SetIconName(muteIcon(false))
	s.selfMute.SetTooltipText(i18n.Tr("Mute microphone"))
	s.selfMute.ConnectToggled(func() {
		s.updateSelfMuteIcon()
	})

	s.selfDeafen = gtk.NewToggleButton()
	s.selfDeafen.SetIconName(deafenIcon(false))
	s.selfDeafen.SetTooltipText(i18n.Tr("Deafen"))
	s.selfDeafen.ConnectToggled(func() {
		s.updateSelfDeafenIcon()
	})
	// The choice from the last run; nothing is sent yet (the window
	// connects its handlers later, the connection reads it itself).
	last := settings.ParseSelfMute(st.SelfMuteState())
	s.selfMute.SetActive(last.Muted)
	s.selfDeafen.SetActive(last.Deafened)

	s.micMenu = s.newDropdown(i18n.Tr("Input device"), s.fillInputPopover)
	s.outMenu = s.newDropdown(i18n.Tr("Output device"), s.fillOutputPopover)

	s.meter = newVoiceMeter()
	meterBtn := gtk.NewMenuButton()
	s.meterBtn = meterBtn
	meterBtn.SetChild(s.meter.root)
	meterBtn.SetPopover(newRefreshingPopover(s.fillThresholdPopover))
	meterBtn.SetDirection(gtk.ArrowUp)
	meterBtn.SetVAlign(gtk.AlignFill)
	meterBtn.AddCSSClass("voice-meter-button")
	meterBtn.SetTooltipText(i18n.Tr("Voice input: grey = below threshold, green = transmitting, yellow = voice detected but not sent (muted, not allowed to speak or not connected), red = too loud. Click to set the activation threshold."))

	// The dot sits in a padded holder so the tooltip has a comfortable
	// hover target.
	s.dot = gtk.NewBox(gtk.OrientationHorizontal, 0)
	s.dot.AddCSSClass("status-dot")
	s.dot.SetVAlign(gtk.AlignCenter)
	s.dot.SetHAlign(gtk.AlignCenter)
	s.dotHolder = newDotHolder()
	s.dotHolder.AddCSSClass("status-dot-holder")
	s.dotHolder.Append(s.dot)

	// The voice controls sit at the bottom of the channel sidebar; the
	// connection dot lives in the sidebar header (Window places dotHolder).
	// The same inset as the chat's composer frame (style.css
	// .composer-frame), so both bottom edges line up across the panes.
	s.root = gtk.NewBox(gtk.OrientationHorizontal, 6)
	s.root.SetMarginTop(6)
	s.root.SetMarginBottom(composerInsetPx)
	s.root.SetMarginStart(composerInsetPx)
	s.root.SetMarginEnd(composerInsetPx)
	// Without a microphone or an output, a hint stands in for the toggle.
	s.micHint, s.outHint = newDeviceHint(b, true, gtk.ArrowUp), newDeviceHint(b, false, gtk.ArrowUp)
	s.root.Append(linkedHint(s.selfMute, s.micHint, s.micMenu))
	s.root.Append(linkedHint(s.selfDeafen, s.outHint, s.outMenu))
	meterBtn.SetHExpand(true)
	s.root.Append(meterBtn)
	s.hold = newHoldHint()
	s.root.Append(s.hold.image)
	s.listen = newListenHint(gtk.ArrowUp, s.stopListening)
	s.root.Append(s.listen.button)
	s.idle = newIdleMic(st, b, audio, s.setDevices)
	s.setDisconnected()
	return s
}

// stopListening asks to stop listening in on channels.
func (s *statusBar) stopListening(channels []bus.ChannelRef) {
	s.bus.Emit(bus.ListeningStopRequested{Channels: channels})
}

// linkedHint is linked with the device hint between the toggle and the
// arrow; only one of toggle and hint shows.
func linkedHint(toggle *gtk.ToggleButton, hint *deviceHint, menu *gtk.MenuButton) *gtk.Box {
	box := linked(toggle, menu)
	box.InsertChildAfter(hint.button, toggle)
	return box
}

// setDevices shows whether there are a microphone and an output: as the
// voice engine finds them while connected, as the idle microphone does
// otherwise.
func (s *statusBar) setDevices(in, out bus.AudioDeviceState) {
	s.micHint.show(in, s.selfMute)
	s.outHint.show(out, s.selfDeafen)
}

// linked groups a toggle and its dropdown arrow into one split button.
func linked(toggle *gtk.ToggleButton, menu *gtk.MenuButton) *gtk.Box {
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.AddCSSClass("linked")
	box.Append(toggle)
	box.Append(menu)
	return box
}

// newDropdown builds the narrow arrow button of a split button. The
// popover content is rebuilt by fill every time it opens so the device
// list reflects devices plugged in since.
func (s *statusBar) newDropdown(tooltip string, fill func(context.Context, *gtk.Box)) *gtk.MenuButton {
	btn := gtk.NewMenuButton()
	btn.SetIconName(iconDropdown)
	btn.SetTooltipText(tooltip)
	btn.SetPopover(newRefreshingPopover(fill))
	btn.SetDirection(gtk.ArrowUp)
	btn.AddCSSClass("dropdown-arrow")
	return btn
}

// newRefreshingPopover returns a popover whose content fill rebuilds every
// time it opens. fill's context ends when the popover closes.
func newRefreshingPopover(fill func(context.Context, *gtk.Box)) *gtk.Popover {
	content := gtk.NewBox(gtk.OrientationVertical, 6)
	content.SetSizeRequest(popoverWidthPx, -1)
	content.SetMarginTop(6)
	content.SetMarginBottom(6)
	content.SetMarginStart(6)
	content.SetMarginEnd(6)

	pop := gtk.NewPopover()
	pop.SetChild(content)
	closed := func() {}
	pop.ConnectShow(func() {
		closed()
		for c := content.FirstChild(); c != nil; c = content.FirstChild() {
			content.Remove(c)
		}
		var ctx context.Context
		ctx, closed = context.WithCancel(context.Background())
		fill(ctx, content)
	})
	pop.ConnectUnmap(func() { closed() })
	return pop
}

func (s *statusBar) fillInputPopover(ctx context.Context, box *gtk.Box) {
	s.fillDevicePopover(ctx, box, i18n.Tr("Input Device"), s.settings.AudioInputDevice, s.settings.SetAudioInputDevice,
		func(list *device.List) []device.Info {
			var infos []device.Info
			for _, d := range list.Capture {
				// PulseAudio/PipeWire "Monitor of …" sources record an
				// output, not a microphone.
				if !strings.HasPrefix(d.Name, "Monitor of ") {
					infos = append(infos, d)
				}
			}
			return infos
		})
}

func (s *statusBar) fillOutputPopover(ctx context.Context, box *gtk.Box) {
	s.fillDevicePopover(ctx, box, i18n.Tr("Output Device"), s.settings.AudioOutputDevice, s.settings.SetAudioOutputDevice,
		func(list *device.List) []device.Info { return list.Playback })
}

// fillDevicePopover offers the system default and the stored device at
// once and the devices that side picks from the list as soon as the sound
// system names them; a note says when it does not answer. When devices come
// or go, the choices are made anew.
func (s *statusBar) fillDevicePopover(ctx context.Context, box *gtk.Box, title string, stored func() string, store func(string), side func(*device.List) []device.Info) {
	choices := newDeviceChoices(stored(), store)
	var known []device.Info
	filled := false
	silent := gtk.NewLabel(i18n.Tr("The sound system is not responding."))
	silent.SetXAlign(0)
	silent.SetWrap(true)
	silent.AddCSSClass("dimmed")
	silent.SetVisible(false)
	box.Append(heading(title))
	box.Append(choices.root)
	box.Append(silent)
	devicelist.Follow(ctx, s.bus, s.audio, func(list *device.List) {
		silent.SetVisible(list == nil)
		if list == nil {
			return
		}
		infos := side(list)
		if filled {
			if slices.EqualFunc(known, infos, func(a, b device.Info) bool { return a.Name == b.Name }) {
				return // nothing new on this side
			}
			old := choices
			choices = newDeviceChoices(stored(), store)
			box.InsertChildAfter(choices.root, old.root)
			box.Remove(old.root)
		}
		known, filled = infos, true
		choices.add(infos)
	})
}

func (s *statusBar) fillThresholdPopover(_ context.Context, box *gtk.Box) {
	box.Append(heading(i18n.Tr("Activation Threshold")))
	box.Append(levelmeter.New(s.settings, s.bus, s.audio).Root())
	hint := gtk.NewLabel(i18n.Tr("Speak normally and drag the handle just below your speech level: everything louder than the handle is transmitted. Red means the input is too loud."))
	hint.SetWrap(true)
	hint.SetMaxWidthChars(36)
	hint.SetXAlign(0)
	hint.AddCSSClass("caption")
	hint.AddCSSClass("dimmed")
	box.Append(hint)

	box.Append(gtk.NewSeparator(gtk.OrientationHorizontal))
	box.Append(heading(i18n.Tr("Processing")))

	noise := gtk.NewDropDownFromStrings([]string{i18n.Tr("Off"), i18n.Tr("Low"), i18n.Tr("Moderate"), i18n.Tr("High"), i18n.Tr("Very High")})
	noise.SetSelected(uint(min(4, max(0, s.settings.NoiseSuppression()))))
	noise.SetVAlign(gtk.AlignCenter)
	coreglib.BaseObject(noise).NotifyProperty("selected", func() {
		s.settings.SetNoiseSuppression(int(noise.Selected()))
	})
	box.Append(settingLine(i18n.Tr("Noise Suppression"), noise))

	echo := gtk.NewSwitch()
	echo.SetActive(s.settings.EchoCancellation())
	echo.SetVAlign(gtk.AlignCenter)
	echo.SetTooltipText(i18n.Tr("For speakers instead of a headset"))
	coreglib.BaseObject(echo).NotifyProperty("active", func() {
		s.settings.SetEchoCancellation(echo.Active())
	})
	box.Append(settingLine(i18n.Tr("Echo Cancellation"), echo))
}

// settingLine is a label with its control right-aligned.
func settingLine(title string, control gtk.Widgetter) *gtk.Box {
	l := gtk.NewLabel(title)
	l.SetXAlign(0)
	l.SetHExpand(true)
	line := gtk.NewBox(gtk.OrientationHorizontal, 12)
	line.Append(l)
	line.Append(control)
	return line
}

func heading(text string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass("heading")
	l.SetXAlign(0)
	return l
}

// deviceChoices offers "System default" and the sound devices as a radio
// group; picking one stores its name (or "" for the default). Long lists
// scroll, long names are ellipsized (full name in the tooltip).
type deviceChoices struct {
	root    *gtk.ScrolledWindow
	box     *gtk.Box
	store   func(string)
	current string           // the stored device when the choices were made
	first   *gtk.CheckButton // the system default, leads the group
	chosen  *gtk.CheckButton // the stored device (or the system default)
	// filling: the choice moves by itself, not by the user. Shared with the
	// entries' closures, which must not hold the widgets.
	filling *bool
}

// newDeviceChoices begins with the system default and the stored device.
func newDeviceChoices(current string, store func(string)) *deviceChoices {
	c := &deviceChoices{box: gtk.NewBox(gtk.OrientationVertical, 2), store: store, current: current, filling: new(bool)}
	c.first = c.choice(i18n.Tr("System default"), "", current == "", nil)
	c.chosen = c.first
	if current != "" {
		c.chosen = c.choice(current, current, true, c.first)
	}

	c.root = gtk.NewScrolledWindow()
	c.root.SetChild(c.box)
	c.root.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	c.root.SetPropagateNaturalHeight(true)
	c.root.SetMaxContentHeight(deviceListMaxHeightPx)
	return c
}

// choice makes the entry for value below after (nil: at the top).
func (c *deviceChoices) choice(label, value string, active bool, after *gtk.CheckButton) *gtk.CheckButton {
	text := gtk.NewLabel(label)
	text.SetEllipsize(pango.EllipsizeEnd)
	text.SetMaxWidthChars(deviceNameMaxChars)
	text.SetXAlign(0)
	cb := gtk.NewCheckButton()
	cb.SetChild(text)
	cb.SetTooltipText(label)
	if c.first != nil {
		cb.SetGroup(c.first)
	}
	cb.SetActive(active)
	store, filling := c.store, c.filling
	self := weakref.New(cb)
	cb.ConnectToggled(func() {
		self.Do(func(cb *gtk.CheckButton) {
			if cb.Active() && !*filling {
				store(value)
			}
		})
	})
	if after == nil {
		c.box.Prepend(cb)
	} else {
		c.box.InsertChildAfter(cb, after)
	}
	return cb
}

// add offers infos, in their order. The entries already there stay, and
// with them the choice and the focus; only a stored device that is gone
// gives way to the system default, which is used instead.
func (c *deviceChoices) add(infos []device.Info) {
	after, found := c.first, c.current == ""
	for _, d := range infos {
		if !found && d.Name == c.current {
			found, after = true, c.chosen
			continue
		}
		after = c.choice(d.Name, d.Name, false, after)
	}
	if !found {
		c.useDefault()
	}
}

// useDefault marks the system default in place of the stored device, which
// is gone (unplugged), and says why. The device stays stored: it is used
// again once it is back.
func (c *deviceChoices) useDefault() {
	gone, focused := c.chosen, c.chosen.HasFocus()
	*c.filling = true
	c.first.SetActive(true)
	*c.filling = false
	c.chosen = c.first
	if focused {
		c.first.GrabFocus()
	}
	c.box.Remove(gone)

	text := c.first.Child().(*gtk.Label)
	name := text.Text()
	reason := fmt.Sprintf(i18n.Tr("%s is not available"), c.current)
	note := gtk.NewLabel(reason)
	note.SetXAlign(0)
	note.SetWrap(true)
	note.SetWrapMode(pango.WrapWordChar)
	note.SetMaxWidthChars(deviceNameMaxChars)
	note.AddCSSClass("caption")
	note.AddCSSClass("dimmed")
	c.first.SetChild(nil)
	lines := gtk.NewBox(gtk.OrientationVertical, 0)
	lines.Append(text)
	lines.Append(note)
	c.first.SetChild(lines)
	c.first.SetTooltipText(name + "\n" + reason)
	c.first.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(name), *coreglib.NewValue(reason)})
}

// muteIcon is the icon of a mute toggle: a crossed-out microphone while
// muted.
func muteIcon(muted bool) string {
	if muted {
		return iconMicOff
	}
	return iconMicOn
}

// deafenIcon is the icon of the deafen toggle, the speaker pair of GNOME's
// quick settings: a muted speaker while deafened.
func deafenIcon(deafened bool) string {
	if deafened {
		return iconDeafened
	}
	return iconUndeafened
}

func (s *statusBar) updateSelfMuteIcon() {
	s.selfMute.SetIconName(muteIcon(s.selfMute.Active()))
}

func (s *statusBar) updateSelfDeafenIcon() {
	s.selfDeafen.SetIconName(deafenIcon(s.selfDeafen.Active()))
}

// SetSelfMuted and SelfMuted are the user's own mute choice.
func (s *statusBar) SetSelfMuted(muted bool) { s.selfMute.SetActive(muted) }
func (s *statusBar) SelfMuted() bool         { return s.selfMute.Active() }

// SetSelfDeafened and SelfDeafened mirror SetSelfMuted.
func (s *statusBar) SetSelfDeafened(deafened bool) { s.selfDeafen.SetActive(deafened) }
func (s *statusBar) SelfDeafened() bool            { return s.selfDeafen.Active() }

// pushLevel feeds the voice meter.
func (s *statusBar) pushLevel(ev bus.InputLevel) {
	s.meter.push(ev)
}

// stopIdleMic releases the microphone (window closed).
func (s *statusBar) stopIdleMic() { s.idle.stop() }

// newDotHolder is the connection dot's box: an image for screen readers,
// which skip a plain box. The role can only be given when the box is
// created, hence the builder.
func newDotHolder() *gtk.Box {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkBox" id="dot">
<property name="accessible-role">img</property></object></interface>`)
	return b.GetObject("dot").Cast().(*gtk.Box)
}

// describe gives w the description text for screen readers, or none.
func describe(w *gtk.Widget, text string) {
	if text == "" {
		w.ResetProperty(gtk.AccessiblePropertyDescription)
		return
	}
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(text)})
}

// setDot shows the state of the connection. For screen readers the
// tooltip's first line is the dot's name and desc its description (without
// one GTK takes the whole tooltip, unless that is only the name).
func (s *statusBar) setDot(connected bool, tooltip, desc string) {
	s.dot.RemoveCSSClass("delayed")
	if connected {
		s.dot.RemoveCSSClass("disconnected")
		s.dot.AddCSSClass("connected")
	} else {
		s.dot.RemoveCSSClass("connected")
		s.dot.AddCSSClass("disconnected")
	}
	s.dotHolder.SetTooltipText(tooltip)
	name, _, _ := strings.Cut(tooltip, "\n")
	s.dotHolder.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(name)})
	describe(&s.dotHolder.Widget, desc)
}

func (s *statusBar) setConnected() {
	// The voice engine captures now. What the idle microphone found stays
	// until the engine tells.
	s.idle.stop()
	s.setDot(true, i18n.Tr("Connected"), "")
}

// setInfo refreshes the connection details shown in the dot's tooltip.
func (s *statusBar) setInfo(ev bus.ConnectionInfo) {
	// TRANSLATORS: %s is the server's address or the user's own name for it.
	lines := []string{fmt.Sprintf(i18n.Tr("Connected to %s"), cmp.Or(ev.Label, ev.Address))}
	address := addressText(ev.Address)
	if ev.Label != "" {
		lines = append(lines, address)
	}
	if ev.Username != "" {
		lines = append(lines, fmt.Sprintf(i18n.Tr("User: %s"), ev.Username))
	}
	if ev.Channel != "" {
		lines = append(lines, fmt.Sprintf(i18n.Tr("Channel: %s"), ev.Channel))
	}
	if ev.ServerVersion != "" {
		lines = append(lines, fmt.Sprintf(i18n.Tr("Server: Mumble %s"), ev.ServerVersion))
	}
	transport := i18n.Tr("UDP")
	if ev.Transport != "udp" {
		transport = i18n.Tr("TCP (UDP unavailable)")
	}
	lines = append(lines, fmt.Sprintf(i18n.Tr("Voice: %s"), transport))
	desc := address
	if ev.VoiceDelayed {
		// The line in the channel chat says the same.
		delayed := i18n.Tr("UDP does not get through. Voice goes over TCP and may be delayed.")
		lines = append(lines, delayed)
		desc += "\n" + delayed
	}
	if ev.Ping > 0 {
		lines = append(lines, fmt.Sprintf(i18n.Tr("Ping: %d ms"), ev.Ping.Milliseconds()))
	}
	if ev.MaxBandwidth > 0 {
		lines = append(lines, fmt.Sprintf(i18n.Tr("Bandwidth limit: %d kbit/s"), ev.MaxBandwidth/1000))
	}
	s.setDot(true, strings.Join(lines, "\n"), desc)
	if ev.VoiceDelayed {
		s.dot.AddCSSClass("delayed")
	}
}

// addressText is a server's address as a line of a tooltip or description.
func addressText(address string) string {
	// TRANSLATORS: %s is the server's address.
	return fmt.Sprintf(i18n.Tr("Address: %s"), address)
}

// showHold shows why the server keeps the voice from being sent, next to
// the meter and in its description.
func (s *statusBar) showHold(hold serverHold) {
	s.hold.show(hold)
	describeHold(s.meterBtn, hold)
}

func (s *statusBar) setDisconnected() {
	s.setDevices(bus.AudioDeviceOK, bus.AudioDeviceOK)
	s.setDot(false, i18n.Tr("Not connected"), "")
	s.meter.reset()
	s.idle.start()
}

func (s *statusBar) setError(text string) {
	s.setDevices(bus.AudioDeviceOK, bus.AudioDeviceOK)
	s.meter.reset()
	s.idle.start()
	if text == "" {
		s.setDot(false, i18n.Tr("Connection failed"), "")
		return
	}
	s.setDot(false, fmt.Sprintf(i18n.Tr("Connection failed: %s"), text), "")
}
