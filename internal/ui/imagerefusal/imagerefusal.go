// Package imagerefusal is the row that tells why an image was not attached
// to a message, inserted into a description or taken as an avatar, and what
// to do about it. It stays until the user closes it or its owner hides it.
// Other warnings on a page look the same.
package imagerefusal

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Row is the row; hidden until Show.
type Row struct {
	root  *gtk.Box
	title *gtk.Label
	text  *gtk.Label
}

// New returns a hidden row with the given heading ("Image not attached").
// closed runs when the user presses its close button, after the row is
// hidden; without closed the row has no close button.
func New(heading string, closed func()) *Row {
	r := &Row{root: gtk.NewBox(gtk.OrientationHorizontal, 10), title: label(heading), text: label("")}
	r.title.AddCSSClass("heading")
	texts := gtk.NewBox(gtk.OrientationVertical, 2)
	texts.SetHExpand(true)
	texts.SetVAlign(gtk.AlignCenter)
	texts.Append(r.title)
	texts.Append(r.text)

	// Not for screen readers: the heading says it. The role can only be given
	// when the picture is created, hence the builder.
	icon := gtk.NewBuilderFromString(`<interface><object class="GtkImage" id="icon">
<property name="accessible-role">presentation</property></object></interface>`).GetObject("icon").Cast().(*gtk.Image)
	icon.SetFromIconName("dialog-warning-symbolic")
	icon.SetVAlign(gtk.AlignCenter)

	r.root.AddCSSClass("image-refusal")
	r.root.Append(icon)
	r.root.Append(texts)
	if closed != nil {
		dismiss := gtk.NewButtonFromIconName("window-close-symbolic")
		dismiss.AddCSSClass("flat")
		dismiss.SetVAlign(gtk.AlignCenter)
		dismiss.SetTooltipText(i18n.Tr("Close"))
		root := weakref.New(r.root)
		dismiss.ConnectClicked(func() {
			root.Do(func(b *gtk.Box) { b.SetVisible(false) })
			closed()
		})
		r.root.Append(dismiss)
	} else {
		texts.SetMarginEnd(10)
	}
	r.root.SetVisible(false)
	return r
}

func label(s string) *gtk.Label {
	l := gtk.NewLabel(s)
	l.SetXAlign(0)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	return l
}

// Widget is the row's widget.
func (r *Row) Widget() *gtk.Box { return r.root }

// Show shows the row with why the image was refused.
func (r *Row) Show(why string) {
	r.text.SetText(why)
	r.root.SetVisible(true)
}

// Announce asks screen readers to say text, from w. Without an
// accessibility bus GTK falls back to a context that cannot announce and
// crashes when asked to (GTK 4.24), so it is only asked where a screen
// reader can listen.
func Announce(w gtk.Widgetter, text string) {
	base := gtk.BaseWidget(w)
	ctx := base.AtContext()
	if ctx == nil || coreglib.BaseObject(ctx).Type().Name() == "GtkTestATContext" {
		return
	}
	base.Announce(text, gtk.AccessibleAnnouncementPriorityMedium)
}

// Hide hides the row.
func (r *Row) Hide() { r.root.SetVisible(false) }

// Text is what the row says, for screen readers: its heading and why, on
// two lines; "" while it is hidden.
func (r *Row) Text() string {
	if !r.root.Visible() {
		return ""
	}
	return r.title.Text() + "\n" + r.text.Text()
}
