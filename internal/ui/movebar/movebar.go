// Package movebar is the bar below a list while one of its rows is being
// moved without dragging: it names what is moved and says which keys do it.
// The list has the keyboard focus meanwhile and handles the keys; Outside
// tells it when the user turned to something else.
package movebar

import (
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

// Bar is the bar. It is hidden until Show.
type Bar struct {
	root     *gtk.Box
	title    *gtk.Label
	cancel   *gtk.Button
	up, down *gtk.Button // nil without AddButtons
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
	b.cancel = gtk.NewButtonWithLabel(i18n.Tr("Cancel"))
	b.cancel.SetVAlign(gtk.AlignCenter)
	b.cancel.ConnectClicked(cancel)
	b.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	b.root.AddCSSClass("move-bar")
	b.root.Append(text)
	b.root.Append(b.cancel)
	b.root.SetVisible(false)
	return b
}

// Buttons are the bar's buttons besides Cancel, for the pointer and touch.
type Buttons struct {
	UpName, DownName string // tooltips and names of the arrows
	Up, Down, Done   func()
}

// AddButtons gives the bar arrows and a Done button. They go below the
// text, on two lines where one is too narrow. A click on an arrow leaves
// the keyboard focus where it is.
func (b *Bar) AddButtons(buttons Buttons) {
	arrow := func(icon, name string, clicked func()) *gtk.Button {
		btn := gtk.NewButtonFromIconName(icon)
		btn.SetTooltipText(name)
		btn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(name)})
		btn.SetFocusOnClick(false)
		btn.ConnectClicked(clicked)
		return btn
	}
	b.up = arrow("go-up-symbolic", buttons.UpName, buttons.Up)
	b.down = arrow("go-down-symbolic", buttons.DownName, buttons.Down)
	arrows := gtk.NewBox(gtk.OrientationHorizontal, 6)
	arrows.Append(b.up)
	arrows.Append(b.down)

	// TRANSLATORS: Button: keep the place something was moved to.
	done := gtk.NewButtonWithLabel(i18n.Tr("Done"))
	done.AddCSSClass("suggested-action")
	done.ConnectClicked(buttons.Done)
	b.root.Remove(b.cancel)
	ends := gtk.NewBox(gtk.OrientationHorizontal, 6)
	ends.Append(b.cancel)
	ends.Append(done)

	wrap := adw.NewWrapBox()
	wrap.SetChildSpacing(6)
	wrap.SetLineSpacing(6)
	wrap.SetAlign(1)
	wrap.Append(arrows)
	wrap.Append(ends)
	b.root.SetOrientation(gtk.OrientationVertical)
	b.root.Append(wrap)
}

// SetEnds turns off the arrow up at the first place and the arrow down at
// the last one. If that arrow has the keyboard focus, leave runs before, to
// take the focus elsewhere.
func (b *Bar) SetEnds(first, last bool, leave func()) {
	if first && b.up.HasFocus() || last && b.down.HasFocus() {
		leave()
	}
	b.up.SetSensitive(!first)
	b.down.SetSensitive(!last)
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
