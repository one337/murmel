// Package movebar is the bar below a list while one of its rows is being
// moved without dragging: it names what is moved and says which keys do it.
// The list has the keyboard focus meanwhile and handles the keys; Outside
// tells it when the user turned to something else.
package movebar

import (
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

// Bar is the bar. It is hidden until Show.
type Bar struct {
	root  *gtk.Box
	title *gtk.Label
}

// New builds the bar. hints are the parts of its hint; each stays on one
// line. cancel runs when its Cancel button is pressed.
func New(hints []string, cancel func()) *Bar {
	b := &Bar{}
	b.title = gtk.NewLabel("")
	b.title.AddCSSClass("heading")
	b.title.SetXAlign(0)
	b.title.SetWrap(true)
	hint := gtk.NewLabel(hintText(hints))
	hint.AddCSSClass("caption")
	hint.SetXAlign(0)
	hint.SetWrap(true)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.Append(b.title)
	text.Append(hint)
	btn := gtk.NewButtonWithLabel(i18n.Tr("Cancel"))
	btn.SetVAlign(gtk.AlignCenter)
	btn.ConnectClicked(cancel)
	b.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	b.root.AddCSSClass("move-bar")
	b.root.Append(text)
	b.root.Append(btn)
	b.root.SetVisible(false)
	return b
}

// hintText joins the parts of the hint; the spaces inside a part do not
// break, so a narrow bar wraps only between the parts.
func hintText(parts []string) string {
	kept := make([]string, len(parts))
	for i, p := range parts {
		kept[i] = strings.ReplaceAll(p, " ", "\u00a0")
	}
	return strings.Join(kept, " · ")
}

// Widget is the bar's widget.
func (b *Bar) Widget() *gtk.Box { return b.root }

// Title is what the bar names.
func (b *Bar) Title() string { return b.title.Text() }

// Show shows the bar with title.
func (b *Bar) Show(title string) {
	b.title.SetText(title)
	b.root.SetVisible(true)
}

// Hide hides the bar.
func (b *Bar) Hide() { b.root.SetVisible(false) }

// Outside calls gone when the user turns to something else in the window of
// w: with a click, or because the focus goes there. inside says which
// widgets belong to the move. The click goes on to what it was for. stop
// ends the watch; it must be called, also after gone.
func Outside(w gtk.Widgetter, inside func(gtk.Widgetter) bool, gone func()) (stop func()) {
	root := gtk.BaseWidget(w).Root()
	if root == nil {
		return func() {}
	}
	base := gtk.BaseWidget(root)
	click := gtk.NewGestureClick()
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(_ int, x, y float64) {
		if picked := base.Pick(x, y, gtk.PickDefault); picked == nil || !inside(picked) {
			glib.IdleAdd(gone)
		}
	})
	base.AddController(click)
	focus := coreglib.BaseObject(root).NotifyProperty("focus-widget", func() {
		if f := root.Focus(); f != nil && !inside(f) {
			gone()
		}
	})
	return func() {
		if click == nil {
			return
		}
		base.RemoveController(click)
		coreglib.BaseObject(root).HandlerDisconnect(focus)
		click = nil
	}
}
