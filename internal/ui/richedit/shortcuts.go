package richedit

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/one337/murmel/internal/i18n"
)

// Shortcut is one of the editor's keyboard shortcuts for the shortcuts
// window: what it does and its keys (GTK accelerators, space-separated).
type Shortcut struct {
	Title, Accel string
}

// Shortcuts are the editor's shortcuts in the order of its context menu,
// bold, italic and underlined first, going into a table and opening the
// menu last: each menu entry with a shortcut once (inserting and editing a
// link share theirs), without the menu's "…". Those for list items are
// ListShortcuts.
func Shortcuts() []Shortcut {
	out := []Shortcut{
		{i18n.Tr("Bold"), "<Control>b"},
		{i18n.Tr("Italic"), "<Control>i"},
		{i18n.Tr("Underline"), "<Control>u"},
	}
	seen := map[string]bool{}
	model := menuModel(false)
	for i := 0; i < model.NItems(); i++ {
		link := model.ItemLink(i, gio.MENU_LINK_SECTION)
		if link == nil {
			continue
		}
		sec := gio.BaseMenuModel(link)
		for j := 0; j < sec.NItems(); j++ {
			label := sec.ItemAttributeValue(j, gio.MENU_ATTRIBUTE_LABEL, nil)
			accel := sec.ItemAttributeValue(j, "accel", nil)
			if label == nil || accel == nil || seen[accel.String()] || strings.HasSuffix(accel.String(), "Tab") {
				continue
			}
			seen[accel.String()] = true
			keys := accel.String()
			if extra := moreKeys[keys]; extra != "" {
				keys += " " + extra
			}
			out = append(out, Shortcut{strings.TrimSuffix(label.String(), "…"), keys})
		}
	}
	return append(out,
		// TRANSLATORS: In the shortcuts window: with the text cursor at a
		// table in the text.
		Shortcut{i18n.Tr("Go into the table at the cursor"), "Tab"},
		Shortcut{i18n.Tr("Open the context menu"), "Menu <Shift>F10"})
}

// ListShortcuts are the keys in a list.
func ListShortcuts() []Shortcut {
	return []Shortcut{
		{i18n.Tr("Indent"), "Tab"},
		{i18n.Tr("Outdent"), "<Shift>Tab"},
		// TRANSLATORS: In the shortcuts window: starts a new line inside a
		// bullet point, without a new bullet.
		{i18n.Tr("New line within a list item"), "<Alt>Return"},
	}
}

// TableShortcuts are the keys in a table.
func TableShortcuts() []Shortcut {
	return []Shortcut{
		{i18n.Tr("Next cell; from the last one, a new row"), "Tab"},
		{i18n.Tr("Previous cell"), "<Shift>Tab"},
		{i18n.Tr("Cell below"), "Return"},
		{i18n.Tr("New line within the cell"), "<Alt>Return"},
		{i18n.Tr("Leave the table; then Enter sends the message"), "Escape"},
	}
}

// moreKeys are further keys for a menu entry than the one it shows.
var moreKeys = map[string]string{"<Shift><Control>z": "<Control>y"}
