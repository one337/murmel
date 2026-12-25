package ui

import (
	"context"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/effects"
	"log/slog"
	"strconv"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/clock"
	"github.com/one337/murmel/internal/ui/presence"
	"github.com/one337/murmel/internal/ui/resources"
	"github.com/one337/murmel/internal/ui/richtext"
)

// App owns the adw.Application lifecycle: the unique instance, the app-level
// actions and accelerators, mumble:// URL intake, and clean shutdown. It
// owns exactly one Window; later windows (preferences, about) attach to
// the same application.
type App struct {
	*adw.Application

	settings settings.Settings
	bus      *bus.Bus
	audio    device.Opener

	ctx    context.Context
	cancel context.CancelFunc

	window *Window
	// windowGone tells that the main window was closed: Murmel ends then,
	// and a request that arrives before it has ended shows no window.
	windowGone bool

	// connectRequested opens the connect dialog, pre-filled from the request
	// (set via OnConnect). Until then requests are only logged.
	connectRequested func(req ConnectRequest)

	// prefsRequested opens the preferences window on the named page, or
	// on the first one for "" (set via OnPreferences). Until then the
	// actions do nothing.
	prefsRequested func(page string)

	// savedPasswordsRequested opens the saved passwords (set via
	// OnSavedPasswords).
	savedPasswordsRequested func()
	// banListRequested opens the server ban list dialog (set via OnBanList).
	banListRequested func()

	// userListRequested opens the registered users dialog (set via OnUserList).
	userListRequested func()

	// search serves the GNOME Shell search (set via OnSearch).
	search SearchHandlers
	// searchNotice tells about a search result chosen while the window
	// stays behind another one; searchNoticeKind is the kind that may be
	// showing, searchFront numbers the waits for the window (see whenFront).
	searchNotice     searchNotice
	searchNoticeKind searchNoticeKind
	searchFront      uint64

	// onOpenChat opens a user's conversation (set via OnOpenChat).
	// Activating a PM notification routes here.
	onOpenChat func(session uint32)

	// notifier implements the desktop notifications.
	notifier *notifier
	// quitNotice tells about a quit request the inactive window keeps
	// waiting for an answer.
	quitNotice quitNotice
	// windowCreated wires the subsystems once the window exists.
	windowCreated func(*Window)
	// presence derives join/leave/move events for notifier and sounds.
	presence *presence.Tracker
	// sounds plays the event sounds.
	sounds *eventSounds
	// soundPlayer is shared by the event sounds and the preferences
	// preview buttons.
	soundPlayer *effects.Player
}

// NewApp builds the application shell around the process settings and the
// event bus. The bus may still be client-less (bus.New(nil)) - the shell
// then renders its empty state and reacts to no events. audio lists and
// opens the sound devices: the microphone level, the device choices and
// the event sounds.
func NewApp(st settings.Settings, b *bus.Bus, audio device.Opener) *App {
	ctx, cancel := context.WithCancel(context.Background())
	app := &App{
		Application: adw.NewApplication(settings.SchemaID, gio.ApplicationHandlesOpen|gio.ApplicationHandlesCommandLine),
		settings:    st,
		bus:         b,
		audio:       audio,
		ctx:         ctx,
		cancel:      cancel,
	}

	// The embedded GResource bundle carries the app icon; GtkApplication
	// adds <base-path>/icons to the icon theme on startup.
	resources.Register()
	app.ConnectStartup(func() {
		gtk.WindowSetDefaultIconName(settings.SchemaID)
		applyColorScheme(st)
		clock.Watch()
		// Images a crash left in the cache for other apps.
		richtext.RemoveOpenedImages()
	})

	app.AddMainOption("fullscreen", 0, glib.OptionFlagNone, glib.OptionArgNone,
		i18n.Tr("Show the window in fullscreen"), "")
	app.AddMainOption("server-manager", 0, glib.OptionFlagNone, glib.OptionArgNone,
		i18n.Tr("Open the Server Manager"), "")
	app.ConnectCommandLine(func(cmd *gio.ApplicationCommandLine) int {
		app.commandLine(cmd.Arguments()[1:], cmd.OptionsDict(), cmd.CreateFileForArg)
		// A second instance waits until the command line is released,
		// which Go would leave to the garbage collector.
		cmd.SetExitStatus(0)
		cmd.Done()
		return 0
	})
	app.ConnectActivate(func() { app.ensureWindow() })
	app.ConnectOpen(func(files []gio.Filer, _ string) {
		if !app.ensureWindow() {
			return
		}
		for _, file := range files {
			if req, ok := ParseConnectURL(file.URI()); ok {
				app.RequestConnect(req)
			}
		}
	})
	// Shutdown covers session-ending paths where no CloseRequest fires;
	// normal window close cancels the window context first.
	app.ConnectShutdown(func() {
		app.cancel()
		richtext.RemoveOpenedImages()
	})

	app.registerActions()
	app.registerQuitNoticeActions()
	app.quitNotice = newQuitNotice(app)
	app.registerSearchNoticeActions()
	app.searchNotice = newSearchNotice(app)
	app.presence = presence.NewTracker()
	app.notifier = newNotifier(app)
	// TRANSLATORS: Name of Murmel's sound stream for event sounds in the
	// system's volume controls.
	app.soundPlayer = effects.NewPlayer(device.WithStreamNames(audio, "", i18n.Tr("Event sounds")))
	app.sounds = newEventSounds(app)
	app.presence.Subscribe(app.ctx, app.bus)
	return app
}

// OnConnect installs the handler invoked for every connect request - both
// the empty-state Connect button and mumble:// URLs from the command line
// or a second instance. The connection controller points this at its dialog.
func (a *App) OnConnect(f func(req ConnectRequest)) { a.connectRequested = f }

// OnOpenChat installs the handler invoked when a conversation should be
// shown - activating a PM notification. main.go points this at the chat view.
func (a *App) OnOpenChat(f func(session uint32)) { a.onOpenChat = f }

// SoundPlayer returns the player for event sounds (preferences preview).
func (a *App) SoundPlayer() *effects.Player { return a.soundPlayer }

// PrefsGeneralPage names the preferences page with the general settings,
// the passwords among them.
const PrefsGeneralPage = "general"

// PrefsMovePasswords opens the preferences on the general page at the row
// that moves passwords from the unencrypted file to the keyring.
const PrefsMovePasswords = "move-passwords"

// PrefsInputPage, PrefsOutputPage and PrefsChatPage name the preferences
// pages of the microphone, of the output device and of the chat.
const (
	PrefsInputPage  = "audio-input"
	PrefsOutputPage = "audio-output"
	PrefsChatPage   = "chat"
)

// OnPreferences installs the handler invoked when the user opens Preferences:
// app.preferences opens them on the first page (page ""), and
// app.preferences-page on the page its parameter names.
func (a *App) OnPreferences(f func(page string)) { a.prefsRequested = f }

// OnSavedPasswords installs the handler invoked when the user opens the
// saved passwords.
func (a *App) OnSavedPasswords(f func()) { a.savedPasswordsRequested = f }

// OnBanList installs the handler invoked when the user opens the ban list.
// main.go points this at admin.ShowBanList(win, bus).
func (a *App) OnBanList(f func()) { a.banListRequested = f }

// OnUserList installs the handler invoked when the user opens the user list.
// main.go points this at admin.ShowUserList(win, bus).
func (a *App) OnUserList(f func()) { a.userListRequested = f }

// RequestConnect hands a connect request to the connect dialog. Main loop only.
func (a *App) RequestConnect(req ConnectRequest) {
	slog.Info("connect requested", "host", req.Host, "port", req.Port)
	if a.connectRequested != nil {
		a.connectRequested(req)
	}
}

// Context is cancelled once the application shuts down; long-lived UI-side
// workers (the connection controller, the voice engine) watch it for teardown.
func (a *App) Context() context.Context { return a.ctx }

// Window returns the main application window. It is non-nil only after the
// first Activate signal (i.e. after ensureWindow has run). Callers that
// depend on the window being present should use ConnectActivate or OnActivate.
func (a *App) Window() *Window { return a.window }

// WindowActive reports whether the main window currently has focus. Used by
// the notifier to gate PM notifications.
func (a *App) WindowActive() bool {
	return a.window != nil && a.window.IsActive()
}

// ensureWindow shows the main window, building it first if needed. It
// reports false once the window was closed: Murmel is ending then.
func (a *App) ensureWindow() bool {
	if !a.createWindow() {
		return false
	}
	a.window.Present()
	return true
}

// createWindow builds the main window unless it exists, without showing it.
// It reports false once the window was closed.
func (a *App) createWindow() bool {
	if a.windowGone {
		return false
	}
	if a.window != nil {
		return true
	}
	a.window = newWindow(a)
	a.watchSearchNotice(a.window)
	if a.windowCreated != nil {
		a.windowCreated(a.window)
	}
	return true
}

// windowClosed ends Murmel once its main window is gone. Without this the
// inactivity timeout that a start by the search needs would keep the
// process, and with it the application's name on the session bus, for a
// while, and a new start would reach this ending process.
func (a *App) windowClosed() {
	a.windowGone = true
	a.window = nil
	a.Quit()
}

// commandLine handles a start from the command line, in this process or
// handed over by a second one: args (after the program name) are links that
// open as on a desktop launch, fileFor turns each into a file; without any,
// the window is shown. The option fullscreen puts the window into
// fullscreen before it is shown, so a new window opens in fullscreen; it
// never leaves it. The option server-manager opens the Server Manager, as
// the launcher's Server Manager action does; links open their own.
func (a *App) commandLine(args []string, options *glib.VariantDict, fileFor func(arg string) *gio.File) {
	files := make([]gio.Filer, 0, len(args))
	for _, arg := range args {
		files = append(files, fileFor(arg))
	}
	if options.Contains("fullscreen") && a.createWindow() {
		a.window.Fullscreen()
	}
	switch {
	case len(files) > 0:
		a.Open(files, "")
	case options.Contains("server-manager"):
		a.ActivateAction("connect", nil)
	default:
		a.Activate()
	}
}

// OnWindowCreated installs the handler that wires the subsystems (channel
// tree, chat, connection controller) into the main window. It runs exactly
// once, when the window is created - whether the app was started normally
// (activate) or by a mumble:// link (open, where activate never fires) -
// so repeated activations never wire anything twice.
func (a *App) OnWindowCreated(f func(win *Window)) { a.windowCreated = f }

func (a *App) registerActions() {
	quit := gio.NewSimpleAction("quit", nil)
	quit.ConnectActivate(func(*glib.Variant) {
		if a.window != nil {
			a.window.quit()
		} else {
			a.Quit()
		}
	})
	a.AddAction(quit)

	// open-chat target is the sender session serialized as a string variant
	// by the notifier's default action.
	openChat := gio.NewSimpleAction("open-chat", glib.NewVariantType("s"))
	openChat.ConnectActivate(func(v *glib.Variant) {
		session, err := strconv.ParseUint(v.String(), 10, 32)
		if err != nil {
			slog.Warn("open-chat: bad session target", "target", v.String())
			return
		}
		a.openChat(uint32(session))
	})
	a.AddAction(openChat)

	// connect opens the connect dialog, also while connected: connecting
	// there replaces the current connection. From the launcher it can be
	// the first thing a start does: the window opens with it.
	connect := gio.NewSimpleAction("connect", nil)
	connect.ConnectActivate(func(*glib.Variant) {
		if a.ensureWindow() {
			a.RequestConnect(ConnectRequest{})
		}
	})
	a.AddAction(connect)

	preferences := gio.NewSimpleAction("preferences", nil)
	preferences.ConnectActivate(func(*glib.Variant) {
		if a.prefsRequested != nil {
			a.prefsRequested("")
		}
	})
	a.AddAction(preferences)

	preferencesPage := gio.NewSimpleAction("preferences-page", glib.NewVariantType("s"))
	preferencesPage.ConnectActivate(func(page *glib.Variant) {
		if a.prefsRequested != nil && page != nil {
			a.prefsRequested(page.String())
		}
	})
	a.AddAction(preferencesPage)

	savedPasswords := gio.NewSimpleAction("saved-passwords", nil)
	savedPasswords.ConnectActivate(func(*glib.Variant) {
		if a.savedPasswordsRequested != nil {
			a.savedPasswordsRequested()
		}
	})
	a.AddAction(savedPasswords)

	banList := gio.NewSimpleAction("banlist", nil)
	banList.ConnectActivate(func(*glib.Variant) {
		if a.banListRequested != nil {
			a.banListRequested()
		}
	})
	a.AddAction(banList)

	keys := gio.NewSimpleAction("shortcuts", nil)
	keys.ConnectActivate(func(*glib.Variant) { a.showShortcuts() })
	a.AddAction(keys)

	about := gio.NewSimpleAction("about", nil)
	about.ConnectActivate(func(*glib.Variant) { a.showAbout() })
	a.AddAction(about)

	disconnect := gio.NewSimpleAction("disconnect", nil)
	disconnect.ConnectActivate(func(*glib.Variant) { a.bus.Emit(bus.DisconnectRequested{}) })
	a.AddAction(disconnect)

	reconnectNow := gio.NewSimpleAction("reconnect-now", nil)
	reconnectNow.ConnectActivate(func(*glib.Variant) { a.bus.Emit(bus.ReconnectNowRequested{}) })
	a.AddAction(reconnectNow)

	userList := gio.NewSimpleAction("userlist", nil)
	userList.ConnectActivate(func(*glib.Variant) {
		if a.userListRequested != nil {
			a.userListRequested()
		}
	})
	a.AddAction(userList)

	a.trackServerActions(disconnect, reconnectNow, banList, userList)

	// GNOME HIG accelerators; the win.* actions themselves live on Window.
	a.SetAccelsForAction("app.quit", []string{"<Primary>q"})
	a.SetAccelsForAction("app.connect", []string{"<Primary>n"})
	a.SetAccelsForAction("app.preferences", []string{"<Primary>comma"})
	a.SetAccelsForAction("app.shortcuts", []string{"<Primary>question"})
	a.SetAccelsForAction("win.fullscreen", []string{"F11"})
	a.SetAccelsForAction("win.switch-pane", []string{"F6", "<Shift>F6"})
	a.SetAccelsForAction("win.find-channel", []string{"<Primary>f"})
	a.SetAccelsForAction("win.filter-channels", []string{"<Primary><Shift>f"})
	a.SetAccelsForAction("win.sidebar-edge", []string{"F8"})
}

// trackServerActions enables the server actions only while connected
// (Disconnect, and Try Now alone, also while an automatic reconnect runs),
// and the admin lists only with the matching root-channel permission
// (ban list: Ban, registered users: Register). Unknown permissions count
// as not granted.
func (a *App) trackServerActions(disconnect, reconnectNow, banList, userList *gio.SimpleAction) {
	connected, reconnecting := false, false
	update := func() {
		var root gumble.Permission
		if ch, ok := a.bus.State().Channels[0]; ok && ch.Permissions != nil {
			root = gumble.Permission(*ch.Permissions)
		}
		// Disconnect also ends an automatic reconnect.
		disconnect.SetEnabled(connected || reconnecting)
		reconnectNow.SetEnabled(reconnecting)
		banList.SetEnabled(connected && root.Has(gumble.PermissionBan))
		userList.SetEnabled(connected && root.Has(gumble.PermissionRegister))
	}
	update()
	bus.SubscribeCtx(a.ctx, a.bus, func(bus.Connected) { connected, reconnecting = true, false; update() })
	bus.SubscribeCtx(a.ctx, a.bus, func(bus.Reconnecting) { reconnecting = true; update() })
	bus.SubscribeCtx(a.ctx, a.bus, func(bus.ReconnectEnded) {
		reconnecting = false
		// Only after the start page has switched to Server Manager… and moved
		// the focus off Cancel (its handler runs later in this dispatch):
		// a focused button whose action is turned off loses the focus.
		glib.IdleAdd(update)
	})
	bus.SubscribeCtx(a.ctx, a.bus, func(bus.Disconnected) { connected = false; update() })
	bus.SubscribeCtx(a.ctx, a.bus, func(bus.ConnectError) { connected = false; update() })
	bus.SubscribeCtx(a.ctx, a.bus, func(ev bus.ChannelUpdated) {
		if ev.Channel.ID == 0 {
			update()
		}
	})
}
