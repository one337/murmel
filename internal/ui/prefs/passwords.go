package prefs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/secrets"
	"github.com/one337/murmel/internal/ui/weakref"
)

// passwordRows are the rows of the Passwords group.
type passwordRows struct {
	// status says where passwords are saved.
	status *adw.ActionRow
	// file turns the unencrypted file on and off with fileSwitch, which
	// shows the change only once it is confirmed and done.
	file       *adw.ActionRow
	fileSwitch *gtk.Switch
	// damaged names unreadable password files that were set aside.
	damaged *adw.ActionRow
	// move names passwords left in the file; moveButton, the row below
	// it, moves them into the keyring.
	move       *adw.ActionRow
	moveButton *adw.ButtonRow
	// statusFolder and moveFolder open the folder of the file the
	// status row and the move row name.
	statusFolder, moveFolder *gtk.Button
}

// weakPasswordRows holds the rows weakly, for signal handlers attached to
// them (a strong reference there would keep them alive).
type weakPasswordRows struct {
	status, damaged, move weakref.Ref[*adw.ActionRow]
	file                  weakref.Ref[*adw.ActionRow]
	fileSwitch            weakref.Ref[*gtk.Switch]
	moveButton            weakref.Ref[*adw.ButtonRow]
	statusFolder          weakref.Ref[*gtk.Button]
	// syncing is set while the rows follow the state, so the switch's
	// change is not taken for the user's.
	syncing *bool
}

func (r *passwordRows) weak() weakPasswordRows {
	return weakPasswordRows{
		status: weakref.New(r.status), damaged: weakref.New(r.damaged), move: weakref.New(r.move),
		file: weakref.New(r.file), fileSwitch: weakref.New(r.fileSwitch), moveButton: weakref.New(r.moveButton), statusFolder: weakref.New(r.statusFolder),
		syncing: new(bool),
	}
}

// passwordsGroup says where passwords are saved and offers the unencrypted
// file; its switch is the password-storage setting (on: "file", off:
// "auto"). It follows changes while pw is open.
func passwordsGroup(passwords secrets.Passwords, st settings.Settings, b *bus.Bus, pw *adw.PreferencesDialog) (*adw.PreferencesGroup, *passwordRows) {
	group := adw.NewPreferencesGroup()
	group.SetTitle(i18n.Tr("Passwords"))
	r := &passwordRows{
		status:       adw.NewActionRow(),
		file:         adw.NewActionRow(),
		fileSwitch:   gtk.NewSwitch(),
		damaged:      adw.NewActionRow(),
		move:         adw.NewActionRow(),
		moveButton:   adw.NewButtonRow(),
		statusFolder: folderButton(),
		moveFolder:   folderButton(),
	}
	for _, row := range []*adw.ActionRow{r.status, r.damaged, r.move} {
		row.SetUseMarkup(false)
	}
	r.file.SetUseMarkup(false)
	r.file.SetTitle(i18n.Tr("Save Passwords in an Unencrypted File"))
	r.fileSwitch.SetVAlign(gtk.AlignCenter)
	r.file.AddSuffix(r.fileSwitch)
	r.file.SetActivatableWidget(r.fileSwitch)
	r.damaged.SetTitle(i18n.Tr("A damaged password file was set aside"))
	r.damaged.AddCSSClass("warning")
	r.moveButton.SetTitle(i18n.Tr("Move to Keyring"))
	r.status.AddSuffix(r.statusFolder)
	r.move.AddSuffix(r.moveFolder)
	group.Add(r.status)
	group.Add(r.file)
	group.Add(r.damaged)
	group.Add(r.move)
	group.Add(r.moveButton)

	w := r.weak()
	pwRef := weakref.New(pw)
	toast := func(text string) {
		pwRef.Do(func(pw *adw.PreferencesDialog) {
			t := adw.NewToast(text)
			t.SetUseMarkup(false)
			pw.AddToast(t)
		})
	}
	// ask presents a confirmation over the preferences.
	ask := func(f func(parent gtk.Widgetter)) { pwRef.Do(func(pw *adw.PreferencesDialog) { f(pw) }) }
	// run calls op off the main loop and toasts failed when it fails, or
	// that the keyring is locked (the rows then show the state again).
	run := func(op func() error, failed string, done func()) {
		go func() {
			err := op()
			glib.IdleAdd(func() bool {
				if err != nil {
					slog.Warn("passwords", "err", err)
					if secrets.KindOf(err) == secrets.Refused {
						// TRANSLATORS: One-line notification; keep it under about 40 characters.
						failed = i18n.Tr("Nothing changed: the keyring is locked")
					}
					toast(failed)
					w.sync(passwords)
				} else if done != nil {
					done()
				}
				return false
			})
		}()
	}
	w.sync(passwords)

	showFolder := func() {
		pwRef.Do(func(pw *adw.PreferencesDialog) {
			openFolder(gfileio.WindowOf(pw), passwords.File().Path, func(err error) {
				if err != nil {
					slog.Warn("open folder", "err", err)
					// TRANSLATORS: One-line notification; keep it under about 40 characters.
					toast(i18n.Tr("Could not open the folder"))
				}
			})
		})
	}
	r.statusFolder.ConnectClicked(showFolder)
	r.moveFolder.ConnectClicked(showFolder)

	// The switch moves at once, its state (on or off) follows only once the
	// change is confirmed and done; declined or failed, it moves back.
	r.fileSwitch.ConnectStateSet(func(on bool) bool {
		if *w.syncing {
			return false
		}
		// A click does not focus the switch; with the focus on it, it
		// gets the focus back after the question.
		w.fileSwitch.Do(func(sw *gtk.Switch) { sw.GrabFocus() })
		info := passwords.File()
		// The setting follows once the passwords are where it says (the
		// switch's state with the change of storage).
		setStorage := func(v string) func() { return func() { st.SetPasswordStorage(v) } }
		// askThen runs op after the confirmation, or shows the state
		// again when it is declined.
		askThen := func(confirmation func(gtk.Widgetter, secrets.FileInfo, func(bool)), then func()) {
			ask(func(parent gtk.Widgetter) {
				confirmation(parent, info, func(ok bool) {
					if !ok {
						w.sync(passwords)
						return
					}
					then()
				})
			})
		}
		switch {
		case on && info.Keyring:
			askThen(confirmCopyToFile, func() {
				keys := savedKeys(st.Servers())
				run(func() error { return passwords.ChooseFile(keys) },
					// TRANSLATORS: One-line notification; keep it under about 40 characters.
					i18n.Tr("Passwords not copied to the file"), setStorage("file"))
			})
		case on:
			askThen(confirmPasswordFile, func() {
				// TRANSLATORS: One-line notification; keep it under about 40 characters.
				run(passwords.UseFile, i18n.Tr("Password file not created"), setStorage("file"))
			})
		case info.Keyring:
			askThen(confirmMovePasswords, func() {
				// TRANSLATORS: One-line notification; keep it under about 40 characters.
				run(passwords.ChooseKeyring, i18n.Tr("Passwords not moved: file kept"), setStorage("auto"))
			})
		default:
			askThen(confirmDeletePasswordFile, func() {
				// TRANSLATORS: One-line notification; keep it under about 40 characters.
				run(passwords.StopUsingFile, i18n.Tr("Password file not deleted"), setStorage("auto"))
			})
		}
		return true
	})
	r.moveButton.ConnectActivated(func() {
		ask(func(parent gtk.Widgetter) {
			confirmMovePasswords(parent, passwords.File(), func(ok bool) {
				if !ok {
					return
				}
				w.moveButton.Do(func(b *adw.ButtonRow) { b.SetSensitive(false) })
				run(passwords.MoveToKeyring,
					// TRANSLATORS: One-line notification; keep it under about 40 characters.
					i18n.Tr("Passwords not moved: file kept"),
					// TRANSLATORS: One-line notification; keep it under about 40 characters.
					func() { toast(i18n.Tr("Passwords moved to your keyring")) })
			})
		})
	})

	ctx, cancel := context.WithCancel(context.Background())
	bus.SubscribeCtx(ctx, b, func(bus.PasswordStorageChanged) { w.sync(passwords) })
	onClose(pw, cancel)
	return group, r
}

// sync makes the rows show the state of passwords (rows already gone are
// left alone).
func (w weakPasswordRows) sync(passwords secrets.Passwords) {
	status, ok1 := w.status.Get()
	file, ok2 := w.file.Get()
	sw, ok7 := w.fileSwitch.Get()
	damaged, ok3 := w.damaged.Get()
	move, ok4 := w.move.Get()
	button, ok5 := w.moveButton.Get()
	folder, ok6 := w.statusFolder.Get()
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
		return
	}
	state, info := passwords.State(), shownFile(passwords.File())
	title, subtitle := passwordStorageText(state, secrets.Sandboxed("/.flatpak-info"))
	if state == secrets.InFile {
		subtitle = info.Path
	}
	status.SetTitle(title)
	status.SetSubtitle(subtitle)
	folder.SetVisible(state == secrets.InFile)

	*w.syncing = true
	file.SetVisible(info.Offered)
	sw.SetActive(state == secrets.InFile)
	sw.SetState(state == secrets.InFile)
	if info.Keyring {
		file.SetSubtitle(i18n.Tr("Also for sessions without a keyring, such as Steam Game Mode. Anyone who can read your files can read them"))
	} else {
		file.SetSubtitle(i18n.Tr("Anyone who can read your files can read them"))
	}
	*w.syncing = false

	damaged.SetVisible(len(info.Damaged) > 0)
	damaged.SetSubtitle(strings.Join(info.Damaged, "\n"))

	left := info.LeftNextTo(state)
	move.SetVisible(left)
	move.SetTitle(fmt.Sprintf(i18n.TrN("%d password is in an unencrypted file",
		"%d passwords are in an unencrypted file", info.Count), info.Count))
	move.SetSubtitle(info.Path)
	button.SetVisible(left)
	button.SetSensitive(left)
}

// passwordStorageText is the title and subtitle of the Passwords row.
func passwordStorageText(s secrets.State, sandboxed bool) (title, subtitle string) {
	switch s {
	case secrets.InKeyring:
		return i18n.Tr("Saved in your keyring"), ""
	case secrets.InFile:
		return i18n.Tr("Saved in an unencrypted file"), ""
	case secrets.NoKeyring:
		if sandboxed {
			return i18n.Tr("Passwords are not saved"),
				i18n.Tr("No keyring found: the desktop offers no Secret portal.")
		}
		return i18n.Tr("Passwords are not saved"),
			i18n.Tr("No keyring found. To save passwords, set up a keyring such as GNOME Keyring, KWallet or oo7.")
	}
	return i18n.Tr("Looking for a keyring…"), ""
}

// confirm asks heading/body with a cancel and an action response and
// tells answer whether the action was chosen. Tests replace it to answer.
var confirm = func(parent gtk.Widgetter, heading, body, action string, appearance adw.ResponseAppearance, answer func(bool)) {
	alert := adw.NewAlertDialog(heading, body)
	alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	alert.AddResponse("ok", action)
	alert.SetResponseAppearance("ok", appearance)
	alert.SetDefaultResponse("cancel")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(response string) { answer(response == "ok") })
	alert.Present(parent)
}

// folderButton is a button that opens the folder of the password file.
func folderButton() *gtk.Button {
	b := gtk.NewButtonFromIconName("folder-open-symbolic")
	b.AddCSSClass("flat")
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(i18n.Tr("Open Folder"))
	b.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Open Folder"))})
	return b
}

// openFolder shows the folder that holds path in the file manager, with
// the file selected (in a sandbox through the desktop portal), and tells
// done whether it could. Tests replace it.
var openFolder = func(parent *gtk.Window, path string, done func(error)) {
	l := gtk.NewFileLauncher(gio.NewFileForPath(path))
	l.OpenContainingFolder(context.Background(), parent, func(res gio.AsyncResulter) {
		done(l.OpenContainingFolderFinish(res))
	})
}

// shownFile is info with its paths as shown to the user (see tildePath).
func shownFile(info secrets.FileInfo) secrets.FileInfo {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	info.Path = tildePath(info.Path, home)
	damaged := make([]string, len(info.Damaged))
	for i, p := range info.Damaged {
		damaged[i] = tildePath(p, home)
	}
	info.Damaged = damaged
	return info
}

// tildePath writes path below the home folder home as ~/…, the way file
// managers and terminals show it; other paths stay as they are.
func tildePath(path, home string) string {
	home = strings.TrimRight(home, "/")
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+"/"); ok {
		return "~/" + rest
	}
	return path
}

func confirmPasswordFile(parent gtk.Widgetter, info secrets.FileInfo, answer func(bool)) {
	info = shownFile(info)
	confirm(parent, i18n.Tr("Save Passwords Unencrypted?"),
		fmt.Sprintf(i18n.Tr("Passwords will be saved as plain text in %s. Only your user account can open the file, but every program you run can read it, and so can anyone with access to your files or backups."), info.Path),
		i18n.Tr("_Save Unencrypted"), adw.ResponseDestructive, answer)
}

func confirmDeletePasswordFile(parent gtk.Widgetter, info secrets.FileInfo, answer func(bool)) {
	confirm(parent, i18n.Tr("Delete Saved Passwords?"), deletePasswordFileBody(info), i18n.Tr("_Delete"), adw.ResponseDestructive, answer)
}

// deletePasswordFileBody says what switching the file off deletes: the file
// (named as empty when it holds no password) and any damaged copies.
func deletePasswordFileBody(info secrets.FileInfo) string {
	info = shownFile(info)
	body := fmt.Sprintf(i18n.Tr("The empty password file %s will be deleted."), info.Path)
	if info.Count > 0 {
		body = fmt.Sprintf(i18n.TrN("The %d password saved in %s will be deleted.",
			"The %d passwords saved in %s will be deleted.", info.Count), info.Count, info.Path)
	}
	if len(info.Damaged) > 0 {
		body += "\n\n" + i18n.Tr("These damaged copies will be deleted as well:") + "\n" + strings.Join(info.Damaged, "\n")
	}
	return body + "\n\n" + i18n.Tr("Without a keyring, no passwords are saved after that.")
}

func confirmMovePasswords(parent gtk.Widgetter, info secrets.FileInfo, answer func(bool)) {
	info = shownFile(info)
	body := fmt.Sprintf(i18n.Tr("Each password is saved in your keyring and read back. When all of them are there, %s is deleted."), info.Path)
	if len(info.Damaged) > 0 {
		body += "\n\n" + i18n.Tr("These damaged copies will be deleted as well:") + "\n" + strings.Join(info.Damaged, "\n")
	}
	confirm(parent, i18n.Tr("Move Passwords to Your Keyring?"), body, i18n.Tr("_Move"), adw.ResponseSuggested, answer)
}

func confirmCopyToFile(parent gtk.Widgetter, info secrets.FileInfo, answer func(bool)) {
	info = shownFile(info)
	confirm(parent, i18n.Tr("Copy Passwords to an Unencrypted File?"),
		fmt.Sprintf(i18n.Tr("The passwords of your saved connections are copied from your keyring to %s and used from there, also where there is no keyring. Every program you run can read the file, and so can anyone with access to your files or backups."), info.Path),
		i18n.Tr("Copy to _File"), adw.ResponseDestructive, answer)
}

// savedKeys are the password keys of the saved connections.
func savedKeys(servers []settings.ServerEntry) []secrets.Key {
	keys := make([]secrets.Key, 0, len(servers))
	for _, e := range servers {
		keys = append(keys, secrets.Key{Host: e.Host, Port: e.Port, Username: e.Username})
	}
	return keys
}
