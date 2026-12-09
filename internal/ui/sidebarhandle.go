package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/weakref"
)

const (
	// minDraggedSidebarWidth is the narrowest the sidebar can be dragged:
	// a short top-level channel name ("Lobby") still fits beside the
	// smallest avatar overview (one avatar in each group).
	minDraggedSidebarWidth = 210
	// sidebarKeyStep is how far an arrow key moves the sidebar's edge.
	sidebarKeyStep = 16
	// sidebarHandleWidth is the width of the strip over the separator
	// line that takes the pointer: as much on either side of the line.
	sidebarHandleWidth = 9
)

// sidebarHandleBox is the strip over the sidebar's edge. It is a box only to
// tell assistive technologies the sidebar width as the separator's value:
// GTK offers the value of widgets that are an accessible range.
type sidebarHandleBox struct {
	gtk.Box
	setValue func(float64) bool
}

var sidebarHandleType = coreglib.RegisterSubclass[*sidebarHandleBox](
	coreglib.WithGTypeName("MurmelSidebarHandle"),
	coreglib.WithClassInit(func(c *gtk.WidgetClass) {
		c.SetAccessibleRole(gtk.AccessibleRoleSeparator)
	}),
	// A box only passes the focus on to its children; the handle takes it
	// itself (as GTK's widgets without children do).
	coreglib.WithOverrides(func(b *sidebarHandleBox) gtk.WidgetOverrides {
		return gtk.WidgetOverrides{Focus: func(gtk.DirectionType) bool {
			if b.HasFocus() {
				return false
			}
			return b.GrabFocus()
		}}
	}),
	coreglib.WithOverrides(func(b *sidebarHandleBox) gtk.AccessibleRangeOverrides {
		return gtk.AccessibleRangeOverrides{SetCurrentValue: func(v float64) bool {
			return b.setValue != nil && b.setValue(v)
		}}
	}),
)

// sidebarHandle lets the sidebar's edge be dragged to set the sidebar's
// width; double-click returns to the width that follows the window. With
// the keyboard focus the arrow keys move the edge, Home and End take it to
// the narrowest and widest. The width is kept in the settings.
type sidebarHandle struct {
	box *sidebarHandleBox
	// The handle lies inside the sidebar and the split view: its
	// closures reach them only weakly (see internal/ui/weakref).
	split    weakref.Ref[*adw.NavigationSplitView]
	sidebar  weakref.Ref[*adw.NavigationPage]
	content  weakref.Ref[*adw.NavigationPage]
	settings settings.Settings
	drag     *gtk.GestureDrag
	click    *gtk.GestureClick
	keys     *gtk.EventControllerKey

	// start is the sidebar width when a drag began, from the handle's
	// place in the split view then; moved tells whether the pointer went
	// past the drag threshold, reset whether this press was a double-click.
	start, startX int
	moved, reset  bool
	// set is the width last given to the sidebar, 0 while it follows
	// the window.
	set int
	// shown is what assistive technologies were last told.
	shown [3]int
	// back is where F8 takes the focus back to from the handle, if
	// anything had the focus (hasBack).
	back    weakref.Ref[*gtk.Widget]
	hasBack bool
}

func newSidebarHandle(split *adw.NavigationSplitView, sidebar, content *adw.NavigationPage, st settings.Settings) *sidebarHandle {
	h := &sidebarHandle{split: weakref.New(split), sidebar: weakref.New(sidebar), content: weakref.New(content), settings: st}
	h.box = sidebarHandleType.New()
	h.box.SetOrientation(gtk.OrientationVertical)
	h.box.AddCSSClass("sidebar-handle")
	h.box.SetFocusable(true)
	h.box.SetFocusOnClick(false)
	h.box.SetCursorFromName("col-resize")
	h.box.SetSizeRequest(sidebarHandleWidth, -1)
	h.box.SetHAlign(gtk.AlignStart)
	h.box.SetVAlign(gtk.AlignFill)
	// Shown only with the keyboard focus (style.css).
	grip := gtk.NewBox(gtk.OrientationVertical, 0)
	grip.AddCSSClass("sidebar-grip")
	grip.SetHAlign(gtk.AlignCenter)
	grip.SetVAlign(gtk.AlignCenter)
	grip.SetVExpand(true)
	h.box.Append(grip)
	h.box.UpdateProperty([]gtk.AccessibleProperty{
		gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyOrientation,
	}, []coreglib.Value{
		// TRANSLATORS: Name of the draggable edge between the channel
		// list and the chat, for screen readers.
		*coreglib.NewValue(i18n.Tr("Sidebar width")),
		*coreglib.NewValue(int32(gtk.OrientationVertical)),
	})
	h.box.setValue = func(v float64) bool {
		h.setWidth(int(v))
		return true
	}

	h.drag = gtk.NewGestureDrag()
	h.drag.ConnectDragBegin(func(float64, float64) {
		h.start = h.width()
		h.startX = h.x()
		h.moved = false
	})
	h.drag.ConnectDragUpdate(func(dx, _ float64) {
		// Only a pointer moved sideways past the usual threshold drags: a
		// hand that shakes a little while clicking leaves the edge, and
		// with it the place of a double-click's second press, where it is.
		if h.reset || !h.moved && !h.box.DragCheckThreshold(0, 0, int(dx), 0) {
			return
		}
		h.moved = true
		h.apply(h.dragged(dx))
	})
	h.drag.ConnectDragEnd(func(dx, _ float64) {
		if h.moved {
			h.settings.SetSidebarWidth(h.dragged(dx))
		}
		h.reset = false
	})
	h.box.AddController(h.drag)

	h.click = gtk.NewGestureClick()
	h.click.ConnectPressed(func(n int, _, _ float64) {
		if n == 2 {
			h.reset = true
			h.settings.SetSidebarWidth(0)
			h.apply(0)
		}
	})
	h.box.AddController(h.click)

	h.keys = gtk.NewEventControllerKey()
	h.keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
		return h.key(keyval)
	})
	h.box.AddController(h.keys)
	// The window's width may have changed the limits since.
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(h.announce)
	h.box.AddController(focus)

	h.apply(st.SidebarWidth())
	return h
}

// dragged is the sidebar width for a drag by dx from where it began. The
// drag's offsets are relative to the handle, which moves with the edge:
// how far the handle has moved since then is added back.
func (h *sidebarHandle) dragged(dx float64) int {
	moved := int(dx) + h.x() - h.startX
	if h.box.Direction() == gtk.TextDirRTL {
		moved = -moved
	}
	return h.clamp(h.start + moved)
}

// place lays the handle over the separator line, the first pixel of the
// chat's pane (its last one right to left), as much on either side.
// Without the panes the overlay places it by its alignment (gotk4 needs a
// rectangle all the same).
func (h *sidebarHandle) place(gtk.Widgetter) (*gdk.Rectangle, bool) {
	r := gdk.NewRectangle(0, 0, 0, 0)
	content, ok := h.content.Get()
	overlay := h.box.Parent()
	if !ok || overlay == nil {
		return &r, false
	}
	var pane gtk.Widgetter = content
	if p := content.Parent(); p != nil {
		pane = p
	}
	b, ok := gtk.BaseWidget(pane).ComputeBounds(overlay)
	if !ok {
		return &r, false
	}
	line := int(b.X())
	if h.box.Direction() == gtk.TextDirRTL {
		line = int(b.X()+b.Width()) - 1
	}
	r = gdk.NewRectangle(line-sidebarHandleWidth/2, 0, sidebarHandleWidth, gtk.BaseWidget(overlay).Height())
	return &r, true
}

// x is where the handle lies in the split view.
func (h *sidebarHandle) x() int {
	split, ok := h.split.Get()
	if !ok {
		return 0
	}
	p, ok := h.box.ComputePoint(split, graphene.NewPointAlloc())
	if !ok {
		return 0
	}
	return int(p.X())
}

// apply gives the sidebar width w, or with 0 the width that follows the
// window. The split view keeps the chat at least as wide as it needs, so
// in a narrower window the sidebar gets less.
func (h *sidebarHandle) apply(w int) {
	h.set = max(w, 0)
	split, ok := h.split.Get()
	if !ok {
		return
	}
	if w <= 0 {
		split.SetMinSidebarWidth(minSidebarWidth)
		split.SetMaxSidebarWidth(maxSidebarWidth)
		split.SetSidebarWidthFraction(sidebarWidthFraction)
	} else {
		split.SetMinSidebarWidth(minDraggedSidebarWidth)
		split.SetMaxSidebarWidth(float64(w))
		split.SetSidebarWidthFraction(1)
	}
	h.announceLater()
}

// setWidth gives the sidebar width w within its limits and keeps it.
func (h *sidebarHandle) setWidth(w int) {
	w = h.clamp(w)
	h.apply(w)
	h.settings.SetSidebarWidth(w)
}

// width is the sidebar's width: the one last given to it as far as the
// window has room for it (the layout may not have caught up yet), else the
// one it has.
func (h *sidebarHandle) width() int {
	if h.set > 0 {
		return h.clamp(h.set)
	}
	return h.current()
}

// current is the width the sidebar has now.
func (h *sidebarHandle) current() int {
	if sidebar, ok := h.sidebar.Get(); ok {
		return sidebar.Width()
	}
	return 0
}

// limits are the narrowest and widest the sidebar can be in the window as
// it is: the chat keeps the width it needs.
func (h *sidebarHandle) limits() (lo, hi int) {
	split, ok1 := h.split.Get()
	sidebar, ok2 := h.sidebar.Get()
	content, ok3 := h.content.Get()
	if !ok1 || !ok2 || !ok3 {
		return minDraggedSidebarWidth, minDraggedSidebarWidth
	}
	lo = max(minDraggedSidebarWidth, paneMin(sidebar))
	hi = max(lo, split.Width()-paneMin(content))
	return lo, hi
}

// paneMin is the width the split view's pane around page needs (with its
// border), or the page's while it is in no pane.
func paneMin(page *adw.NavigationPage) int {
	var w gtk.Widgetter = page
	if p := page.Parent(); p != nil {
		w = p
	}
	m, _, _, _ := gtk.BaseWidget(w).Measure(gtk.OrientationHorizontal, -1)
	return m
}

func (h *sidebarHandle) clamp(w int) int {
	lo, hi := h.limits()
	return min(max(w, lo), hi)
}

// toggleFocus moves the keyboard focus to the handle (F8, as for the
// handle of a GtkPaned) and from the handle back to where it was. Nothing
// happens while the handle is hidden (narrow window).
func (h *sidebarHandle) toggleFocus(win *gtk.Window) {
	if !h.box.Mapped() {
		return
	}
	if h.box.HasFocus() {
		if !h.hasBack {
			return
		}
		if w, ok := h.back.Get(); ok && w.Mapped() {
			w.GrabFocus()
		}
		return
	}
	f := win.Focus()
	h.hasBack = f != nil
	if h.hasBack {
		h.back = weakref.New(gtk.BaseWidget(f))
	}
	h.box.GrabFocus()
}

// key moves the edge with the arrow keys, to the narrowest with Home and
// to the widest with End.
func (h *sidebarHandle) key(keyval uint) bool {
	lo, hi := h.limits()
	step := 0
	switch keyval {
	case gdk.KEY_Right, gdk.KEY_KP_Right:
		step = sidebarKeyStep
	case gdk.KEY_Left, gdk.KEY_KP_Left:
		step = -sidebarKeyStep
	case gdk.KEY_Home, gdk.KEY_KP_Home:
		h.setWidth(lo)
		return true
	case gdk.KEY_End, gdk.KEY_KP_End:
		h.setWidth(hi)
		return true
	default:
		return false
	}
	if h.box.Direction() == gtk.TextDirRTL {
		step = -step
	}
	h.setWidth(h.width() + step)
	return true
}

// announceLater tells assistive technologies the sidebar width once the
// layout has given it: tick callbacks run before a frame's layout, so the
// second one sees the width the first frame laid out.
func (h *sidebarHandle) announceLater() {
	first := true
	h.box.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if first {
			first = false
			return true
		}
		h.announce()
		return false
	})
}

// announce tells assistive technologies the sidebar width and its limits
// when they changed.
func (h *sidebarHandle) announce() {
	lo, hi := h.limits()
	now := [3]int{lo, hi, h.current()}
	if now == h.shown {
		return
	}
	h.shown = now
	h.box.UpdateProperty([]gtk.AccessibleProperty{
		gtk.AccessiblePropertyValueMin, gtk.AccessiblePropertyValueMax, gtk.AccessiblePropertyValueNow,
	}, []coreglib.Value{
		*coreglib.NewValue(float64(lo)), *coreglib.NewValue(float64(hi)), *coreglib.NewValue(float64(now[2])),
	})
}
