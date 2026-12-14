package prefs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/chat"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/weakref"
)

// chatImages are the chat-images-save setting's values, in the combo's order.
var chatImages = []string{chat.SaveImagesOff, chat.SaveImagesReceived, chat.SaveImagesSent, chat.SaveImagesAll}

// chooseFolder asks for a folder. Tests replace it.
var chooseFolder = gfileio.ChooseFolder

// chatImagesGroup chooses which images from the chat are saved as files,
// and where. Turning it on without a folder asks for one at once; without
// an answer it stays off.
func chatImagesGroup(st settings.Settings, b *bus.Bus, pw *adw.PreferencesDialog) *adw.PreferencesGroup {
	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Images"))
	group.SetDescription(i18n.Tr("Murmel also keeps images from the chat as files, sorted by server, channel and day."))

	save := adw.NewComboRow()
	// TRANSLATORS: Chat setting: which images from the chat are kept as files.
	save.SetTitle(i18n.Tr("Save Images"))
	save.SetUseSubtitle(true)
	save.SetModel(gtk.NewStringList([]string{
		i18n.Tr("Off"),
		// TRANSLATORS: Choice of "Save Images": those that others sent.
		i18n.Tr("Received Images"),
		// TRANSLATORS: Choice of "Save Images": those one sent oneself.
		i18n.Tr("Sent Images"),
		// TRANSLATORS: Choice of "Save Images": received and sent ones.
		i18n.Tr("All Images"),
	}))

	folder := adw.NewActionRow()
	folder.SetUseMarkup(false)
	// TRANSLATORS: Chat setting: the folder that images are saved in.
	folder.SetTitle(i18n.Tr("Folder"))
	warning := gtk.NewImageFromIconName("dialog-warning-symbolic")
	warning.AddCSSClass("warning")
	folder.AddPrefix(warning)
	// TRANSLATORS: Button beside the folder for saved images.
	choose := gtk.NewButtonWithLabel(i18n.Tr("Choose…"))
	choose.SetVAlign(gtk.AlignCenter)
	choose.SetTooltipText(i18n.Tr("Choose Folder"))
	// Not the row's activatable widget: the row would give the button its
	// own title as the name for screen readers.
	folder.AddSuffix(choose)

	w := chatImageRows{save: weakref.New(save), folder: weakref.New(folder), warning: weakref.New(warning), syncing: new(bool), shown: new(string)}
	w.sync(st)
	pwRef := weakref.New(pw)
	// ask passes a folder the user chose to done, "" for none.
	ask := func(done func(path string)) {
		pwRef.Do(func(pw *adw.PreferencesDialog) {
			chooseFolder(pw, i18n.Tr("Choose Folder"), done)
		})
	}
	onNotify(save, "selected", func(row *adw.ComboRow) {
		i := int(row.Selected())
		if *w.syncing || i >= len(chatImages) {
			return
		}
		if chatImages[i] == chat.SaveImagesOff || st.ChatImagesFolder() != "" {
			st.SetChatImagesSave(chatImages[i])
			w.sync(st)
			return
		}
		ask(func(path string) {
			if path == "" {
				st.SetChatImagesSave(chat.SaveImagesOff)
			} else {
				st.SetChatImagesFolder(path)
				st.SetChatImagesSave(chatImages[i])
			}
			w.sync(st)
		})
	})
	choose.ConnectClicked(func() {
		ask(func(path string) {
			if path != "" {
				st.SetChatImagesFolder(path)
				w.sync(st)
			}
		})
	})
	ctx, cancel := context.WithCancel(context.Background())
	bus.SubscribeCtx(ctx, b, func(bus.ChatImagesNotSaved) { w.sync(st) })
	onClose(pw, cancel)

	group.Add(save)
	group.Add(folder)
	return group
}

// chatImageRows holds the rows weakly, for the signal handlers attached to
// them.
type chatImageRows struct {
	save    weakref.Ref[*adw.ComboRow]
	folder  weakref.Ref[*adw.ActionRow]
	warning weakref.Ref[*gtk.Image]
	// syncing is set while the rows follow the settings, so that this is
	// not taken for the user's choice.
	syncing *bool
	// shown is the folder the row shows.
	shown *string
}

// sync makes the rows show the settings, and whether the folder can be
// used: that is asked off the main loop, as it may be on the network.
func (w chatImageRows) sync(st settings.Settings) {
	v, path := st.ChatImagesSave(), st.ChatImagesFolder()
	w.save.Do(func(row *adw.ComboRow) {
		*w.syncing = true
		for i, choice := range chatImages {
			if choice == v {
				row.SetSelected(uint(i))
			}
		}
		*w.syncing = false
	})
	w.folder.Do(func(row *adw.ActionRow) { row.SetSensitive(v != chat.SaveImagesOff) })
	if path == "" {
		// TRANSLATORS: Below "Folder" while none is chosen.
		w.showFolder(i18n.Tr("None chosen"), false)
		*w.shown = ""
		return
	}
	shown := shownFolder(path)
	if v == chat.SaveImagesOff || path != *w.shown {
		w.showFolder(shown, false)
	}
	*w.shown = path
	if v == chat.SaveImagesOff {
		return
	}
	go func() {
		err := chat.CheckImageFolder(path)
		glib.IdleAdd(func() {
			if st.ChatImagesFolder() != path || st.ChatImagesSave() == chat.SaveImagesOff {
				return // changed meanwhile
			}
			if err != nil {
				// TRANSLATORS: Below "Folder"; %s is the folder.
				w.showFolder(fmt.Sprintf(i18n.Tr("%s – Murmel cannot save images here"), shown), true)
				return
			}
			w.showFolder(shown, false)
		})
	}()
}

func (w chatImageRows) showFolder(text string, warn bool) {
	w.folder.Do(func(row *adw.ActionRow) { row.SetSubtitle(text) })
	w.warning.Do(func(icon *gtk.Image) { icon.SetVisible(warn) })
}

// portalFolder matches a folder the desktop portal shares with a sandboxed
// app.
var portalFolder = regexp.MustCompile(`^/run/user/\d+/doc/[^/]+/`)

// hostPath is the folder's path outside the sandbox, as the document portal
// tells it, or "". Tests replace it.
var hostPath = func(path string) string {
	buf := make([]byte, 4096)
	n, err := syscall.Getxattr(path, "user.document-portal.host-path", buf)
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(buf[:n]), "\x00")
}

// shownFolder is path as shown to the user: below the home folder as ~/…,
// and for one shared by the portal where it really is, or at least its name.
func shownFolder(path string) string {
	if portalFolder.MatchString(path) {
		real := hostPath(path)
		if real == "" {
			return filepath.Base(path)
		}
		path = real
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return tildePath(path, home)
}
