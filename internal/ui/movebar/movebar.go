// Package movebar is the bar below a list while one of its rows is being
// moved without dragging: it names what is moved, says which keys do it, and
// has buttons for the same. The list usually has the keyboard focus meanwhile
// and handles the keys; Outside tells it when the user turned to something
// else.
package movebar

import (
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Bar is the bar. It is hidden until Show.
type Bar struct {
	root     *gtk.Box
	title    *gtk.Label
	up, down *gtk.Button
	done     *gtk.Button
}

// Buttons are what the bar's buttons do; they are there for the pointer and
// touch, but the Tab key reaches them too.
type Buttons struct {
	UpName, DownName       string // tooltips and names of the arrows
	Up, Down, Cancel, Done func()
}

// New builds the bar. hints are the parts of its hint; each stays on one
// line. The buttons go below the text, on two lines where one is too
// narrow. A click on an arrow leaves the keyboard focus where it is.
func New(hints []string, buttons Buttons) *Bar {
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

	word := func(label string, clicked func()) *gtk.Button {
		btn := gtk.NewButtonWithLabel(label)
		btn.SetCanShrink(true) // large text does not widen a narrow list
		btn.ConnectClicked(clicked)
		return btn
	}
	cancel := word(i18n.Tr("Cancel"), buttons.Cancel)
	// TRANSLATORS: Button: keep the place something was moved to, or move a
	// user to the channel picked.
	b.done = word(i18n.Tr("Done"), buttons.Done)
	b.done.AddCSSClass("suggested-action")
	ends := gtk.NewBox(gtk.OrientationHorizontal, 6)
	ends.Append(cancel)
	ends.Append(b.done)

	wrap := adw.NewWrapBox()
	wrap.SetChildSpacing(6)
	wrap.SetLineSpacing(6)
	wrap.SetAlign(1)
	wrap.Append(arrows)
	wrap.Append(ends)

	b.root = gtk.NewBox(gtk.OrientationVertical, 8)
	b.root.AddCSSClass("move-bar")
	b.root.Append(text)
	b.root.Append(wrap)
	b.root.SetVisible(false)
	return b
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

// SetDone turns the Done button on or off; leave as for SetEnds.
func (b *Bar) SetDone(on bool, leave func()) {
	if !on && b.done.HasFocus() {
		leave()
	}
	b.done.SetSensitive(on)
}

// HasFocus reports whether one of the bar's buttons has the keyboard focus.
func (b *Bar) HasFocus() bool {
	root := b.root.Root()
	if root == nil {
		return false
	}
	f := root.Focus()
	return f != nil && gtk.BaseWidget(f).IsAncestor(b.root)
}

// Tab handles the Tab key while something is moved: it goes round between
// the row, which row gives the focus to, and the buttons, and does not leave
// the move. false: keyval with mods is not the Tab key.
func (b *Bar) Tab(keyval uint, mods gdk.ModifierType, row func()) bool {
	dir := gtk.DirTabForward
	switch keyval {
	case gdk.KEY_Tab, gdk.KEY_KP_Tab:
		if mods&gdk.ShiftMask != 0 {
			dir = gtk.DirTabBackward
		}
	case gdk.KEY_ISO_Left_Tab:
		dir = gtk.DirTabBackward
	default:
		return false
	}
	if mods&^gdk.ShiftMask != 0 {
		return false
	}
	if !b.root.ChildFocus(dir) {
		row()
	}
	return true
}

// Reveal scrolls scroll so that row is in view, once the rows have their new
// places; row is asked for then (nil: nothing to show any more). It does not
// scroll smoothly as GTK does: a next step meanwhile would be reckoned from
// where the list is just then, and the row be lost from view.
func Reveal(scroll *gtk.ScrolledWindow, row func() gtk.Widgetter) {
	frames, ref := 0, weakref.New(scroll)
	scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if frames++; frames < 2 { // the first comes before the layout
			return true
		}
		ref.Do(func(scroll *gtk.ScrolledWindow) {
			w := row()
			if w == nil {
				return
			}
			if at, ok := gtk.BaseWidget(w).ComputeBounds(scroll); ok {
				adj := scroll.VAdjustment()
				top := adj.Value() + float64(at.Y())
				adj.SetValue(max(min(adj.Value(), top), top+float64(at.Height())-adj.PageSize()))
			}
		})
		return false
	})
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
