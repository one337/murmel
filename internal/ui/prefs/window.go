// Package prefs implements the application preferences.
// It is an adw.PreferencesDialog over the main window with five pages
// covering identity, audio input, audio output, chat and general settings.
// All widgets bind directly to the Settings module with instant-apply.
package prefs

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/effects"
	"github.com/one337/murmel/internal/audio/engine"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/chat"
	"github.com/one337/murmel/internal/ui/clock"
	"github.com/one337/murmel/internal/ui/devicelist"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/identities"
	"github.com/one337/murmel/internal/ui/levelmeter"
	"github.com/one337/murmel/internal/ui/secrets"
	"github.com/one337/murmel/internal/ui/shortcuts"
	"github.com/one337/murmel/internal/ui/standardname"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Window is the preferences dialog. It is not reused: create a new one each
// time the user opens Preferences. Present it with w.Present(parent).
type Window struct {
	*adw.PreferencesDialog
	// moveRow names passwords left in the unencrypted file; moveButton,
	// the row below it, moves them to the keyring.
	moveRow    *adw.ActionRow
	moveButton *adw.ButtonRow
}

// Shortcuts is the global shortcuts as the preferences show them (the
// main window owns them); nil hides the group.
type Shortcuts interface {
	Available() (available, known bool)
	Shortcuts() []shortcuts.Shortcut
	Bindings() []shortcuts.Binding
	IsSetUp() bool
	Busy() bool
	SetUp()
	OnChange(f func()) (remove func())
}

// New constructs the preferences dialog. It does not present itself.
// passwords tells where passwords are saved; audio lists the sound
// devices and opens the microphone test.
func New(st settings.Settings, m *certs.Manager, passwords secrets.Passwords, player *effects.Player, audio device.Opener, b *bus.Bus, sc Shortcuts) *Window {
	pw := adw.NewPreferencesDialog()
	pw.SetTitle(i18n.Tr("Preferences"))
	pw.SetSearchEnabled(false)

	identity, _ := identityPage(st, m, pw)
	pw.Add(identity)
	input, showInputs := audioInputPage(st, audio, b, sc, pw)
	output, showOutputs := audioOutputPage(st)
	pw.Add(input)
	pw.Add(output)
	// One question for both pages, asked again when devices come or go. Its
	// answer may come after the preferences are closed.
	ctx, cancel := context.WithCancel(context.Background())
	onClose(pw, cancel)
	devicelist.Follow(ctx, b, audio, func(list *device.List) {
		showInputs(list)
		showOutputs(list)
	})
	pw.Add(chatPage(st, b, pw))
	general := generalPage(st, player, pw, sc, filepath.Join(m.DataDir(), "sounds"))
	pwGroup, rows := passwordsGroup(passwords, st, b, pw)
	general.Add(pwGroup)
	pw.Add(general)

	return &Window{PreferencesDialog: pw, moveRow: rows.move, moveButton: rows.moveButton}
}

// shown is the dialog Show presented and that is still open.
var shown *Window

// Show presents the preferences over parent and returns them, or returns
// nil and does nothing while they are already open: Ctrl+, also fires
// while the dialog has the focus. Main loop only.
func Show(parent gtk.Widgetter, st settings.Settings, m *certs.Manager, passwords secrets.Passwords, player *effects.Player, audio device.Opener, b *bus.Bus, sc Shortcuts) *Window {
	if shown != nil {
		return nil
	}
	w := New(st, m, passwords, player, audio, b, sc)
	shown = w
	onClose(w.PreferencesDialog, func() { shown = nil })
	w.Present(parent)
	return w
}

// ShowPage turns the open preferences to the page named name; "" or no
// open preferences change nothing. ui.PrefsMovePasswords turns to the
// general page and puts the focus on the row that names passwords left in
// the file, while it is shown, scrolled so that the button row below it
// is in view too.
func ShowPage(name string) {
	if shown == nil || name == "" {
		return
	}
	if name != ui.PrefsMovePasswords {
		shown.SetVisiblePageName(name)
		return
	}
	shown.SetVisiblePageName(ui.PrefsGeneralPage)
	if !shown.moveRow.Visible() {
		return
	}
	// The page scrolls to the focused row only once the row has its
	// place: the focus waits for the next frame.
	dialog, button := weakref.New(shown.PreferencesDialog), weakref.New(shown.moveButton)
	shown.moveRow.AddTickCallback(func(row gtk.Widgetter, _ gdk.FrameClocker) bool {
		dialog.Do(func(d *adw.PreferencesDialog) { d.SetFocus(row) })
		button.Do(func(b *adw.ButtonRow) {
			for p := gtk.BaseWidget(b).Parent(); p != nil; p = gtk.BaseWidget(p).Parent() {
				if vp, ok := p.(*gtk.Viewport); ok {
					vp.ScrollTo(b, nil)
					return
				}
			}
		})
		return false
	})
}

// onClose runs f once when the dialog is closed or destroyed, whichever
// comes first, so listeners are removed on every way the dialog goes away.
// Both handlers go with the first call: a closed dialog is freed later,
// when Go no longer holds it, and its destroy signal must not reach Go
// code then.
func onClose(d *adw.PreferencesDialog, f func()) {
	var closed, destroy coreglib.SignalHandle
	obj := coreglib.BaseObject(d)
	run := sync.OnceFunc(func() {
		obj.HandlerDisconnect(closed)
		obj.HandlerDisconnect(destroy)
		f()
	})
	closed = d.ConnectClosed(run)
	destroy = d.ConnectDestroy(run)
}

// --- Identity page ---------------------------------------------------------

// identityPage builds the Identity page of pw; it also returns the page's
// certificate list, which lives as long as pw.
func identityPage(st settings.Settings, m *certs.Manager, pw *adw.PreferencesDialog) (*adw.PreferencesPage, *certList) {
	page := adw.NewPreferencesPage()
	// TRANSLATORS: Page of the preferences. In narrow windows the five page titles
	// share one row at the bottom: one short word if possible.
	page.SetTitle(i18n.Tr("Identity"))
	page.SetName("identity")
	page.SetIconName("system-users-symbolic")

	// Default avatar: sent on every connection that has no own avatar.
	avatars := avatarpick.NewStore(filepath.Join(m.DataDir(), "avatars"))
	avatarRow := avatarpick.NewRow(i18n.Tr("Default avatar"), "", i18n.Tr("Optional - sent to servers for connections without their own avatar"),
		func(data []byte) {
			if err := avatars.Save(avatarpick.DefaultKey, data); err != nil {
				slog.Info("prefs: default avatar not saved", "err", err)
			}
		})
	avatarRow.SetData(avatars.Load(avatarpick.DefaultKey))

	name := adw.NewEntryRow()
	name.SetTitle(i18n.Tr("Default username"))
	name.SetText(standardname.Or(st.DefaultUsername()))
	avatarRow.SetName(name.Text())
	nameRef := weakref.New(name)
	name.ConnectChanged(func() {
		nameRef.Do(func(name *adw.EntryRow) {
			v := strings.TrimSpace(name.Text())
			avatarRow.SetName(v)
			if v == standardname.Name {
				v = "" // none chosen
			}
			st.SetDefaultUsername(v)
		})
	})
	standardname.Attach(name, func() {
		nameRef.Do(func(name *adw.EntryRow) {
			if strings.TrimSpace(name.Text()) == "" {
				name.SetText(standardname.Name)
			}
		})
	})

	profile := adw.NewPreferencesGroup()
	// TRANSLATORS: Group of the preferences with the default username and avatar.
	profile.SetTitle(i18n.Tr("Profile"))
	profile.SetDescription(i18n.Tr("The username is filled in for new connections. Saved connections keep theirs."))
	profile.Add(name)
	avatarRow.AddTo(profile)
	page.Add(profile)

	c := &certList{st: st, m: m, pw: weakref.New(pw)}
	c.self = weakref.Owned(pw, c)
	page.Add(c.defaultGroup())
	page.Add(c.listGroup())
	c.refresh()
	return page, c
}

// certList is the Identity page's certificate section: the default
// identity and the list of all identities with export and delete. It lives
// as long as the dialog (weakref.Owned); the closures of its widgets reach
// it through a weak pointer, and it holds the dialog only weakly.
type certList struct {
	self weak.Pointer[certList]
	st   settings.Settings
	m    *certs.Manager
	pw   weakref.Ref[*adw.PreferencesDialog]

	identities []certs.IdentityMeta
	combo      *adw.ComboRow
	comboGroup *adw.PreferencesGroup // its description notes unreadable certificates
	list       *gtk.ListBox
	rows       []gtk.Widgetter
	syncing    bool
}

func (c *certList) defaultGroup() *adw.PreferencesGroup {
	c.combo = adw.NewComboRow()
	c.combo.SetTitle(i18n.Tr("Default identity"))
	c.combo.SetUseSubtitle(true)
	coreglib.BaseObject(c.combo).NotifyProperty("selected", c.on(func(c *certList) {
		if c.syncing {
			return
		}
		sel := int(c.combo.Selected())
		if sel == 0 || sel-1 >= len(c.identities) {
			c.st.SetLastIdentity("")
			return
		}
		c.st.SetLastIdentity(c.identities[sel-1].ID)
	}))
	c.comboGroup = adw.NewPreferencesGroup()
	c.comboGroup.SetTitle(i18n.Tr("Client Certificate"))
	c.comboGroup.SetDescription(i18n.Tr("Used for new connections"))
	c.comboGroup.Add(c.combo)
	return c.comboGroup
}

func (c *certList) listGroup() *adw.PreferencesGroup {
	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Certificates"))
	group.SetDescription(i18n.Tr("Servers recognize registered accounts by their certificate. Keep a backup of the ones you use."))

	// Wide, the buttons stand beside the text; narrow, below it.
	beside, below := c.listButtons(), c.listButtons()
	beside.SetVAlign(gtk.AlignCenter)
	below.SetHomogeneous(true)
	below.SetMarginBottom(12)
	below.SetVisible(false)
	c.pw.Do(func(pw *adw.PreferencesDialog) {
		narrow := adw.NewBreakpoint(adw.NewBreakpointConditionLength(adw.BreakpointConditionMaxWidth, narrowWidth, adw.LengthUnitSp))
		narrow.AddSetter(beside, "visible", false)
		narrow.AddSetter(below, "visible", true)
		pw.AddBreakpoint(narrow)
		// Breakpoints need a minimum size; the narrowest window fits it.
		pw.SetSizeRequest(minWidth, minHeight)
	})
	group.SetHeaderSuffix(beside)
	group.Add(below)

	c.list = gtk.NewListBox()
	c.list.SetSelectionMode(gtk.SelectionNone)
	c.list.AddCSSClass("boxed-list")
	c.list.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(i18n.Tr("Certificates"))})
	group.Add(c.list)
	return group
}

// The preferences count as narrow up to narrowWidth.
const (
	narrowWidth = 500
	minWidth    = 320
	minHeight   = 200
)

// listButtons are the buttons that create and import a certificate.
func (c *certList) listButtons() *gtk.Box {
	create := gtk.NewButtonWithLabel(i18n.Tr("Create…"))
	create.SetTooltipText(i18n.Tr("Create a new certificate"))
	ws := c.self
	create.ConnectClicked(c.on(func(c *certList) {
		c.pw.Do(func(pw *adw.PreferencesDialog) {
			identities.ShowCreate(pw, c.m, "", func(meta certs.IdentityMeta) {
				if c := ws.Value(); c != nil {
					c.st.SetLastIdentity(meta.ID)
					c.refresh()
				}
			})
		})
	}))
	imp := gtk.NewButtonWithLabel(i18n.Tr("Import…"))
	imp.SetTooltipText(i18n.Tr("Import a certificate, for example a backup from the official Mumble client (.p12)"))
	imp.ConnectClicked(c.on(func(c *certList) {
		c.pw.Do(func(pw *adw.PreferencesDialog) {
			identities.Import(pw, c.m, func(meta certs.IdentityMeta, existing bool) {
				if c := ws.Value(); c != nil {
					c.st.SetLastIdentity(meta.ID)
					c.refresh()
					if existing {
						// TRANSLATORS: Shown in a one-line notification in the preferences (and as a
						// note below the account in the Server Manager); keep it short.
						c.toast(fmt.Sprintf(i18n.Tr("This certificate is already saved as “%s”."), meta.Name))
					} else {
						// TRANSLATORS: One-line notification; keep it under about 40 characters
						// besides the name in %s.
						c.toast(fmt.Sprintf(i18n.Tr("Imported identity %s"), meta.Name))
					}
				}
			})
		})
	}))
	buttons := gtk.NewBox(gtk.OrientationHorizontal, 6)
	buttons.Append(create)
	buttons.Append(imp)
	return buttons
}

// refresh re-reads the identity store into the combo and the list.
func (c *certList) refresh() {
	list, err := c.m.List()
	if err != nil {
		slog.Warn("prefs: identities not listed", "err", err)
	}
	slices.SortFunc(list, func(a, b certs.IdentityMeta) int { return a.Created.Compare(b.Created) })
	c.identities = list

	c.syncing = true
	names := []string{i18n.Tr("Anonymous")}
	selected := uint(0)
	for i, meta := range list {
		names = append(names, meta.Name)
		if meta.ID == c.st.LastIdentity() {
			selected = uint(i + 1)
		}
	}
	c.combo.SetModel(gtk.NewStringList(names))
	c.combo.SetSelected(selected)
	c.syncing = false
	// Unreadable certificates: the default stays as it is.
	c.combo.SetSensitive(err == nil)
	if err != nil {
		c.comboGroup.SetDescription(i18n.Tr("Your certificates could not be read."))
	} else {
		c.comboGroup.SetDescription(i18n.Tr("Used for new connections"))
	}

	for _, r := range c.rows {
		c.list.Remove(r)
	}
	c.rows = nil
	if err != nil {
		unreadable := adw.NewActionRow()
		unreadable.SetUseMarkup(false) // the error names a path
		unreadable.SetTitle(i18n.Tr("Your certificates could not be read."))
		unreadable.SetSubtitle(err.Error())
		unreadable.AddPrefix(gtk.NewImageFromIconName("dialog-warning-symbolic"))
		unreadable.AddCSSClass("error")
		c.add(unreadable)
		return
	}
	if len(list) == 0 {
		empty := adw.NewActionRow()
		empty.SetTitle(i18n.Tr("No certificates yet"))
		empty.SetSubtitle(i18n.Tr("Without one you connect anonymously and cannot register on servers."))
		c.add(empty)
		return
	}
	for _, meta := range list {
		c.add(c.certRow(meta))
	}
}

// on returns a callback that runs fn with the list while it exists.
func (c *certList) on(fn func(c *certList)) func() {
	ws := c.self
	return func() {
		if c := ws.Value(); c != nil {
			fn(c)
		}
	}
}

// toast shows text on the dialog while it is open.
func (c *certList) toast(text string) {
	c.pw.Do(func(pw *adw.PreferencesDialog) { pw.AddToast(plainToast(text)) })
}

func (c *certList) add(w gtk.Widgetter) {
	c.list.Append(w)
	c.rows = append(c.rows, w)
}

// plainToast is a toast whose text is shown as written: identity names
// and error messages may contain & or <.
func plainToast(text string) *adw.Toast {
	t := adw.NewToast(text)
	t.SetUseMarkup(false)
	return t
}

func (c *certList) certRow(meta certs.IdentityMeta) *adw.ActionRow {
	row := adw.NewActionRow()
	row.SetUseMarkup(false) // name and e-mail may come from an imported certificate
	row.SetTitle(meta.Name)
	sub := fmt.Sprintf(i18n.Tr("Created %s"), clock.Date(meta.Created))
	if ident, err := c.m.Load(meta.ID); err == nil && ident.Certificate != nil {
		sub += " · " + shortFingerprint(certs.Fingerprint(ident.Certificate))
	}
	if meta.Email != "" {
		sub += " · " + meta.Email
	}
	row.SetSubtitle(sub)
	row.AddPrefix(gtk.NewImageFromIconName("application-certificate-symbolic"))

	export := gtk.NewButtonFromIconName("document-save-symbolic")
	export.AddCSSClass("flat")
	export.SetVAlign(gtk.AlignCenter)
	export.SetTooltipText(i18n.Tr("Back up as a password-protected .p12 file, including the private key"))
	export.ConnectClicked(c.on(func(c *certList) {
		c.pw.Do(func(pw *adw.PreferencesDialog) {
			identities.Export(pw, c.m, meta, func(exposed bool, err error) {
				c.toast(exportResult(meta, err))
				if err == nil && exposed {
					c.pw.Do(func(pw *adw.PreferencesDialog) { identities.WarnExposedBackup(pw) })
				}
			})
		})
	}))
	del := gtk.NewButtonFromIconName("user-trash-symbolic")
	del.AddCSSClass("flat")
	del.SetVAlign(gtk.AlignCenter)
	del.SetTooltipText(i18n.Tr("Delete certificate"))
	del.ConnectClicked(c.on(func(c *certList) { c.confirmDelete(meta) }))
	row.AddSuffix(export)
	row.AddSuffix(del)
	return row
}

// exportResult is the toast after exporting meta.
func exportResult(meta certs.IdentityMeta, err error) string {
	if err != nil {
		// TRANSLATORS: One-line notification; keep the text before %v short: %v is an
		// error message.
		return fmt.Sprintf(i18n.Tr("Export failed: %v"), err)
	}
	// TRANSLATORS: One-line notification; keep it under about 40 characters
	// besides the name in %s.
	return fmt.Sprintf(i18n.Tr("Exported identity %s"), meta.Name)
}

func (c *certList) confirmDelete(meta certs.IdentityMeta) {
	ws := c.self
	alert := adw.NewAlertDialog(fmt.Sprintf(i18n.Tr("Delete “%s”?"), meta.Name),
		i18n.Tr("Servers on which you registered with this certificate will no longer recognize you. Export it first if you might need it again. This cannot be undone."))
	alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	alert.AddResponse("delete", i18n.Tr("_Delete"))
	alert.SetResponseAppearance("delete", adw.ResponseDestructive)
	alert.SetDefaultResponse("cancel")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(r string) {
		c := ws.Value()
		if c == nil || r != "delete" {
			return
		}
		if err := c.m.Delete(meta.ID); err != nil {
			// TRANSLATORS: One-line notification; keep the text before %v short: %v is an
			// error message.
			c.toast(fmt.Sprintf(i18n.Tr("Delete failed: %v"), err))
			return
		}
		if c.st.LastIdentity() == meta.ID {
			c.st.SetLastIdentity("")
		}
		c.refresh()
		// TRANSLATORS: One-line notification; keep it under about 40 characters
		// besides the name in %s.
		c.toast(fmt.Sprintf(i18n.Tr("Deleted identity %s"), meta.Name))
	})
	c.pw.Do(func(pw *adw.PreferencesDialog) { alert.Present(pw) })
}

// shortFingerprint shows the first bytes of a grouped-hex fingerprint.
func shortFingerprint(fp string) string {
	const shown = 8 // bytes
	parts := strings.FieldsFunc(fp, func(r rune) bool { return r == ':' || r == ' ' })
	if len(parts) > shown {
		parts = parts[:shown]
	}
	return strings.ToUpper(strings.Join(parts, ":")) + "…"
}

// --- Audio Input page ------------------------------------------------------

// audioInputPage builds the Input page; showDevices fills its device row
// (see deviceRow).
func audioInputPage(st settings.Settings, audio device.Opener, b *bus.Bus, sc Shortcuts, pw *adw.PreferencesDialog) (page *adw.PreferencesPage, showDevices func(*device.List)) {
	page = adw.NewPreferencesPage()
	// TRANSLATORS: Preferences page with the microphone settings. In narrow
	// windows the five page titles share one row at the bottom: one short word
	// if possible.
	page.SetTitle(i18n.Tr("Input"))
	page.SetName(ui.PrefsInputPage)
	page.SetIconName("audio-input-microphone-symbolic")

	devGroup := adw.NewPreferencesGroup()
	devGroup.SetTitle(i18n.Tr("Capture Device"))
	row, fill := deviceRow(st.AudioInputDevice, st.SetAudioInputDevice,
		func(list *device.List) []device.Info { return list.Capture })
	devGroup.Add(row)

	noise := adw.NewComboRow()
	noise.SetTitle(i18n.Tr("Noise Suppression"))
	noise.SetUseSubtitle(true)
	// TRANSLATORS: Description of the Capture Device group in Preferences,
	// about its row "Noise Suppression".
	devGroup.SetDescription(i18n.Tr("Noise suppression removes steady background noise such as fans, hum or traffic from your voice."))
	noise.SetModel(gtk.NewStringList([]string{i18n.Tr("Off"), i18n.Tr("Low"), i18n.Tr("Moderate"), i18n.Tr("High"), i18n.Tr("Very High")}))
	noise.SetSelected(uint(min(4, max(0, st.NoiseSuppression()))))
	onNotify(noise, "selected", func(noise *adw.ComboRow) {
		st.SetNoiseSuppression(int(noise.Selected()))
	})
	devGroup.Add(noise)

	echo := adw.NewSwitchRow()
	echo.SetTitle(i18n.Tr("Echo Cancellation"))
	echo.SetSubtitle(i18n.Tr("For speakers instead of a headset: keeps the others from hearing themselves through your microphone"))
	echo.SetActive(st.EchoCancellation())
	onNotify(echo, "active", func(echo *adw.SwitchRow) {
		st.SetEchoCancellation(echo.Active())
	})
	devGroup.Add(echo)

	// When the microphone is sent.
	modes := []string{"voice-activation", "push-to-talk", "continuous"}
	modeRow := adw.NewComboRow()
	modeRow.SetTitle(i18n.Tr("Transmit"))
	modeRow.SetUseSubtitle(true)
	modeRow.SetModel(gtk.NewStringList([]string{i18n.Tr("On Voice Activity"), i18n.Tr("Push-to-Talk"), i18n.Tr("Continuously")}))
	for i, m := range modes {
		if m == st.TransmissionMode() {
			modeRow.SetSelected(uint(i))
		}
	}
	modeGroup := adw.NewPreferencesGroup()
	modeGroup.SetTitle(i18n.Tr("Sending"))
	modeGroup.Add(modeRow)
	// The group describes the chosen way of sending.
	modeRef := weakref.New(modeGroup)
	modeHint := func() {
		modeGroup, ok := modeRef.Get()
		if !ok {
			return
		}
		switch st.TransmissionMode() {
		case "push-to-talk":
			modeGroup.SetDescription(pushToTalkHint(sc))
		case "continuous":
			modeGroup.SetDescription(i18n.Tr("All the time, whatever the level"))
		default:
			modeGroup.SetDescription(i18n.Tr("When your voice is louder than the activation threshold"))
		}
	}
	modeHint()
	if sc != nil {
		onClose(pw, sc.OnChange(modeHint))
	}

	vadGroup := adw.NewPreferencesGroup()
	vadGroup.SetTitle(i18n.Tr("Voice Detection"))
	// The threshold only matters for voice activation.
	vadGroup.SetVisible(st.TransmissionMode() == "voice-activation")
	onNotify(modeRow, "selected", func(modeRow *adw.ComboRow) {
		if sel := int(modeRow.Selected()); sel < len(modes) {
			st.SetTransmissionMode(modes[sel])
			modeHint()
			vadGroup.SetVisible(modes[sel] == "voice-activation")
		}
	})

	vadGroup.SetDescription(i18n.Tr("Speak normally and drag the handle just below your speech level: everything louder than the handle is transmitted. Without a connection the meter tests the selected microphone."))
	meterBox := gtk.NewBox(gtk.OrientationVertical, 6)
	meterBox.SetMarginTop(12)
	meterBox.SetMarginBottom(12)
	meterBox.SetMarginStart(12)
	meterBox.SetMarginEnd(12)
	title := gtk.NewLabel(i18n.Tr("Activation Threshold"))
	title.SetXAlign(0)
	meterBox.Append(title)
	meter := levelmeter.New(st, b, audio)
	meterBox.Append(meter.Root())
	meterRow := gtk.NewListBoxRow()
	meterRow.SetActivatable(false)
	meterRow.SetChild(meterBox)
	vadGroup.Add(meterRow)
	vadGroup.Add(micNotAllowedRow(b, meter))

	// Audio per packet: the official client's "Audio per packet" setting.
	packetSizes := []int{1, 2, 4, 6} // 10 ms frames
	packetRow := adw.NewComboRow()
	packetRow.SetTitle(i18n.Tr("Audio per packet"))
	packetRow.SetUseSubtitle(true)
	labels := make([]string, len(packetSizes))
	for i, n := range packetSizes {
		labels[i] = fmt.Sprintf(i18n.Tr("%d ms"), n*10)
	}
	packetRow.SetModel(gtk.NewStringList(labels))
	for i, n := range packetSizes {
		if n == st.AudioPacketFrames() {
			packetRow.SetSelected(uint(i))
		}
	}
	// Quality: the Opus bitrate, like the official client's "Quality".
	quality := adw.NewSpinRow(gtk.NewAdjustment(float64(st.AudioQuality()), 32, 192, 1, 8, 0), 8, 0)
	quality.SetTitle(i18n.Tr("Quality (kb/s)"))
	qualityRef := weakref.New(quality)
	updateQualityHint := func() {
		quality, ok := qualityRef.Get()
		if !ok {
			return
		}
		total := engine.NetworkBandwidth(st.AudioQuality()*1000, st.AudioPacketFrames())
		quality.SetSubtitle(fmt.Sprintf(
			i18n.Tr("Needs about %.1f kb/s including network overhead. Servers with a lower limit reduce it automatically. Default: 40 kb/s"),
			float64(total)/1000))
	}
	updateQualityHint()
	onNotify(quality, "value", func(quality *adw.SpinRow) {
		st.SetAudioQuality(int(quality.Value()))
		updateQualityHint()
	})

	onNotify(packetRow, "selected", func(packetRow *adw.ComboRow) {
		if sel := int(packetRow.Selected()); sel < len(packetSizes) {
			st.SetAudioPacketFrames(packetSizes[sel])
			updateQualityHint()
		}
	})
	txGroup := adw.NewPreferencesGroup()
	txGroup.SetTitle(i18n.Tr("Transmission"))
	// TRANSLATORS: Description of the Transmission group in Preferences; it
	// starts with the name of the row it is about ("Audio per packet").
	txGroup.SetDescription(i18n.Tr("Audio per packet: longer packets need less bandwidth but add delay. Default: 20 ms"))
	txGroup.Add(quality)
	txGroup.Add(packetRow)

	page.Add(devGroup)
	page.Add(modeGroup)
	page.Add(vadGroup)
	page.Add(txGroup)
	return page, withSilentNote(devGroup, fill)
}

// micNotAllowedRow stands below the level meter while that has no level
// because Murmel may not use the microphone; its button opens the
// instructions how to allow it.
func micNotAllowedRow(b *bus.Bus, meter *levelmeter.Meter) *adw.ActionRow {
	row := adw.NewActionRow()
	row.SetTitle(i18n.Tr("Microphone Not Allowed"))
	row.SetSubtitle(i18n.Tr("As a Snap, Murmel needs your permission to use the microphone."))
	button := gtk.NewButtonWithLabel(i18n.Tr("Instructions"))
	button.SetVAlign(gtk.AlignCenter)
	button.ConnectClicked(func() { b.Emit(bus.AudioPermissionHelpRequested{}) })
	row.AddSuffix(button)
	row.SetVisible(false)
	ref := weakref.New(row)
	meter.OnNotAllowed(func(notAllowed bool) {
		ref.Do(func(row *adw.ActionRow) { row.SetVisible(notAllowed) })
	})
	return row
}

// pushToTalkHint names the push-to-talk key, or where to set one.
func pushToTalkHint(sc Shortcuts) string {
	if sc != nil {
		for _, b := range sc.Bindings() {
			if b.ID == shortcuts.PushToTalk && b.Trigger != "" {
				return fmt.Sprintf(i18n.Tr("While %s is held"), b.Label())
			}
		}
		if available, known := sc.Available(); known && !available {
			return i18n.Tr("Your desktop offers no global shortcuts, so push-to-talk has no key")
		}
	}
	return i18n.Tr("No key yet: set it up under General → Global Shortcuts")
}

// shortcutsGroup lists the global shortcuts with the keys the desktop
// assigned, and a button that opens the desktop's dialog to set them.
func shortcutsGroup(sc Shortcuts, pw *adw.PreferencesDialog) *adw.PreferencesGroup {
	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Global Shortcuts"))
	group.SetDescription(i18n.Tr("Work while another window has the focus. The keys are assigned in your desktop's dialog."))
	button := gtk.NewButton()
	button.AddCSSClass("flat")
	button.SetVAlign(gtk.AlignCenter)
	button.ConnectClicked(sc.SetUp)
	group.SetHeaderSuffix(button)

	rows := map[string]*gtk.Label{}
	for _, s := range sc.Shortcuts() {
		row := adw.NewActionRow()
		row.SetTitle(s.Description)
		key := gtk.NewLabel("")
		key.AddCSSClass("dimmed")
		row.AddSuffix(key)
		rows[s.ID] = key
		group.Add(row)
	}
	update := func() {
		available, known := sc.Available()
		switch {
		case known && !available:
			group.SetDescription(i18n.Tr("Your desktop offers no global shortcuts (Global Shortcuts portal)."))
			button.SetVisible(false)
		case sc.IsSetUp():
			button.SetLabel(i18n.Tr("Change…"))
		default:
			button.SetLabel(i18n.Tr("Set Up…"))
		}
		button.SetSensitive(available && !sc.Busy())
		keys := map[string]string{}
		for _, b := range sc.Bindings() {
			keys[b.ID] = b.Label()
		}
		for id, l := range rows {
			if k := keys[id]; k != "" {
				l.SetText(k)
				l.RemoveCSSClass("dimmed")
			} else {
				l.AddCSSClass("dimmed")
				l.SetText(i18n.Tr("Not assigned"))
			}
		}
	}
	update()
	onClose(pw, sc.OnChange(update))
	return group
}

// --- Audio Output page -----------------------------------------------------

// audioOutputPage builds the Output page; showDevices fills its device row
// (see deviceRow).
func audioOutputPage(st settings.Settings) (page *adw.PreferencesPage, showDevices func(*device.List)) {
	page = adw.NewPreferencesPage()
	// TRANSLATORS: Preferences page with the speaker and headphone settings. In
	// narrow windows the five page titles share one row at the bottom: one short
	// word if possible.
	page.SetTitle(i18n.Tr("Output"))
	page.SetName(ui.PrefsOutputPage)
	page.SetIconName("audio-speakers-symbolic")

	devGroup := adw.NewPreferencesGroup()
	devGroup.SetTitle(i18n.Tr("Playback Device"))
	row, fill := deviceRow(st.AudioOutputDevice, st.SetAudioOutputDevice,
		func(list *device.List) []device.Info { return list.Playback })
	devGroup.Add(row)

	page.Add(devGroup)
	page.Add(receptionGroup(st))
	page.Add(listeningGroup(st))
	return page, withSilentNote(devGroup, fill)
}

// receptionGroup holds what concerns the voices that arrive.
func receptionGroup(st settings.Base) *adw.PreferencesGroup {
	group := adw.NewPreferencesGroup()
	// TRANSLATORS: Heading of the settings for the voices received from
	// the server.
	group.SetTitle(i18n.Tr("Reception"))
	group.Add(jitterRow(st))
	return group
}

// jitterRow sets the reserve of the receive buffers.
func jitterRow(st settings.Base) *adw.SpinRow {
	// Shown in milliseconds, stored in 10 ms frames.
	row := adw.NewSpinRow(gtk.NewAdjustment(
		float64(st.JitterTargetFrames()*10), float64(settings.JitterTargetFramesMin*10),
		float64(settings.JitterTargetFramesMax*10), 10, 10, 0), 10, 0)
	row.SetTitle(i18n.Tr("Jitter Buffer (ms)"))
	row.SetSubtitle(i18n.Tr("Smallest reserve against unsteady connections; the buffer grows by itself when needed. Default: 10 ms"))
	row.SetSnapToTicks(true)
	onNotify(row, "value", func(row *adw.SpinRow) {
		st.SetJitterTargetFrames(int(row.Value()+5) / 10)
	})
	return row
}

// listenerAttenuations are the listener-attenuation setting's values, in
// the combo's order.
var listenerAttenuations = []string{"off", "talk", "always"}

// listeningGroup sets how voices from channels one only listens in on are
// played: quieter never, while someone in the own channel speaks, or
// always, and by how much.
func listeningGroup(st settings.Base) *adw.PreferencesGroup {
	group := adw.NewPreferencesGroup()
	// TRANSLATORS: Heading of the settings for voices one hears because one
	// listens in on their channel without being in it.
	group.SetTitle(i18n.Tr("Listening In"))
	group.SetDescription(i18n.Tr("Voices from channels you only listen in on"))

	mode := adw.NewComboRow()
	// TRANSLATORS: Setting under "Listening In": when those voices are played
	// quieter.
	mode.SetTitle(i18n.Tr("Make Quieter"))
	mode.SetUseSubtitle(true)
	mode.SetModel(gtk.NewStringList([]string{
		i18n.Tr("Off"),
		// TRANSLATORS: Choice of "Make Quieter": while someone in the user's own
		// channel speaks (or whispers to them).
		i18n.Tr("While Someone in Your Channel Speaks"),
		// TRANSLATORS: Choice of "Make Quieter": all the time.
		i18n.Tr("Always"),
	}))
	for i, v := range listenerAttenuations {
		if v == st.ListenerAttenuation() {
			mode.SetSelected(uint(i))
		}
	}

	amount := adw.NewSpinRow(gtk.NewAdjustment(
		float64(st.ListenerAttenuationPercent()), 10, 100, 10, 10, 0), 10, 0)
	// TRANSLATORS: Setting under "Listening In": by how many percent the
	// voices are played quieter.
	amount.SetTitle(i18n.Tr("How Much Quieter (%)"))
	amount.SetSnapToTicks(true)
	amount.SetSensitive(st.ListenerAttenuation() != "off")
	onNotify(amount, "value", func(row *adw.SpinRow) {
		st.SetListenerAttenuationPercent(int(row.Value()))
	})

	onNotify(mode, "selected", func(row *adw.ComboRow) {
		if i := int(row.Selected()); i < len(listenerAttenuations) {
			st.SetListenerAttenuation(listenerAttenuations[i])
			amount.SetSensitive(listenerAttenuations[i] != "off")
		}
	})
	group.Add(mode)
	group.Add(amount)
	return group
}

// --- Chat page -------------------------------------------------------------

func chatPage(st settings.Settings, b *bus.Bus, pw *adw.PreferencesDialog) *adw.PreferencesPage {
	page := adw.NewPreferencesPage()
	// TRANSLATORS: Page of the preferences. In narrow windows the five page titles
	// share one row at the bottom: one short word if possible.
	page.SetTitle(i18n.Tr("Chat"))
	page.SetName(ui.PrefsChatPage)
	page.SetIconName("chat-message-new-symbolic")

	page.Add(chatAppearanceGroup(st))
	page.Add(chatImagesGroup(st, b, pw))

	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Channel Log"))
	group.SetDescription(i18n.Tr("Events shown as faded lines between the messages of the channel chat"))
	for _, e := range chat.LogEvents {
		group.Add(overrideRow(chat.LogLabel(e), string(e), chat.LogDefault(e), st.ChatLogEvents, st.SetChatLogEvents))
	}
	page.Add(group)
	return page
}

// overrideRow switches one key of a setting that stores only what differs
// from the default def.
func overrideRow(title, key string, def bool, stored func() map[string]bool, store func(map[string]bool)) *adw.SwitchRow {
	row := adw.NewSwitchRow()
	row.SetTitle(title)
	on, changed := stored()[key]
	row.SetActive(changed && on || !changed && def)
	onNotify(row, "active", func(row *adw.SwitchRow) {
		ov := stored()
		if row.Active() == def {
			delete(ov, key)
		} else {
			ov[key] = row.Active()
		}
		store(ov)
	})
	return row
}

// chatMessages are the chat-messages setting's values, in the combo's order.
var chatMessages = []string{"bubbles", "classic"}

// chatAppearanceGroup chooses how the chat shows messages.
func chatAppearanceGroup(st settings.Settings) *adw.PreferencesGroup {
	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Appearance"))
	group.SetDescription(i18n.Tr("Bubbles show your own messages on the right."))
	group.Add(chatMessagesRow(st))
	group.Add(chatSenderRow(st))
	group.Add(bannerHeightRow(st))
	group.Add(chatButtonsRow(st))
	return group
}

// chatButtonsRow chooses the buttons in the message field (the
// chat-buttons setting), each with its icon.
func chatButtonsRow(st settings.Settings) *adw.ExpanderRow {
	exp := adw.NewExpanderRow()
	// TRANSLATORS: Chat setting: below it stands a switch for each button (bold, lists, emoji ...).
	exp.SetTitle(i18n.Tr("Buttons in the Message Field"))
	exp.SetSubtitle(i18n.Tr("Hidden functions stay available from the context menu and with shortcuts"))
	for _, b := range chat.FieldButtons {
		row := overrideRow(chat.ButtonLabel(b), string(b), chat.ButtonDefault(b), st.ChatButtons, st.SetChatButtons)
		row.AddPrefix(gtk.NewImageFromIconName(chat.ButtonIcon(b)))
		exp.AddRow(row)
	}
	return exp
}

// bannerHeights are the banner-height setting's values, in the combo's
// order.
var bannerHeights = []string{"off", "small", "medium", "tall"}

// bannerHeightRow chooses the banner-height setting.
func bannerHeightRow(st settings.Settings) *adw.ComboRow {
	row := adw.NewComboRow()
	// TRANSLATORS: Chat setting: how much of the channel description (its
	// text or its banner image) the channel chat shows above the messages.
	row.SetTitle(i18n.Tr("Channel Description Height"))
	row.SetUseSubtitle(true)
	row.SetModel(gtk.NewStringList([]string{
		i18n.Tr("Off"),
		// TRANSLATORS: Choice of "Channel Description Height".
		i18n.Tr("Small"),
		// TRANSLATORS: Choice of "Channel Description Height".
		i18n.Tr("Medium"),
		// TRANSLATORS: Choice of "Channel Description Height".
		i18n.Tr("Tall"),
	}))
	for i, v := range bannerHeights {
		if v == st.BannerHeight() {
			row.SetSelected(uint(i))
		}
	}
	onNotify(row, "selected", func(row *adw.ComboRow) {
		if i := int(row.Selected()); i < len(bannerHeights) {
			st.SetBannerHeight(bannerHeights[i])
		}
	})
	return row
}

// chatSenders are the chat-sender setting's values, in the combo's order.
var chatSenders = []string{"avatar", "name"}

// chatSenderRow chooses the chat-sender setting (both looks).
func chatSenderRow(st settings.Settings) *adw.ComboRow {
	row := adw.NewComboRow()
	// TRANSLATORS: Chat setting: how the sender of a message is shown (in bubbles and classic lines).
	row.SetTitle(i18n.Tr("Sender"))
	row.SetUseSubtitle(true)
	row.SetModel(gtk.NewStringList([]string{
		// TRANSLATORS: Choice of "Sender": the sender's avatar beside their name.
		i18n.Tr("Avatar and Name"),
		// TRANSLATORS: Choice of "Sender": only the sender's name, no avatar.
		i18n.Tr("Name Only"),
	}))
	for i, v := range chatSenders {
		if v == st.ChatSender() {
			row.SetSelected(uint(i))
		}
	}
	onNotify(row, "selected", func(row *adw.ComboRow) {
		if i := int(row.Selected()); i < len(chatSenders) {
			st.SetChatSender(chatSenders[i])
		}
	})
	return row
}

// chatMessagesRow chooses the chat-messages setting.
func chatMessagesRow(st settings.Settings) *adw.ComboRow {
	row := adw.NewComboRow()
	// TRANSLATORS: Chat setting: how messages are shown (bubbles or classic lines).
	row.SetTitle(i18n.Tr("Chat Messages"))
	row.SetUseSubtitle(true)
	row.SetModel(gtk.NewStringList([]string{
		// TRANSLATORS: Choice of "Chat Messages": speech bubbles, one's own on the right.
		i18n.Tr("Bubbles"),
		// TRANSLATORS: Choice of "Chat Messages": lines with the sender above the text.
		i18n.Tr("Classic"),
	}))
	for i, v := range chatMessages {
		if v == st.ChatMessages() {
			row.SetSelected(uint(i))
		}
	}
	onNotify(row, "selected", func(row *adw.ComboRow) {
		if i := int(row.Selected()); i < len(chatMessages) {
			st.SetChatMessages(chatMessages[i])
		}
	})
	return row
}

// --- Behavior page ---------------------------------------------------------

func generalPage(st settings.Settings, player *effects.Player, pw *adw.PreferencesDialog, sc Shortcuts, soundsDir string) *adw.PreferencesPage {
	pwRef := weakref.New(pw)
	parent := func() *gtk.Window {
		pw, ok := pwRef.Get()
		if !ok {
			return nil
		}
		return gfileio.WindowOf(pw)
	}
	page := adw.NewPreferencesPage()
	// TRANSLATORS: Page of the preferences. In narrow windows the five page titles
	// share one row at the bottom: one short word if possible.
	page.SetTitle(i18n.Tr("General"))
	page.SetName(ui.PrefsGeneralPage)
	page.SetIconName("preferences-other-symbolic")

	page.Add(languageGroup(st, pw))
	page.Add(appearanceGroup(st))

	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Connection"))
	// TRANSLATORS: Description of the Connection group in Preferences; it
	// starts with the name of the row it is about ("Quick connections").
	group.SetDescription(i18n.Tr("Quick connections: saved servers on the start page."))

	reconnectRow := adw.NewSwitchRow()
	reconnectRow.SetTitle(i18n.Tr("Auto-reconnect"))
	reconnectRow.SetSubtitle(i18n.Tr("Reconnect automatically after a connection drop"))
	reconnectRow.SetActive(st.AutoReconnect())
	onNotify(reconnectRow, "active", func(reconnectRow *adw.SwitchRow) {
		st.SetAutoReconnect(reconnectRow.Active())
	})
	group.Add(reconnectRow)
	group.Add(quickConnectionsRow(st))

	// Which events notify; whether notifications show at all is the
	// desktop's setting (Settings → Notifications).
	notifGroup := adw.NewPreferencesGroup()
	notifGroup.SetTitle(i18n.Tr("Desktop Notifications"))
	notifGroup.SetDescription(i18n.Tr("While Murmel is not in the foreground"))
	notify := func(title, subtitle string, get func() bool, set func(bool)) {
		row := adw.NewSwitchRow()
		row.SetTitle(title)
		row.SetSubtitle(subtitle)
		row.SetActive(get())
		onNotify(row, "active", func(row *adw.SwitchRow) { set(row.Active()) })
		notifGroup.Add(row)
	}
	notify(i18n.Tr("Private messages"), i18n.Tr("When someone writes to you directly"),
		st.NotifyPrivateMessages, st.SetNotifyPrivateMessages)
	notify(i18n.Tr("Users in my channel"), i18n.Tr("When someone joins or leaves your channel"),
		st.NotifyChannelPresence, st.SetNotifyChannelPresence)
	notify(i18n.Tr("Users on the server"), i18n.Tr("When someone connects to or disconnects from the server"),
		st.NotifyServerPresence, st.SetNotifyServerPresence)
	notify(i18n.Tr("Reconnected"), i18n.Tr("When the connection is restored after a drop"),
		st.NotifyReconnect, st.SetNotifyReconnect)

	soundGroup := adw.NewPreferencesGroup()
	soundGroup.SetTitle(i18n.Tr("Sounds"))
	soundGroup.Add(soundsRow(st, player, parent, pwRef, soundsDir))

	page.Add(group)
	page.Add(notifGroup)
	page.Add(soundGroup)
	if sc != nil {
		page.Add(shortcutsGroup(sc, pw))
	}
	return page
}

// --- Helpers ---------------------------------------------------------------

// onNotify calls f with w whenever w's property changes. The closure holds
// w only weakly: it is attached to w (see internal/ui/weakref).
func onNotify[T coreglib.Objector](w T, property string, f func(T)) {
	self := weakref.New(w)
	coreglib.BaseObject(w).NotifyProperty(property, func() { self.Do(f) })
}

// deviceRow builds the row that picks a sound device, stored by its name
// ("" for the system default). Before the devices are known it offers the
// system default and the stored device; fill adds the devices that side
// picks from the list, keeps the choice and stores nothing. While the
// stored device is gone, the row shows what is used instead, the system
// default, and says so below it. fill holds the row only weakly.
func deviceRow(stored func() string, store func(string), side func(*device.List) []device.Info) (row *adw.ComboRow, fill func(*device.List)) {
	row = adw.NewComboRow()
	row.SetTitle(i18n.Tr("Device"))
	// Device names can be long: the chosen one shows in full as the
	// subtitle. Set before the model, or the first value does not show.
	row.SetUseSubtitle(true)

	var (
		values  []string // the device names of the entries
		filling bool     // the row changes by itself, not by the user
	)
	offer := func(row *adw.ComboRow, infos []device.Info, known bool) {
		before := values
		values = []string{""}
		names := []string{i18n.Tr("System default")}
		current, selected := stored(), 0
		for _, d := range infos {
			if d.Name == current && selected == 0 {
				selected = len(values)
			}
			values = append(values, d.Name)
			names = append(names, d.Name)
		}
		if current != "" && selected == 0 {
			if known {
				// TRANSLATORS: Below "System default", which is used while the
				// chosen microphone or speaker %s is unplugged.
				names[0] += "\n" + fmt.Sprintf(i18n.Tr("%s is not available"), current)
			} else {
				selected = len(values)
				values = append(values, current)
				names = append(names, current)
			}
		}
		if known && slices.Equal(before, values) {
			return // nothing new: an open list stays open
		}
		filling = true
		row.SetModel(gtk.NewStringList(names))
		row.SetSelected(uint(selected))
		filling = false
	}
	offer(row, nil, false)
	onNotify(row, "selected", func(row *adw.ComboRow) {
		if sel := row.Selected(); !filling && sel < uint(len(values)) {
			store(values[sel])
		}
	})

	self := weakref.New(row)
	return row, func(list *device.List) {
		self.Do(func(row *adw.ComboRow) { offer(row, side(list), true) })
	}
}

// withSilentNote returns fill for a device row in group that also takes
// nil, for a sound system that does not answer: the group's description
// then begins with a note until the devices come. It holds group only
// weakly.
func withSilentNote(group *adw.PreferencesGroup, fill func(*device.List)) func(*device.List) {
	self, usual := weakref.New(group), group.Description()
	return func(list *device.List) {
		if list != nil {
			self.Do(func(g *adw.PreferencesGroup) { g.SetDescription(usual) })
			fill(list)
			return
		}
		// TRANSLATORS: Description of the Capture Device and Playback Device
		// groups in Preferences while the computer's sound system is stuck.
		note := i18n.Tr("The sound system is not responding. The list of devices appears once it is back.")
		if usual != "" {
			note += "\n\n" + usual // a paragraph of its own
		}
		self.Do(func(g *adw.PreferencesGroup) { g.SetDescription(note) })
	}
}

// colorSchemes are the color-scheme setting's values, in the combo's order.
var colorSchemes = []string{"system", "light", "dark"}

// channelUsers are the channel-users setting's values, in the combo's order.
var channelUsers = []string{"count", "channel", "subtree"}

// appearanceGroup chooses the light or dark style (or the system's).
func appearanceGroup(st settings.Settings) *adw.PreferencesGroup {
	row := adw.NewComboRow()
	// TRANSLATORS: Appearance setting: light, dark or the system's color scheme.
	row.SetTitle(i18n.Tr("Style"))
	row.SetUseSubtitle(true)
	row.SetModel(gtk.NewStringList([]string{i18n.Tr("Follow System"), i18n.Tr("Light"), i18n.Tr("Dark")}))
	for i, v := range colorSchemes {
		if v == st.ColorScheme() {
			row.SetSelected(uint(i))
		}
	}
	onNotify(row, "selected", func(row *adw.ComboRow) {
		if i := int(row.Selected()); i < len(colorSchemes) {
			st.SetColorScheme(colorSchemes[i])
		}
	})
	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Appearance"))
	// TRANSLATORS: Description of the Appearance group in Preferences; it
	// starts with the name of the row it is about ("User Overview Beside
	// Channel Names") and names its choices Count, Avatars and With Sub-channels.
	group.SetDescription(i18n.Tr("User overview: Count shows how many are in a channel, Avatars show who; with sub-channels, a closed channel also shows who is below it."))
	group.Add(row)
	group.Add(channelUsersRow(st))
	group.Add(treeLinesRow(st))
	return group
}

// treeLinesRow switches the lines that show the channel list's structure.
func treeLinesRow(st settings.Settings) *adw.SwitchRow {
	row := adw.NewSwitchRow()
	// TRANSLATORS: Appearance setting: lines in the channel list from each
	// channel to its sub-channels and users.
	row.SetTitle(i18n.Tr("Tree Lines"))
	row.SetActive(st.TreeLines())
	onNotify(row, "active", func(row *adw.SwitchRow) {
		st.SetTreeLines(row.Active())
	})
	return row
}

// channelUsersRow chooses how the channel list shows who is in a channel.
func channelUsersRow(st settings.Settings) *adw.ComboRow {
	row := adw.NewComboRow()
	// TRANSLATORS: Appearance setting: what the channel list shows beside a
	// channel's name about the users in it.
	row.SetTitle(i18n.Tr("User Overview Beside Channel Names"))
	row.SetUseSubtitle(true)
	row.SetModel(gtk.NewStringList([]string{
		// TRANSLATORS: Choice of "User Overview Beside Channel Names": the number of users.
		i18n.Tr("Count"),
		// TRANSLATORS: Choice of "User Overview Beside Channel Names": small avatars of the users in the channel.
		i18n.Tr("Avatars"),
		// TRANSLATORS: Choice of "User Overview Beside Channel Names": also of the users in a closed channel's sub-channels.
		i18n.Tr("With Sub-channels"),
	}))
	for i, v := range channelUsers {
		if v == st.ChannelUsers() {
			row.SetSelected(uint(i))
		}
	}
	onNotify(row, "selected", func(row *adw.ComboRow) {
		if i := int(row.Selected()); i < len(channelUsers) {
			st.SetChannelUsers(channelUsers[i])
		}
	})
	return row
}

// languageGroup overrides the interface language (default: the system's,
// English when Murmel has no translation for it). Applies on restart.
func languageGroup(st settings.Settings, pw *adw.PreferencesDialog) *adw.PreferencesGroup {
	codes := append([]string{"", "en"}, ui.Languages()...)
	names := []string{i18n.Tr("Follow System"), ui.LanguageName("en")}
	for _, c := range codes[2:] {
		names = append(names, ui.LanguageName(c))
	}
	row := adw.NewComboRow()
	row.SetTitle(i18n.Tr("Language"))
	row.SetUseSubtitle(true)
	row.SetModel(gtk.NewStringList(names))
	for i, c := range codes {
		if c == st.Language() {
			row.SetSelected(uint(i))
		}
	}
	pwRef := weakref.New(pw)
	onNotify(row, "selected", func(row *adw.ComboRow) {
		i := int(row.Selected())
		if i >= len(codes) || codes[i] == st.Language() {
			return
		}
		st.SetLanguage(codes[i])
		pwRef.Do(func(pw *adw.PreferencesDialog) {
			// TRANSLATORS: One-line notification; keep it under about 40 characters.
			pw.AddToast(adw.NewToast(i18n.Tr("Restart Murmel to use the new language.")))
		})
	})
	group := adw.NewPreferencesGroup()
	group.SetDescription(i18n.Tr("Follow System uses the desktop's language, or English if Murmel has no translation for it"))
	group.Add(row)
	return group
}

// quickConnectionsRow chooses how many saved connections the start page
// offers: None, 1 to 10, or All.
func quickConnectionsRow(st settings.Settings) *adw.ComboRow {
	// TRANSLATORS: no saved connections on the start page.
	labels := []string{i18n.Tr("None")}
	for n := 1; n <= startPageMaxRows; n++ {
		labels = append(labels, strconv.Itoa(n))
	}
	// TRANSLATORS: all saved connections on the start page.
	labels = append(labels, i18n.Tr("All"))
	row := adw.NewComboRow()
	row.SetTitle(i18n.Tr("Quick connections"))
	row.SetUseSubtitle(true)
	row.SetModel(gtk.NewStringList(labels))
	row.SetSelected(quickChoice(st.StartPageConnections()))
	onNotify(row, "selected", func(row *adw.ComboRow) {
		st.SetStartPageConnections(quickCount(row.Selected()))
	})
	return row
}

// startPageMaxRows is the largest number the setting offers besides All.
const startPageMaxRows = 10

// quickChoice is the position in the list for the setting's value n:
// None, 1…10, All.
func quickChoice(n int) uint {
	switch {
	case n == settings.StartPageAll || n > startPageMaxRows:
		return startPageMaxRows + 1
	case n < 0:
		return 0
	}
	return uint(n)
}

// quickCount is the setting's value for the list position i.
func quickCount(i uint) int {
	if i > startPageMaxRows {
		return settings.StartPageAll
	}
	return int(i)
}
