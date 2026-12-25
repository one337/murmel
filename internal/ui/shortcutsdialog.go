package ui

import (
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richedit"
)

// shortcutSection is a section of the shortcuts window. A shortcut with
// several keys has them separated by spaces.
type shortcutSection struct {
	title string
	items []richedit.Shortcut
}

// shortcutSections are Murmel's own shortcuts by where they work; every
// key a part of the window handles itself belongs here.
func shortcutSections() []shortcutSection {
	return []shortcutSection{
		{i18n.Tr("General"), []richedit.Shortcut{
			{Title: i18n.Tr("Show keyboard shortcuts"), Accel: "<Control>question"},
			{Title: i18n.Tr("Open the main menu"), Accel: "F10"},
			{Title: i18n.Tr("Open the Server Manager"), Accel: "<Control>n"},
			{Title: i18n.Tr("Preferences"), Accel: "<Control>comma"},
			{Title: i18n.Tr("Fullscreen"), Accel: "F11"},
			{Title: i18n.Tr("Move between the channel list and the message field"), Accel: "F6"},
			{Title: i18n.Tr("Move to the sidebar's edge and back, to change its width"), Accel: "F8"},
			{Title: i18n.Tr("Quit"), Accel: "<Control>q"},
		}},
		{i18n.Tr("Channel List"), []richedit.Shortcut{
			{Title: i18n.Tr("Search for channels and people"), Accel: "<Control>f"},
			{Title: i18n.Tr("Filter channels"), Accel: "<Control><Shift>f"},
			{Title: i18n.Tr("Join the channel or open the conversation"), Accel: "Return"},
			{Title: i18n.Tr("Open the conversation"), Accel: "space"},
			{Title: i18n.Tr("Expand the channel, then go inside"), Accel: "Right"},
			{Title: i18n.Tr("Collapse the channel, then go one level up"), Accel: "Left"},
			{Title: i18n.Tr("Open the context menu"), Accel: "Menu <Shift>F10"},
		}},
		// TRANSLATORS: Section of the shortcuts window: the keys after
		// "Move…" was chosen in a user's context menu.
		{i18n.Tr("Moving a User"), []richedit.Shortcut{
			{Title: i18n.Tr("Pick the channel"), Accel: "Up Down"},
			{Title: i18n.Tr("First or last channel"), Accel: "Home End"},
			// TRANSLATORS: Keys Page Up and Page Down in the channel list.
			{Title: i18n.Tr("One page up or down"), Accel: "Page_Up Page_Down"},
			{Title: i18n.Tr("Expand or collapse the channel"), Accel: "Right Left"},
			{Title: i18n.Tr("Move to this channel"), Accel: "Return"},
			{Title: i18n.Tr("Cancel"), Accel: "Escape"},
		}},
		{i18n.Tr("Message List"), []richedit.Shortcut{
			{Title: i18n.Tr("Previous or next message"), Accel: "Up Down"},
			{Title: i18n.Tr("Go into the message's text"), Accel: "Return"},
			{Title: i18n.Tr("Back to the message, then to the message field"), Accel: "Escape"},
		}},
		{i18n.Tr("Message Field"), []richedit.Shortcut{
			{Title: i18n.Tr("Send the message"), Accel: "Return"},
			{Title: i18n.Tr("New line"), Accel: "<Shift>Return"},
		}},
		// The text fields' shortcuts, in the order of their context menu.
		{i18n.Tr("Editing Text"), richedit.Shortcuts()},
		// TRANSLATORS: Section of the shortcuts window: the keys in a list
		// that is being written.
		{i18n.Tr("In a List"), richedit.ListShortcuts()},
		// TRANSLATORS: Section of the shortcuts window: the keys in a table
		// that is being written.
		{i18n.Tr("In a Table"), richedit.TableShortcuts()},
		// TRANSLATORS: Section of the shortcuts window: an image of the
		// chat opened over the window.
		{i18n.Tr("Image View"), []richedit.Shortcut{
			{Title: i18n.Tr("Save the image"), Accel: "<Control>s"},
		}},
	}
}

// showShortcuts presents the keyboard shortcuts overview (Main Menu →
// Keyboard Shortcuts, Ctrl+?): the app's own shortcuts, which are fixed,
// and the global ones with the keys the desktop assigned (changed in
// Preferences → General).
func (a *App) showShortcuts() {
	d := adw.NewShortcutsDialog()

	for _, sec := range shortcutSections() {
		section := adw.NewShortcutsSection(sec.title)
		for _, s := range sec.items {
			section.Add(adw.NewShortcutsItem(s.Title, s.Accel))
		}
		d.Add(section)
	}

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
					item.SetSubtitle(i18n.Tr("Not assigned - set up in Preferences → General"))
				}
				global.Add(item)
			}
			d.Add(global)
		}
	}

	d.Present(a.window)
}
