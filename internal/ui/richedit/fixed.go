package richedit

import (
	"fmt"
	"math"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/imagerefusal"
	"github.com/one337/murmel/internal/ui/richtext"
)

// fixedRows is how many rows of a table the editor shows.
const fixedRows = 5

// newFixed shows a table or a separator line in the text. Like an image it
// is one character there: it can be selected and deleted, not changed.
func newFixed(l Line) stand {
	// The role can only be given when the box is created.
	b := gtk.NewBuilderFromString(`<interface><object class="GtkBox" id="b">
<property name="accessible-role">img</property></object></interface>`)
	box := b.GetObject("b").Cast().(*gtk.Box)
	box.SetOrientation(gtk.OrientationVertical)
	box.SetSpacing(4)
	box.SetTooltipText(i18n.Tr("Stays unchanged when you save. Delete or Backspace removes it."))

	t, name, content := describeFixed(l)
	if t == nil {
		line := gtk.NewSeparator(gtk.OrientationHorizontal)
		line.SetMarginTop(8)
		line.SetMarginBottom(8)
		box.Append(line)
		announceAs(box, name, content)
		return stand{box, math.MaxInt32, -1}
	}
	grid, more := richtext.ShortTable(t, fixedRows)
	box.Append(grid)
	// TRANSLATORS: Below a table in the channel description editor. "kept"
	// means: saved unchanged.
	note := i18n.Tr("Table · kept")
	if more > 0 {
		// TRANSLATORS: Below a table in the channel description editor that
		// has more rows than shown there. "kept" means: saved unchanged.
		note = fmt.Sprintf(i18n.TrN("Table · kept · %d more row", "Table · kept · %d more rows", more), more)
	}
	caption := gtk.NewLabel(note)
	caption.SetXAlign(0)
	caption.SetWrap(true)
	caption.SetWrapMode(pango.WrapWordChar)
	caption.AddCSSClass("caption")
	caption.AddCSSClass("dimmed")
	box.Append(caption)
	announceAs(box, name, content)
	_, natural, _, _ := box.Measure(gtk.OrientationHorizontal, -1)
	return stand{box, natural, -1}
}

// describeFixed is the table in l, nil for a separator line, and the name
// and content of either for screen readers.
func describeFixed(l Line) (t *richtext.Table, name, content string) {
	if strings.HasPrefix(strings.ToLower(l.Raw), "<table") {
		t = tableOf(l.Raw)
	}
	if t == nil {
		// TRANSLATORS: A horizontal line in a text, for screen readers.
		return nil, i18n.Tr("Separator line"), ""
	}
	return t, t.Size(), t.Text()
}

// sayFixed has screen readers say the table or separator line the cursor
// came to: in the text it is one character without words, and they would
// say nothing.
func (e *Editor) sayFixed() {
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	it.SetLineOffset(0)
	var at uintptr
	anchor := it.ChildAnchor()
	if anchor != nil {
		at = key(anchor)
	}
	if at == e.saidFixed {
		return
	}
	e.saidFixed = 0
	l, ok := e.images[at]
	if !ok || l.Kind != FixedLine || !e.view.IsFocus() {
		return
	}
	e.saidFixed = at
	_, name, content := describeFixed(l)
	if content != "" {
		name += "\n" + content
	}
	imagerefusal.Announce(e.view, name)
}

// announceAs sets what screen readers say for w.
func announceAs(w *gtk.Box, name, text string) {
	w.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(name), *coreglib.NewValue(text)})
}
