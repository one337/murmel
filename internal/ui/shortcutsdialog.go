package ui

import (
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richedit"
)

// showShortcuts presents the keyboard shortcuts overview (Main Menu →
// Keyboard Shortcuts, Ctrl+?): the app's own shortcuts, which are fixed,
// and the global ones with the keys the desktop assigned (changed in
// Preferences → General).
func (a *App) showShortcuts() {
	d := adw.NewShortcutsDialog()

	general := adw.NewShortcutsSection(i18n.Tr("General"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Show keyboard shortcuts"), "<Control>question"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Open the main menu"), "F10"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Open the Server Manager"), "<Control>n"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Preferences"), "<Control>comma"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Fullscreen"), "F11"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Move between the channel list and the message field"), "F6"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Move to the sidebar's edge and back, to change its width"), "F8"))
	general.Add(adw.NewShortcutsItem(i18n.Tr("Quit"), "<Control>q"))
	d.Add(general)

	messages := adw.NewShortcutsSection(i18n.Tr("Messages"))
	messages.Add(adw.NewShortcutsItem(i18n.Tr("Send the message"), "Return"))
	messages.Add(adw.NewShortcutsItem(i18n.Tr("New line"), "<Shift>Return"))
	d.Add(messages)

	// The text fields' shortcuts, in the order of their context menu.
	editing := adw.NewShortcutsSection(i18n.Tr("Editing Text"))
	for _, s := range richedit.Shortcuts() {
		editing.Add(adw.NewShortcutsItem(s.Title, s.Accel))
	}
	d.Add(editing)

	if a.window != nil {
		g := a.window.shortcuts
		if available, _ := g.Available(); available {
			keys := map[string][]string{}
			for _, b := range g.Bindings() {
				keys[b.ID] = b.Accelerators()
			}
			global := adw.NewShortcutsSection(i18n.Tr("Global Shortcuts"))
			for _, s := range g.Shortcuts() {
				accel := strings.Join(keys[s.ID], " ")
				item := adw.NewShortcutsItem(s.Description, accel)
				if accel == "" {
					item.SetSubtitle(i18n.Tr("Not assigned – set up in Preferences → General"))
				}
				global.Add(item)
			}
			d.Add(global)
		}
	}

	d.Present(a.window)
}
