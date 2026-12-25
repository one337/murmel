package richedit

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

// listEntry is an entry of the list button's menu.
type listEntry struct {
	action, icon, label, accel string
	on                         func(e *Editor) bool // nil: it has no state
	row                        *gtk.Button
}

func listEntries() []listEntry {
	return []listEntry{
		{action: "list", icon: "view-list-bullet-symbolic", label: i18n.Tr("Bullet List"), accel: "<Shift><Control>l", on: func(e *Editor) bool { return e.allItems(false) }},
		{action: "numbers", icon: "view-list-ordered-symbolic", label: i18n.Tr("Numbered List"), accel: "<Shift><Control>n", on: func(e *Editor) bool { return e.allItems(true) }},
		{action: "indent", icon: "format-indent-more-symbolic", label: i18n.Tr("Indent"), accel: "Tab"},
		{action: "outdent", icon: "format-indent-less-symbolic", label: i18n.Tr("Outdent"), accel: "<Shift>Tab"},
	}
}

// newListButton is the button with the menu for lists. It has the actions
// of the context menu.
func (e *Editor) newListButton() *gtk.MenuButton {
	b := gtk.NewMenuButton()
	b.SetIconName("view-list-bullet-symbolic")
	b.SetAlwaysShowArrow(true)
	b.AddCSSClass("flat")
	b.AddCSSClass("list-button")
	b.SetTooltipText(i18n.Tr("Lists"))
	if e.actions == nil {
		return b // a cell's: the one of the text around it is used
	}
	b.InsertActionGroup(menuGroup, e.actions)

	entries := listEntries()
	model := gio.NewMenu()
	for i := 0; i < len(entries); i += 2 {
		section := gio.NewMenu()
		for _, en := range entries[i : i+2] {
			it := gio.NewMenuItem(en.label, "")
			it.SetAttributeValue("custom", glibv2.NewVariantString(en.action))
			section.AppendItem(it)
		}
		model.AppendSection("", section)
	}
	menu := gtk.NewPopoverMenuFromModel(model)
	for i := range entries {
		entries[i].row = entries[i].newRow()
		entries[i].row.ConnectClicked(e.on(func(e *Editor) { e.listBtn.Popdown() }))
		menu.AddChild(entries[i].row, entries[i].action)
	}
	menu.ConnectMap(e.on(func(e *Editor) {
		e.syncMenu()
		in := e.active()
		for _, en := range entries {
			if en.on == nil {
				continue
			}
			checked := gtk.AccessibleTristateFalse
			if en.on(in) {
				checked = gtk.AccessibleTristateTrue
			}
			en.row.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateChecked}, []glib.Value{*glib.NewValue(int32(checked))})
		}
	}))
	// The user goes on writing.
	menu.ConnectClosed(e.on(func(e *Editor) {
		ws := e.self
		glibv2.IdleAdd(func() {
			if e := ws.Value(); e != nil {
				e.Focus()
			}
		})
	}))
	b.SetPopover(&menu.Popover)
	return b
}

// newRow is the entry as GTK shows those of its menus, with an icon.
func (en listEntry) newRow() *gtk.Button {
	role := "menu-item"
	if en.on != nil {
		role = "menu-item-checkbox"
	}
	// The role and the CSS name can only be given when it is created.
	row := gtk.NewBuilderFromString(fmt.Sprintf(`<interface><object class="GtkButton" id="b">
<property name="css-name">modelbutton</property><property name="accessible-role">%s</property></object></interface>`, role)).
		GetObject("b").Cast().(*gtk.Button)
	row.SetActionName(menuGroup + "." + en.action)
	box := gtk.NewBox(gtk.OrientationHorizontal, 10)
	box.Append(gtk.NewImageFromIconName(en.icon))
	name := gtk.NewLabel(en.label)
	name.SetXAlign(0)
	name.SetHExpand(true)
	box.Append(name)
	key, mods, _ := gtk.AcceleratorParse(en.accel)
	accel := gtk.NewLabel(gtk.AcceleratorGetLabel(key, mods))
	accel.AddCSSClass("dimmed")
	accel.SetMarginStart(12)
	box.Append(accel)
	row.SetChild(box)
	row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []glib.Value{*glib.NewValue(en.label)})
	return row
}
