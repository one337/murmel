// Command murmel launches the Murmel GTK4/Libadwaita client.
//
// main wires the process-wide pieces - settings, certificates, the event bus,
// the application shell, and the connection controller - then hands control
// to the GTK main loop. All GTK work happens on that loop; connection and
// audio work happen on goroutines and marshal back via glib.IdleAdd.
package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/admin"
	"github.com/one337/murmel/internal/ui/avatars"
	"github.com/one337/murmel/internal/ui/channeltree"
	"github.com/one337/murmel/internal/ui/chat"
	"github.com/one337/murmel/internal/ui/connection"
	"github.com/one337/murmel/internal/ui/prefs"
	"github.com/one337/murmel/internal/ui/secrets"
)

func main() {
	home, _ := os.UserHomeDir() // none: nothing to hide
	slog.SetDefault(slog.New(newLogHandler(os.Stderr, logOptions{
		gmessagesDebug: os.Getenv("G_MESSAGES_DEBUG"), murmelDebug: os.Getenv("MURMEL_DEBUG"), home: home,
	})))
	gumble.RegisterMurmelOpusCodec()

	st := settings.New()
	ui.ApplyLanguage(st.Language()) // before any UI text is created
	b := bus.New(nil)

	certsManager, err := certs.NewManager()
	if err != nil {
		slog.Error("certs init failed", "err", err)
		os.Exit(1)
	}

	// Where passwords can be saved is found out while the window opens.
	var passwordFile *secrets.File
	if dir, err := settings.DataDir(); err == nil {
		passwordFile = secrets.NewFile(filepath.Join(dir, "passwords.json"))
	}
	passwords := secrets.Open(st.PasswordStorage(), secrets.Keyring{}, passwordFile,
		func() secrets.State { return secrets.Detect(context.Background()) },
		func() { b.Emit(bus.PasswordStorageChanged{}) })

	audio := device.NewShared(device.System{})
	app := ui.NewApp(st, b, audio)

	// Wire up the subsystems once, when the main window is created: on a
	// normal start (activate) as well as on a mumble:// link (open).
	var ctrl *connection.Controller
	app.OnWindowCreated(func(win *ui.Window) {
		ctx := app.Context()

		ctrl = connection.NewController(ctx, win, b, st, certsManager, passwords, audio)
		app.OnConnect(ctrl.OnConnectRequest)
		app.OnSearch(ui.SearchHandlers{Shown: ctrl.SearchShown, Connect: ctrl.ConnectFromSearch,
			ShowSwitch: ctrl.ShowSwitch, SwitchNow: ctrl.SwitchNow})
		ctrl.UseSearchNotices(app.SendSearchNotice, app.WithdrawSearchNotice)
		ctrl.AttachQuickConnections(win)
		if monitor := gio.NetworkMonitorGetDefault(); monitor != nil {
			ctrl.WatchNetwork(monitor)
		}

		// Tree and chat show the same avatars: decoded once.
		avatarCache := avatars.New(ctx, b)
		tree := channeltree.NewTree(ctx, b, win)
		tree.UseSettings(ctx, st)
		tree.UseAvatars(avatarCache)
		win.Sidebar().Set(tree.Root())
		win.Sidebar().SetFocus(tree.FocusEntry)
		win.UseChannelSearch(tree)

		chatView := chat.NewView(ctx, b, ctrl)
		chatView.AddChannelHeaderWidget(win.NarrowVoiceControls())
		chatView.UseBanner(win.NewPasswordBanner)
		chatView.UseSettings(ctx, st)
		chatView.UseAvatars(avatarCache)
		win.Chat().Set(chatView.Root())
		win.Chat().SetFocus(chatView.FocusComposer)
		win.OnChatHidden(chatView.FoldDescription)
		app.OnOpenChat(chatView.OpenConversation)

		app.OnPreferences(func(page string) {
			prefs.Show(win, st, certsManager, passwords, app.SoundPlayer(), audio, b, win.GlobalShortcuts())
			prefs.ShowPage(page)
		})
		app.OnSavedPasswords(ctrl.ShowSavedPasswords)
		app.OnBanList(func() { admin.ShowBanList(win, b) })
		app.OnUserList(func() { admin.ShowUserList(win, b) })
	})

	// The GNOME Shell search lists the saved connections. The provider is
	// registered before the application owns its name: a search may start
	// Murmel and call at once. Without a session bus there is no shell.
	if conn, err := gio.BusGetSync(context.Background(), gio.BusTypeSession); err == nil {
		if err := app.ExportSearchProvider(conn); err != nil {
			slog.Warn("search provider not registered", "err", err)
		}
	}

	code := app.Run(os.Args)
	if ctrl != nil {
		ctrl.FinishForgetting()
	}
	st.Flush()
	b.Close()
	os.Exit(code)
}
