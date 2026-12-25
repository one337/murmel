package ui

import (
	"cmp"
	"context"
	"net"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/closeguard"
	"github.com/one337/murmel/internal/ui/richtext"
)

const (
	// narrowBreakpointPx is the documented narrow-mode threshold: window
	// widths at or below it collapse the NavigationSplitView so sidebar and
	// content become a drill-down navigation stack (adw.Breakpoint,
	// MaxWidth condition).
	narrowBreakpointPx = 600

	defaultWindowWidth  = 900
	defaultWindowHeight = 700
	minWindowWidth      = 360
	minWindowHeight     = 360

	// Sidebar width bounds (px) for the split view; the sidebar takes
	// sidebarWidthFraction of the window between these limits.
	minSidebarWidth      = 220
	maxSidebarWidth      = 340
	sidebarWidthFraction = 0.3
)

// Slot is a mount point where cmd/murmel installs a region widget:
// the sidebar slot is filled by the channel tree, the chat slot by
// the conversation view. The shell ships placeholder content in each
// slot; Set replaces it. Main loop only.
type Slot struct {
	holder *gtk.Box
	child  gtk.Widgetter
	// focus moves the keyboard focus into the content (see SetFocus).
	focus func() bool
}

func newSlot() *Slot {
	holder := gtk.NewBox(gtk.OrientationVertical, 0)
	holder.SetVExpand(true)
	holder.SetHExpand(true)
	return &Slot{holder: holder}
}

// Set replaces the slot content, removing any previous widget first.
func (s *Slot) Set(child gtk.Widgetter) {
	if s.child != nil {
		s.holder.Remove(s.child)
	}
	s.child = child
	if child != nil {
		s.holder.Append(child)
	}
}

// SetFocus gives the slot the function that moves the keyboard focus
// into its content and reports whether it did (F6 and Shift+F6).
func (s *Slot) SetFocus(focus func() bool) { s.focus = focus }

// contains reports whether w lies inside the slot.
func (s *Slot) contains(w gtk.Widgetter) bool {
	return w != nil && (sameWidget(w, s.holder) || gtk.BaseWidget(w).IsAncestor(s.holder))
}

func sameWidget(a, b gtk.Widgetter) bool {
	return coreglib.BaseObject(a).Native() == coreglib.BaseObject(b).Native()
}

// Window is the main application window: an adw.NavigationSplitView with
// the channel sidebar on the start side and the conversation (or the empty
// state) as content. The voice status bar sits at the bottom of the content
// page. Below narrowBreakpointPx the split view collapses into a navigation
// stack (sidebar first, content pushed on top).
type Window struct {
	*adw.ApplicationWindow

	app    *App
	ctx    context.Context
	cancel context.CancelFunc
	// removed is the app's window-removed handler that ends ctx.
	removed coreglib.SignalHandle

	split       *adw.NavigationSplitView
	handle      *sidebarHandle
	toasts      *adw.ToastOverlay
	uncovered   []func() // see whenUncovered
	sidebarPage *adw.NavigationPage
	contentPage *adw.NavigationPage
	chatBtn     *gtk.Button
	// passwordBanners say that saved passwords are still unencrypted.
	passwordBanners *passwordBanners
	// serverTitle names the connected server in the sidebar header.
	serverTitle *adw.WindowTitle
	// narrowMute is a mute toggle for the chat header in the narrow
	// layout, where the sidebar's voice controls are out of sight.
	narrowMute *gtk.ToggleButton
	// narrowHint stands in for narrowMute while the connection has no
	// microphone (as the status bar's hint does).
	narrowHint *deviceHint
	// narrowVoice holds narrowMute and, next to it, why the server keeps
	// the voice from being sent (the meter is out of sight there too).
	narrowVoice *gtk.Box
	narrowHold  *holdHint
	// narrowListen is the ear of the narrow header (see listenHint).
	narrowListen *listenHint
	// unmuteOnUndeaf is set when deafening muted the microphone, so
	// undeafening unmutes it again.
	unmuteOnUndeaf bool

	sidebar *Slot
	// channelSearch searches the channel list; searchShown is the menu
	// entry that shows and hides it, find and filter the shortcuts (see UseChannelSearch).
	channelSearch     ChannelSearch
	searchShown, find *gio.SimpleAction
	filter            *gio.SimpleAction
	chat              *Slot
	stack             *gtk.Stack
	status            *statusBar
	// empty is the start page shown while not connected.
	empty *startPage

	connected bool
	// devicesToasted: this connection told that a sound device is missing;
	// deviceToast is that notice while it shows.
	devicesToasted bool
	deviceToast    *deviceToast
	// imagesToasted: since the start, the window told that images from the
	// chat could not be saved.
	imagesToasted bool
	shortcuts     *globalShortcuts
	// quitConfirmed skips the quit confirmation once the user agreed.
	quitConfirmed bool
	// quitAsking is set while the quit confirmation is shown.
	quitAsking bool
	// quitNoticed is set while the quit notice may be showing.
	quitNoticed bool
}

func newWindow(app *App) *Window {
	ctx, cancel := context.WithCancel(app.ctx)
	w := &Window{
		app:    app,
		ctx:    ctx,
		cancel: cancel,
	}
	w.ApplicationWindow = adw.NewApplicationWindow(&app.Application.Application)
	// TRANSLATORS: the application name, do not translate.
	w.SetTitle(i18n.Tr("Murmel"))
	w.SetIconName(settings.SchemaID)
	w.SetSizeRequest(minWindowWidth, minWindowHeight)

	w.status = newStatusBar(app.settings, app.bus, app.audio)
	w.unmuteOnUndeaf = settings.ParseSelfMute(app.settings.SelfMuteState()).UnmuteOnUndeaf
	w.shortcuts = newGlobalShortcuts(w)
	w.sidebar = newSlot()
	w.chat = newSlot()
	w.passwordBanners = newPasswordBanners()

	// --- Sidebar page: channel tree with the primary menu in its header.
	w.chatBtn = gtk.NewButtonFromIconName("go-next-symbolic")
	w.chatBtn.SetTooltipText(i18n.Tr("Show chat"))
	w.chatBtn.SetVisible(false)
	w.chatBtn.ConnectClicked(func() { w.split.SetShowContent(true) })

	// The header shows the server name as its title and the connection
	// dot in the top-left corner: as far from the left edge as from the
	// top, so it lines up vertically with the title (status-dot-corner).
	w.serverTitle = adw.NewWindowTitle(i18n.Tr("Murmel"), "")
	sidebarHeader := adw.NewHeaderBar()
	sidebarHeader.SetTitleWidget(w.serverTitle)
	w.status.dotHolder.AddCSSClass("status-dot-corner")
	w.status.dotHolder.SetVAlign(gtk.AlignCenter)
	sidebarHeader.PackStart(w.status.dotHolder)
	menuBtn := newPrimaryMenuButton()
	sidebarHeader.PackEnd(menuBtn)
	sidebarHeader.PackEnd(w.chatBtn)

	sidebarToolbar := adw.NewToolbarView()
	sidebarToolbar.AddTopBar(sidebarHeader)
	sidebarToolbar.AddTopBar(w.passwordBanners.sidebar)
	sidebarToolbar.SetContent(w.sidebar.holder)
	sidebarToolbar.AddBottomBar(w.status.root)

	w.sidebarPage = adw.NewNavigationPage(sidebarToolbar, i18n.Tr("Murmel"))
	w.sidebarPage.SetTag("sidebar")

	// --- Content page: empty state ↔ chat. The chat brings its own
	// headers (one per conversation), the empty state gets a plain one.
	emptyHeader := adw.NewHeaderBar()
	emptyHeader.SetTitleWidget(adw.NewWindowTitle(i18n.Tr("Murmel"), ""))
	emptyToolbar := adw.NewToolbarView()
	emptyToolbar.AddTopBar(emptyHeader)
	emptyToolbar.AddTopBar(w.passwordBanners.start)
	w.empty = newStartPage()
	emptyToolbar.SetContent(w.empty.page)

	w.stack = gtk.NewStack()
	w.stack.SetTransitionType(gtk.StackTransitionTypeCrossfade)
	w.stack.AddNamed(emptyToolbar, "empty")
	w.stack.AddNamed(w.chat.holder, "session")

	// Narrow layout: a mute toggle for the chat header, mirroring the
	// sidebar's microphone button.
	// Each button shows the icon for its own state.
	w.narrowMute = gtk.NewToggleButton()
	w.narrowMute.SetIconName(muteIcon(false))
	w.narrowMute.SetTooltipText(i18n.Tr("Mute microphone"))
	w.narrowHold = newHoldHint()
	w.narrowVoice = gtk.NewBox(gtk.OrientationHorizontal, 6)
	w.narrowVoice.Append(w.narrowMute)
	w.narrowHint = newDeviceHint(w.app.bus, true, gtk.ArrowDown)
	// Opening a device hint closes the notice about the missing device.
	w.deviceToast = &deviceToast{}
	for _, h := range []*deviceHint{w.status.micHint, w.status.outHint, w.narrowHint} {
		h.shown.toast = w.deviceToast
	}
	w.narrowVoice.Append(w.narrowHint.button)
	w.narrowVoice.Append(w.narrowHold.image)
	w.narrowListen = newListenHint(gtk.ArrowDown, w.status.stopListening)
	w.narrowVoice.Append(w.narrowListen.button)
	w.narrowVoice.SetVisible(false)
	w.narrowMute.ConnectToggled(func() {
		w.narrowMute.SetIconName(muteIcon(w.narrowMute.Active()))
	})
	syncMute := func(from, to *gtk.ToggleButton) {
		if to.Active() != from.Active() {
			to.SetActive(from.Active())
		}
	}
	syncMute(w.status.selfMute, w.narrowMute)
	w.status.selfMute.ConnectToggled(func() { syncMute(w.status.selfMute, w.narrowMute) })
	w.narrowMute.ConnectToggled(func() { syncMute(w.narrowMute, w.status.selfMute) })

	w.contentPage = adw.NewNavigationPage(w.stack, i18n.Tr("Murmel"))
	w.contentPage.SetTag("content")

	// --- Split view.
	w.split = adw.NewNavigationSplitView()
	w.split.SetSidebar(w.sidebarPage)
	w.split.SetContent(w.contentPage)
	w.split.SetMinSidebarWidth(minSidebarWidth)
	w.split.SetMaxSidebarWidth(maxSidebarWidth)
	w.split.SetSidebarWidthFraction(sidebarWidthFraction)
	// While disconnected the content page carries the Connect button, so
	// that is what a collapsed window shows first.
	w.split.SetShowContent(true)
	w.split.AddCSSClass("split-wide")
	// The sidebar's edge can be dragged; the handle lies over the
	// separator line, across the whole height.
	w.handle = newSidebarHandle(w.split, w.sidebarPage, w.contentPage, app.settings)
	edge := gtk.NewOverlay()
	edge.SetChild(w.split)
	edge.AddOverlay(w.handle.box)
	edge.ConnectGetChildPosition(w.handle.place)
	// A chat image opens at full size over all of it (richtext).
	host := gtk.NewOverlay()
	host.AddCSSClass(richtext.LightboxHost)
	host.SetChild(edge)
	w.toasts = adw.NewToastOverlay()
	w.toasts.AddCSSClass("main-toasts")
	w.toasts.SetChild(host)
	w.SetContent(w.toasts)
	w.NotifyProperty("visible-dialog", w.dialogsChanged)

	w.AddBreakpoint(w.newNarrowBreakpoint())
	w.registerActions()
	w.restoreGeometry()
	w.subscribe()
	w.installPlaceholders()
	w.NotifyProperty("is-active", func() {
		if w.IsActive() {
			w.withdrawQuitNotice()
		}
	})
	w.ConnectCloseRequest(func() bool {
		if w.connected && !w.quitConfirmed {
			w.askQuit()
			return true // keep the window until the user decides
		}
		w.saveGeometry()
		cancel()
		return false
	})
	// A window destroyed directly, without close-request, must not keep
	// its subscriptions and the microphone either. The handler holds no
	// reference to the window and goes with it.
	self := coreglib.BaseObject(w.ApplicationWindow).Native()
	var removed coreglib.SignalHandle
	removed = app.ConnectWindowRemoved(func(win *gtk.Window) {
		if coreglib.BaseObject(win).Native() != self {
			return
		}
		app.HandlerDisconnect(removed)
		cancel()
		app.windowClosed()
	})
	w.removed = removed
	return w
}

// newPrimaryMenuButton builds the GNOME primary ("hamburger") menu in three
// sections: the connection, server administration and the app. Entries
// whose action is disabled are hidden: Disconnect while there is no
// connection, the administration entries without a connection or the
// right for them (an empty section shows no separator).
func newPrimaryMenuButton() *gtk.MenuButton {
	// Quit is no menu entry (GNOME HIG); Ctrl+Q and closing the window
	// remain.
	connection := gio.NewMenu()
	connection.Append(i18n.Tr("Server Manager…"), "app.connect")
	connection.Append(i18n.Tr("Saved Passwords"), "app.saved-passwords")
	disconnect := gio.NewMenuItem(i18n.Tr("Disconnect"), "app.disconnect")
	disconnect.SetAttributeValue("hidden-when", glib.NewVariantString("action-disabled"))
	connection.AppendItem(disconnect)

	admin := gio.NewMenu()
	for _, e := range []struct{ label, action string }{
		{i18n.Tr("Ban List"), "app.banlist"},
		{i18n.Tr("Registered Users"), "app.userlist"},
	} {
		item := gio.NewMenuItem(e.label, e.action)
		item.SetAttributeValue("hidden-when", glib.NewVariantString("action-disabled"))
		admin.AppendItem(item)
	}

	// The same item shows Ctrl+F, which finds the field without hiding it.
	find := gio.NewMenuItem(i18n.Tr("Search and Filter Channels"), "win.channel-search")
	find.SetAttributeValue("hidden-when", glib.NewVariantString("action-disabled"))
	find.SetAttributeValue("accel", glib.NewVariantString("<Control>f"))
	view := gio.NewMenu()
	view.AppendItem(find)

	general := gio.NewMenu()
	general.Append(i18n.Tr("Preferences"), "app.preferences")
	general.Append(i18n.Tr("Keyboard Shortcuts"), "app.shortcuts")
	general.Append(i18n.Tr("About Murmel"), "app.about")

	menu := gio.NewMenu()
	menu.AppendSection("", connection)
	menu.AppendSection("", admin)
	menu.AppendSection("", view)
	menu.AppendSection("", general)

	btn := gtk.NewMenuButton()
	btn.SetIconName("open-menu-symbolic")
	btn.SetTooltipText(i18n.Tr("Main Menu"))
	btn.SetMenuModel(menu)
	btn.SetPrimary(true)
	return btn
}

// quit closes the window and with it the application (app.quit, from
// Ctrl+Q or D-Bus). While connected it asks first, above any open dialog.
// Open dialogs are closed first: closing the window while a dialog is open
// would only close the topmost dialog.
func (w *Window) quit() {
	w.settleDialogs(func() {
		if w.connected && !w.quitConfirmed {
			w.askQuit()
			return
		}
		w.closeDialogs()
		w.Close()
	})
}

// unsavedDialog returns the topmost open dialog with input that is not
// saved (see closeguard), or nil.
func (w *Window) unsavedDialog() *adw.Dialog {
	dialogs := w.Dialogs()
	for i := dialogs.NItems(); i > 0; i-- {
		if d, ok := dialogs.Item(i - 1).Cast().(*adw.Dialog); ok && closeguard.Unsaved(d) {
			return d
		}
	}
	return nil
}

// settleDialogs has every open dialog with unsaved input ask what to do
// with it, topmost first, and then runs then; a dialog that stays open
// (the user cancelled, or saving failed) stops there and then does not
// run. The window comes forward for the question, as for the one about
// quitting.
func (w *Window) settleDialogs(then func()) {
	d := w.unsavedDialog()
	if d == nil {
		then()
		return
	}
	if !w.IsActive() {
		w.Present()
	}
	closeguard.Settle(d, func(closed bool) {
		if closed {
			w.settleDialogs(then)
		}
	})
}

// closeDialogs closes the dialogs open on the window, topmost first.
func (w *Window) closeDialogs() {
	for range w.Dialogs().NItems() {
		d := w.VisibleDialog()
		if d == nil {
			return
		}
		d.ForceClose()
	}
}

// askQuit answers a request to quit or to close the window while
// connected: the question in the window and, while the window is not
// active, the quit notice, whose click brings the window forward. Without
// the notice the window comes forward itself, so the question is seen also
// when quitting from outside, such as the launcher.
func (w *Window) askQuit() {
	forward := !w.IsActive() && !w.noticeQuit()
	if !w.quitAsking {
		w.confirmQuit(forward)
	}
}

// confirmQuit asks before quitting while connected, bringing the window
// forward first if asked to; agreeing leaves the server and closes the
// window.
func (w *Window) confirmQuit(forward bool) {
	if forward {
		w.Present()
	}
	alert := adw.NewAlertDialog(i18n.Tr("Quit Murmel?"),
		i18n.Tr("You are still connected to a server. Quitting ends the connection."))
	alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	alert.AddResponse("quit", i18n.Tr("_Quit"))
	alert.SetResponseAppearance("quit", adw.ResponseDestructive)
	alert.SetDefaultResponse("cancel")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(response string) {
		w.quitAsking = false
		w.withdrawQuitNotice()
		if response == "quit" {
			w.quitNow()
		}
	})
	w.quitAsking = true
	alert.Present(w)
}

// quitNow leaves the server and closes the window without asking.
// Closing the question takes the quit notice back.
func (w *Window) quitNow() {
	w.quitConfirmed = true
	w.app.bus.Emit(bus.DisconnectRequested{})
	w.closeDialogs()
	w.Close()
}

// Sidebar returns the sidebar region slot (channel tree).
func (w *Window) Sidebar() *Slot { return w.sidebar }

// Chat returns the chat region slot (conversation view).
func (w *Window) Chat() *Slot { return w.chat }

func (w *Window) newNarrowBreakpoint() *adw.Breakpoint {
	bp := adw.NewBreakpoint(adw.NewBreakpointConditionLength(
		adw.BreakpointConditionMaxWidth, narrowBreakpointPx, adw.LengthUnitPx))
	bp.ConnectApply(func() { w.setCollapsed(true) })
	bp.ConnectUnapply(func() { w.setCollapsed(false) })
	return bp
}

func (w *Window) setCollapsed(collapsed bool) {
	if w.split.Collapsed() == collapsed {
		return
	}
	w.split.SetCollapsed(collapsed)
	// The column separator (style.css) only belongs to the wide layout.
	if collapsed {
		w.split.RemoveCSSClass("split-wide")
	} else {
		w.split.AddCSSClass("split-wide")
	}
	w.chatBtn.SetVisible(collapsed && w.connected)
	w.narrowVoice.SetVisible(collapsed)
	w.passwordBanners.show(w.passwordBanners.left, collapsed)
	// A narrow window shows sidebar and chat one at a time.
	w.handle.box.SetVisible(!collapsed)
}

// QuickConnections is the place on the start page for the saved
// connections to connect to at once; SetQuickConnectionCount tells the
// page how many rows it shows.
func (w *Window) QuickConnections() *Slot { return w.empty.quick }

// SetQuickConnectionCount tells the start page how many quick connections
// its slot shows (0: the slot is hidden and Server Manager… is the
// suggested action).
func (w *Window) SetQuickConnectionCount(n int) { w.empty.setQuickRows(n) }

// NarrowVoiceControls are the microphone toggle and the server's hold on
// the voice that the chat shows in its header while the window is narrow
// (sidebar voice controls out of sight).
func (w *Window) NarrowVoiceControls() gtk.Widgetter { return w.narrowVoice }

// OnChatHidden installs f, called when a narrow window has left the chat
// for the channel list.
func (w *Window) OnChatHidden(f func()) { w.contentPage.ConnectHidden(f) }

// showHold shows why the server keeps the own voice from being sent.
func (w *Window) showHold(hold serverHold) {
	w.status.showHold(hold)
	w.narrowHold.show(hold)
	describeHold(w.narrowMute, hold)
}

// showListening shows the ear for the channels one listens in on, or
// hides it.
func (w *Window) showListening(channels []listenedChannel) {
	w.status.listen.show(channels)
	w.narrowListen.show(channels)
}

// setServerTitle names the server in the sidebar header: the saved
// connection's label, or without one its host ("Murmel" while
// disconnected). The tooltip has the whole address, which screen readers
// get as the description of the sidebar.
func (w *Window) setServerTitle(label, address string) {
	title := i18n.Tr("Murmel")
	if address != "" {
		title = address
		if host, _, err := net.SplitHostPort(address); err == nil {
			title = host
		}
	}
	title = cmp.Or(label, title)
	w.serverTitle.SetTitle(title)
	w.serverTitle.SetTooltipText(address)
	w.sidebarPage.SetTitle(title)
	if address != "" {
		address = addressText(address)
	}
	describe(&w.sidebarPage.Widget, address)
}

// showPrimary picks the page a collapsed split view shows: the channel list
// while connected, the empty state (with its Connect button) otherwise. In
// the wide layout both pages are visible and this only records the choice.
func (w *Window) showPrimary() {
	w.split.SetShowContent(!w.connected)
	w.chatBtn.SetVisible(w.split.Collapsed() && w.connected)
}

func (w *Window) installPlaceholders() {
	channels := adw.NewStatusPage()
	channels.SetTitle(i18n.Tr("Channels"))
	channels.SetDescription(i18n.Tr("Connect to a server to browse its channels."))
	w.sidebar.Set(channels)
}

// subscribe wires every shell state change to a bus subscription; the
// window context cancellation tears them all down (SubscribeCtx).
func (w *Window) subscribe() {
	context.AfterFunc(w.ctx, func() {
		glib.IdleAdd(w.status.stopIdleMic)
		glib.IdleAdd(w.empty.close)
	})
	// The first ConnectionInfo of a connection can overtake its Connected;
	// it is kept until then (a new attempt or its end drops it).
	var earlyInfo *bus.ConnectionInfo
	showInfo := func(ev bus.ConnectionInfo) {
		w.status.setInfo(ev)
		w.setServerTitle(ev.Label, ev.Address)
	}
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.Connected) {
		w.empty.notConnected() // for the next time it shows
		w.stack.SetVisibleChildName("session")
		w.status.setConnected()
		w.connected = true
		w.setChannelSearch(true)
		w.devicesToasted = false
		for _, u := range ev.Users {
			if u.Session == ev.SelfSession {
				w.showHold(serverHoldOf(u))
			}
		}
		w.showListening(listenedChannels(w.app.bus.State()))
		w.showPrimary()
		if earlyInfo != nil {
			showInfo(*earlyInfo)
			earlyInfo = nil
		}
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.UserUpdated) {
		if self := w.app.bus.State().SelfSession; self != 0 && ev.User.Session == self {
			w.showHold(serverHoldOf(ev.User))
			w.showListening(listenedChannels(w.app.bus.State()))
		}
	})
	// The ear names the channels: it follows their names and removal.
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.ChannelUpdated) {
		if ev.Changed.Has(bus.ChannelChangeName) {
			w.showListening(listenedChannels(w.app.bus.State()))
		}
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(bus.ChannelRemoved) {
		w.showListening(listenedChannels(w.app.bus.State()))
	})
	// An operator's removal of the user arrives just before the
	// Disconnected it causes.
	var removed removal
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.UserRemoved) {
		if ev.Session == w.app.bus.State().SelfSession && (ev.Kicked || ev.Banned) {
			removed = removal{actor: ev.ActorName, reason: ev.Reason}
		}
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.ConnectionStarting) {
		earlyInfo = nil
		removed = removal{}
		if ev.Reconnect {
			w.empty.attempting()
		} else {
			w.empty.notConnected()
		}
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.Reconnecting) {
		w.empty.waiting(cmp.Or(ev.Label, ev.Server), ev.Next)
		w.status.setDot(false, i18n.Tr("Reconnecting…"), "")
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(bus.ReconnectEnded) {
		w.empty.notConnected()
		w.status.setDot(false, i18n.Tr("Not connected"), "")
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.Disconnected) {
		earlyInfo = nil
		switch ev.Reason {
		case bus.DisconnectKicked, bus.DisconnectBanned:
			w.empty.removed(ev.Reason == bus.DisconnectBanned, removed)
		case bus.DisconnectServerData:
			w.empty.serverDataError()
		default:
			w.empty.notConnected()
		}
		removed = removal{}
		w.stack.SetVisibleChildName("empty")
		w.status.setDisconnected()
		w.narrowHint.show(bus.AudioDeviceOK, w.narrowMute)
		w.showHold(serverHold{})
		w.showListening(nil)
		w.connected = false
		w.setChannelSearch(false)
		w.withdrawQuitNotice()
		w.setServerTitle("", "")
		w.showPrimary()
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.ConnectError) {
		earlyInfo = nil
		w.stack.SetVisibleChildName("empty")
		w.status.setError(ev.Text)
		w.narrowHint.show(bus.AudioDeviceOK, w.narrowMute)
		w.showHold(serverHold{})
		w.showListening(nil)
		w.connected = false
		w.setChannelSearch(false)
		w.withdrawQuitNotice()
		w.setServerTitle("", "")
		w.showPrimary()
	})
	// Picking a chat target in the channel tree reveals the conversation
	// when the split view is collapsed (no-op in the wide layout).
	bus.SubscribeCtx(w.ctx, w.app.bus, func(bus.ChatTargetChanged) {
		if w.split.Collapsed() {
			w.split.SetShowContent(true)
		}
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(bus.AudioDeviceProblem) {
		// TRANSLATORS: One-line notification; keep it under about 40 characters.
		toast := adw.NewToast(i18n.Tr("No audio on the output device"))
		toast.SetTimeout(8)
		toast.SetButtonLabel(i18n.Tr("Preferences"))
		toast.SetActionName("app.preferences-page")
		toast.SetActionTargetValue(glib.NewVariantString(PrefsOutputPage))
		w.toasts.AddToast(toast)
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(bus.ChatImagesNotSaved) {
		if w.imagesToasted {
			return
		}
		w.imagesToasted = true
		// TRANSLATORS: One-line notification with a button; keep it under about 20 characters.
		toast := adw.NewToast(i18n.Tr("Images not saved"))
		toast.SetTimeout(8)
		toast.SetButtonLabel(i18n.Tr("Preferences"))
		toast.SetActionName("app.preferences-page")
		toast.SetActionTargetValue(glib.NewVariantString(PrefsChatPage))
		w.toasts.AddToast(toast)
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.AudioDevices) {
		if !w.connected {
			return
		}
		w.status.setDevices(ev.Input, ev.Output)
		w.narrowHint.show(ev.Input, w.narrowMute)
		if toast := missingDeviceToast(ev); toast != nil && !w.devicesToasted {
			w.devicesToasted = true
			shown := w.deviceToast
			shown.t = toast
			toast.ConnectDismissed(func() {
				if shown.t == toast {
					shown.t = nil
				}
			})
			w.toasts.AddToast(toast)
		}
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.UnencryptedPasswordsLeft) {
		w.passwordBanners.show(ev.Left, w.split.Collapsed())
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.PasswordProblem) {
		w.toasts.AddToast(passwordProblemToast(ev, w.VisibleDialog() != nil))
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.NotSent) { w.whenUncovered(func() { w.toasts.AddToast(notSentToast(ev)) }) })
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.InputLevel) {
		w.status.pushLevel(ev)
	})
	bus.SubscribeCtx(w.ctx, w.app.bus, func(ev bus.ConnectionInfo) {
		if w.connected {
			showInfo(ev)
		} else {
			earlyInfo = &ev
		}
	})
	// The mute and deafen buttons are the user's choice: it holds across
	// reconnects, other servers and restarts, and what a server
	// reports about the own user never changes it. Deafening also mutes
	// and unmuting also undeafens, as servers apply them; undeafening
	// unmutes only when deafening was what muted.
	w.status.selfMute.ConnectToggled(func() {
		muted := w.status.SelfMuted()
		if !muted && w.status.SelfDeafened() {
			w.status.SetSelfDeafened(false)
		}
		w.app.bus.Emit(bus.SelfMuteToggle{Muted: muted})
		w.saveSelfMute()
	})
	w.status.selfDeafen.ConnectToggled(func() {
		deafened := w.status.SelfDeafened()
		unmute := false
		if deafened {
			w.unmuteOnUndeaf = !w.status.SelfMuted()
			if w.unmuteOnUndeaf {
				w.status.SetSelfMuted(true)
			}
		} else {
			unmute = w.unmuteOnUndeaf && w.status.SelfMuted()
			w.unmuteOnUndeaf = false
		}
		w.app.bus.Emit(bus.SelfDeafenToggle{Deafened: deafened})
		if unmute {
			w.status.SetSelfMuted(false)
		}
		w.saveSelfMute()
	})
}

// saveSelfMute stores the mute and deafen choice right away, so it holds
// over a restart and also after a crash.
func (w *Window) saveSelfMute() {
	v := settings.SelfMute{
		Muted:          w.status.SelfMuted(),
		Deafened:       w.status.SelfDeafened(),
		UnmuteOnUndeaf: w.unmuteOnUndeaf,
	}.String()
	if w.app.settings.SelfMuteState() != v {
		w.app.settings.SetSelfMuteState(v)
	}
}

func (w *Window) registerActions() {
	fullscreen := gio.NewSimpleAction("fullscreen", nil)
	fullscreen.ConnectActivate(func(*glib.Variant) {
		if w.IsFullscreen() {
			w.Unfullscreen()
		} else {
			w.Fullscreen()
		}
	})
	w.AddAction(fullscreen)

	pane := gio.NewSimpleAction("switch-pane", nil)
	pane.ConnectActivate(func(*glib.Variant) { w.switchPane() })
	w.AddAction(pane)

	w.searchShown = gio.NewSimpleActionStateful("channel-search", nil, glib.NewVariantBoolean(false))
	w.searchShown.SetEnabled(false)
	w.searchShown.ConnectActivate(func(*glib.Variant) {
		if w.searchShown.State().Boolean() {
			w.channelSearch.ShowSearch(false)
		} else {
			w.findChannel(w.channelSearch.FocusSearch)
		}
	})
	w.AddAction(w.searchShown)
	w.find = gio.NewSimpleAction("find-channel", nil)
	w.find.SetEnabled(false)
	w.find.ConnectActivate(func(*glib.Variant) {
		if w.VisibleDialog() == nil && (!w.split.Collapsed() || !w.split.ShowContent()) && w.channelSearch.SearchFocused() {
			w.channelSearch.CloseSearch()
		} else {
			w.findChannel(w.channelSearch.FocusSearch)
		}
	})
	w.AddAction(w.find)
	w.filter = gio.NewSimpleAction("filter-channels", nil)
	w.filter.SetEnabled(false)
	w.filter.ConnectActivate(func(*glib.Variant) { w.findChannel(w.channelSearch.ToggleFilter) })
	w.AddAction(w.filter)

	// F8: to the sidebar's edge and back. Behind an open dialog the
	// handle takes no focus.
	edge := gio.NewSimpleAction("sidebar-edge", nil)
	edge.ConnectActivate(func(*glib.Variant) { w.handle.toggleFocus(&w.ApplicationWindow.Window) })
	w.AddAction(edge)
}

// switchPane moves the keyboard focus between the channel list and the
// message field (F6, Shift+F6): from the chat to the list, from anywhere
// else to the chat. A narrow window shows the page it moves to. Nothing
// happens while not connected or while a dialog is open.
func (w *Window) switchPane() {
	if !w.connected || w.VisibleDialog() != nil {
		return
	}
	target := w.chat
	toChat := !w.chat.contains(w.Focus())
	if !toChat {
		target = w.sidebar
	}
	if target.focus == nil {
		return
	}
	if w.split.Collapsed() {
		w.split.SetShowContent(toChat)
	}
	target.focus()
}

// ChannelSearch is the search in the channel list.
type ChannelSearch interface {
	ShowSearch(on bool)
	FocusSearch()
	SearchFocused() bool
	CloseSearch()
	ToggleFilter()
	OnSearchShown(f func(on bool))
}

// UseChannelSearch gives the window the search in the channel list.
func (w *Window) UseChannelSearch(s ChannelSearch) {
	w.channelSearch = s
	s.OnSearchShown(func(on bool) { w.searchShown.SetState(glib.NewVariantBoolean(on)) })
}

// findChannel shows the search field of the channel list or its filter with
// open; a narrow window shows the list for it. From the field, the shortcut
// hides it again.
func (w *Window) findChannel(open func()) {
	if w.VisibleDialog() != nil {
		return
	}
	if w.split.Collapsed() {
		w.split.SetShowContent(false)
	}
	open()
}

// setChannelSearch allows searching the channel list while connected.
func (w *Window) setChannelSearch(on bool) {
	w.searchShown.SetEnabled(on && w.channelSearch != nil)
	w.find.SetEnabled(on && w.channelSearch != nil)
	w.filter.SetEnabled(on && w.channelSearch != nil)
}

func (w *Window) restoreGeometry() {
	width := w.app.settings.WindowWidth()
	height := w.app.settings.WindowHeight()
	if width < minWindowWidth || height < minWindowHeight {
		width, height = defaultWindowWidth, defaultWindowHeight
	}
	w.SetDefaultSize(width, height)
	if w.app.settings.WindowMaximized() {
		w.Maximize()
	}
}

// saveGeometry persists the session geometry. When maximized, only the flag
// is written so the last normal size survives for the unmaximized restore.
func (w *Window) saveGeometry() {
	if w.IsMaximized() {
		w.app.settings.SetWindowMaximized(true)
		return
	}
	w.app.settings.SetWindowWidth(w.Width())
	w.app.settings.SetWindowHeight(w.Height())
	w.app.settings.SetWindowMaximized(false)
}

// GlobalShortcuts is the window's global shortcuts, for the preferences.
func (w *Window) GlobalShortcuts() *globalShortcuts { return w.shortcuts }

// passwordProblemToast shows the problem for 10 seconds; while a dialog
// covers the window it stays until dismissed, so it is not over unseen.
func passwordProblemToast(ev bus.PasswordProblem, dialogOpen bool) *adw.Toast {
	t := adw.NewToast(ev.Text)
	t.SetUseMarkup(false)
	if dialogOpen {
		t.SetTimeout(0)
	} else {
		t.SetTimeout(10)
	}
	OfferRetry(t, ev.Retry)
	return t
}

// notSentToast says that something was not sent. It does not wait behind
// another toast, which may stay until the user closes it.
func notSentToast(ev bus.NotSent) *adw.Toast {
	t := adw.NewToast(ev.Text)
	t.SetTimeout(10)
	t.SetPriority(adw.ToastPriorityHigh)
	return t
}

// whenUncovered runs show once no dialog covers the window: at once, or
// when the last one closes.
func (w *Window) whenUncovered(show func()) {
	if w.VisibleDialog() == nil {
		show()
		return
	}
	w.uncovered = append(w.uncovered, show)
}

// dialogsChanged runs what waits for the last dialog to close.
func (w *Window) dialogsChanged() {
	if len(w.uncovered) == 0 || w.VisibleDialog() != nil {
		return
	}
	waiting := w.uncovered
	w.uncovered = nil
	for _, show := range waiting {
		show()
	}
}

// OfferRetry gives toast a button that runs retry, while the toast shows;
// with retry nil the toast stays without one.
func OfferRetry(toast *adw.Toast, retry func()) {
	if retry == nil {
		return
	}
	// TRANSLATORS: Button on a notification that tries again what failed.
	toast.SetButtonLabel(i18n.Tr("Retry"))
	toast.ConnectButtonClicked(retry)
}
