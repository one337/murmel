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

// Shortcuts are the editor's shortcuts in the order of its context menu and
// the submenus, going into a table and opening the menu last: each menu
// entry with a shortcut once (inserting and editing a link share theirs).
// Those for list items are ListShortcuts.
func Shortcuts() []Shortcut {
	// In the submenu "Insert" the entries only say what.
	inserts := map[string]string{
		"insert-emoji": i18n.Tr("Insert Emoji"),
		"insert-link":  i18n.Tr("Insert Link"),
		"insert-table": i18n.Tr("Insert Table"),
	}
	var out []Shortcut
	var add func(m *gio.MenuModel)
	add = func(m *gio.MenuModel) {
		for i := 0; i < m.NItems(); i++ {
			for _, link := range []string{gio.MENU_LINK_SECTION, gio.MENU_LINK_SUBMENU} {
				if l := m.ItemLink(i, link); l != nil {
					add(gio.BaseMenuModel(l))
				}
			}
			label := m.ItemAttributeValue(i, gio.MENU_ATTRIBUTE_LABEL, nil)
			action := m.ItemAttributeValue(i, gio.MENU_ATTRIBUTE_ACTION, nil)
			accel := m.ItemAttributeValue(i, "accel", nil)
			if label == nil || action == nil || accel == nil || strings.HasSuffix(accel.String(), "Tab") {
				continue
			}
			name, title, keys := strings.TrimPrefix(action.String(), menuGroup+"."), label.String(), accel.String()
			if name == "edit-link" {
				continue
			}
			if t := inserts[name]; t != "" {
				title = t
			}
			if extra := moreKeys[keys]; extra != "" {
				keys += " " + extra
			}
			out = append(out, Shortcut{title, keys})
		}
	}
	add(&menuModel(false, "").MenuModel)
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
