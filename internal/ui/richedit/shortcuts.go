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
// bold and italic first, the line break in a list item and opening the
// menu last: each menu entry with
// a shortcut once (inserting and editing a link share theirs), without
// the menu's "…".
func Shortcuts() []Shortcut {
	out := []Shortcut{
		{i18n.Tr("Bold"), "<Control>b"},
		{i18n.Tr("Italic"), "<Control>i"},
	}
	seen := map[string]bool{}
	model := menuModel()
	for i := 0; i < model.NItems(); i++ {
		link := model.ItemLink(i, gio.MENU_LINK_SECTION)
		if link == nil {
			continue
		}
		sec := gio.BaseMenuModel(link)
		for j := 0; j < sec.NItems(); j++ {
			label := sec.ItemAttributeValue(j, gio.MENU_ATTRIBUTE_LABEL, nil)
			accel := sec.ItemAttributeValue(j, "accel", nil)
			if label == nil || accel == nil || seen[accel.String()] {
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
		// TRANSLATORS: In the shortcuts window: starts a new line inside a
		// bullet point, without a new bullet.
		Shortcut{i18n.Tr("New line within a list item"), "<Alt>Return"},
		Shortcut{i18n.Tr("Open the context menu"), "Menu <Shift>F10"})
}

// moreKeys are further keys for a menu entry than the one it shows.
var moreKeys = map[string]string{"<Shift><Control>z": "<Control>y"}
