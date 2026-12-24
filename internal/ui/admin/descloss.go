package admin

import (
	"fmt"
	"strings"

	gioglib "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/imagerefusal"
	"github.com/one337/murmel/internal/ui/richedit"
)

// newLossRow is the warning above the editor that names the formatting of
// the description html that a paragraph loses when it is edited; hidden when
// there is none.
func newLossRow(html string) *imagerefusal.Row {
	// TRANSLATORS: Heading of a warning above the editor of a channel
	// description that has formatting Murmel's editor does not know.
	r := imagerefusal.New(i18n.Tr("Not everything is kept when you edit"), nil)
	if lost := richedit.Losses(html); len(lost) > 0 {
		names := make([]string, len(lost))
		for i, l := range lost {
			names[i] = lossName(l)
		}
		// TRANSLATORS: %s is one or more kinds of formatting, for example
		// "underlining, colors or tables".
		r.Show(fmt.Sprintf(i18n.Tr("If you change a paragraph with %s, it loses them. The text stays."), joinNames(names)))
	}
	return r
}

// joinNames lists names as in a sentence: "a", "a or b", "a, b or c".
func joinNames(names []string) string {
	last := len(names) - 1
	if last == 0 {
		return names[0]
	}
	// TRANSLATORS: The end of a list: %[1]s is one or more names separated
	// by commas, %[2]s the last name.
	return fmt.Sprintf(i18n.Tr("%[1]s or %[2]s"), strings.Join(names[:last], ", "), names[last])
}

// lossName names a kind of formatting inside the sentence of the warning.
func lossName(l richedit.Loss) string {
	switch l {
	case richedit.LostUnderline:
		// TRANSLATORS: This and the following messages are kinds of
		// formatting for "If you change a paragraph with %s, it loses them."
		return i18n.Tr("underlines")
	case richedit.LostStrikethrough:
		return i18n.Tr("struck-through words")
	case richedit.LostEmphasis:
		// TRANSLATORS: Bold and italic text, as a kind of formatting.
		return i18n.Tr("bold or italic words")
	case richedit.LostColors:
		return i18n.Tr("colors")
	case richedit.LostSizes:
		return i18n.Tr("text sizes")
	case richedit.LostFonts:
		return i18n.Tr("fonts")
	case richedit.LostAlignment:
		return i18n.Tr("alignments")
	case richedit.LostIndents:
		return i18n.Tr("indents")
	case richedit.LostScripts:
		return i18n.Tr("super- and subscripts")
	case richedit.LostNumbering:
		return i18n.Tr("numbers")
	case richedit.LostNestedLists:
		return i18n.Tr("nested lists")
	case richedit.LostTables:
		return i18n.Tr("tables")
	case richedit.LostSeparators:
		return i18n.Tr("separator lines")
	default:
		return i18n.Tr("some links")
	}
}

// announceLosses has screen readers say the warning once, when the page
// with the editor comes on the screen. With the focus in the text they read
// it anyway, as the text's description.
func (e *descEditor) announceLosses() {
	if e.losses.Text() == "" {
		return
	}
	said := false
	e.root.ConnectMap(e.on(func(e *descEditor) {
		if said {
			return
		}
		said = true
		ws := e.self
		gioglib.IdleAdd(func() {
			if e := ws.Value(); e != nil && gtk.BaseWidget(e.root).Mapped() && !e.ed.View().HasFocus() {
				// From the window: GTK drops what a widget says that no
				// screen reader has come across yet.
				imagerefusal.Announce(e.root.Root(), e.losses.Text())
			}
		})
	}))
}
