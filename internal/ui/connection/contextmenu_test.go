package connection

import (
	"reflect"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// openContextMenu opens the menu of r with a right click, a long press or
// a key, and returns it (nil: none came). Main loop only.
func openContextMenu(r *savedRow, how string) *gtk.PopoverMenu {
	key := func(keyval uint, state gdk.ModifierType) {
		emitOnController(r.row, func(c gtk.EventControllerer) bool {
			k, ok := c.(*gtk.EventControllerKey)
			return ok && gsignaltest.EmitKeyPressed(k, keyval, 0, uint(state))
		})
	}
	switch how {
	case "right click":
		emitOnController(r.row, func(c gtk.EventControllerer) bool {
			g, ok := c.(*gtk.GestureClick)
			if ok = ok && g.Button() == gdk.BUTTON_SECONDARY; ok {
				g.Emit("pressed", 1, 10.0, 10.0)
			}
			return ok
		})
	case "long press":
		emitOnController(r.row, func(c gtk.EventControllerer) bool {
			g, ok := c.(*gtk.GestureLongPress)
			if ok {
				g.Emit("pressed", 10.0, 10.0)
			}
			return ok
		})
	case "Menu key":
		key(gdk.KEY_Menu, 0)
	case "Shift+F10":
		key(gdk.KEY_F10, gdk.ShiftMask)
	case "F10":
		key(gdk.KEY_F10, 0)
	}
	return shownMenu(r)
}

// shownMenu is the menu open on r (nil: none). Main loop only.
func shownMenu(r *savedRow) *gtk.PopoverMenu {
	for c := r.row.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if pm, ok := c.(*gtk.PopoverMenu); ok && pm.IsVisible() {
			return pm
		}
	}
	return nil
}

// A saved connection's menu also opens with a right click, a long press,
// the Menu key and Shift+F10, with the entries of its More button, and
// they do the same.
func TestGTKSavedContextMenu(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		how, action string
		done        func(x *managerFixture, connecting bool) bool
	}{
		{"right click", "saved.edit", func(x *managerFixture, _ bool) bool {
			return x.shows() == formPageTag && x.formShown().title == "Bee"
		}},
		{"long press", "saved.down", func(x *managerFixture, _ bool) bool {
			return slices.Equal(x.servers(), []settings.ServerEntry{editA, editC, editB})
		}},
		{"right click", "saved.up", func(x *managerFixture, _ bool) bool {
			return slices.Equal(x.servers(), []settings.ServerEntry{editB, editA, editC})
		}},
		{"Menu key", "saved.forget", func(x *managerFixture, _ bool) bool {
			return slices.Equal(x.servers(), []settings.ServerEntry{editA, editC})
		}},
		{"Shift+F10", "row.connect", func(_ *managerFixture, connecting bool) bool { return connecting }},
	} {
		t.Run(tt.how+" "+tt.action, func(t *testing.T) {
			catchWarnings(t, "still has children left")
			x := openManager(t)
			started := make(chan struct{}, 8)
			bus.SubscribeCtx(t.Context(), x.c.appBus, func(bus.ConnectionStarting) { started <- struct{}{} })
			onMain(func() {
				r := x.s.rowFor(accountOf(editB))
				if openContextMenu(r, "F10") != nil {
					t.Error("F10 alone opens the menu")
				}
				pm := openContextMenu(r, tt.how)
				if pm == nil {
					t.Error("no menu")
					return
				}
				if got, want := entryLabels(pm), menuLabels(r); len(got) != 3 || !reflect.DeepEqual(got, want) {
					t.Errorf("menu %q, More offers %q", got, want)
				}
				if !pm.ActivateAction(tt.action, nil) {
					t.Errorf("the menu does not know %s", tt.action)
				}
			})
			connecting := false
			eventually(t, "the entry to work", func() bool {
				select {
				case <-started:
					connecting = true
				default:
				}
				return tt.done(x, connecting)
			})
		})
	}
}

// The menu greys moving the first row up and the last one down.
func TestGTKSavedContextMenuGreysTheEnds(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	onMain(func() {
		for i, want := range [][2]bool{{false, true}, {true, true}, {true, false}} {
			pm := openContextMenu(x.s.rows[i], "right click")
			if pm == nil {
				t.Errorf("row %d: no menu", i)
				continue
			}
			up, down := labelOf(pm, "Move Up"), labelOf(pm, "Move Down")
			if up == nil || down == nil {
				t.Errorf("row %d: no entries to move it", i)
				continue
			}
			if got := [2]bool{up.IsSensitive(), down.IsSensitive()}; got != want {
				t.Errorf("row %d: up and down can be chosen: %v, want %v", i, got, want)
			}
			pm.Popdown()
		}
	})
}

// Rows are freed after their menu was used, and with it open.
func TestGTKSavedContextMenuIsFreed(t *testing.T) {
	needGTK(t)
	catchWarnings(t, "still has children left")
	x := openManager(t)
	var w leakWatch
	onMain(func() {
		for _, r := range x.s.rows {
			w.rows.add(r.row)
			watchStruct(&w, r)
		}
		openContextMenu(x.s.rows[1], "right click").Popdown()
		openContextMenu(x.s.rows[0], "Menu key").ActivateAction("saved.forget", nil)
		openContextMenu(x.s.rows[1], "Shift+F10")
		x.dialog.ForceClose()
	})
	w.dialogs.add(x.dialog)
	*x = managerFixture{}
	w.check(t, "saved connections with their menus")
}

// A long press on the handle opens no menu: it is there to drag the row.
// A right click on it does, and a long press beside it too.
func TestGTKSavedHandleHasNoLongPressMenu(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	press := func(right bool, at func(row *savedRow) gtk.Widgetter) (opened bool) {
		waitUntil(t, "the row laid out", func() (ok bool) {
			onMain(func() { w := gtk.BaseWidget(at(x.s.rows[1])); ok = w.Mapped() && w.Width() > 0 })
			return ok
		})
		onMain(func() {
			r := x.s.rows[1]
			w := gtk.BaseWidget(at(r))
			p, ok := w.ComputePoint(r.row, graphene.NewPointAlloc().Init(float32(w.Width())/2, float32(w.Height())/2))
			if !ok {
				t.Error("the place in the row is not known")
				return
			}
			emitOnController(r.row, func(c gtk.EventControllerer) bool {
				if g, ok := c.(*gtk.GestureClick); ok && right && g.Button() == gdk.BUTTON_SECONDARY {
					g.Emit("pressed", 1, float64(p.X()), float64(p.Y()))
					return true
				}
				if g, ok := c.(*gtk.GestureLongPress); ok && !right {
					g.Emit("pressed", float64(p.X()), float64(p.Y()))
					return true
				}
				return false
			})
			if pm := shownMenu(r); pm != nil {
				opened = true
				pm.Popdown()
			}
		})
		return opened
	}
	handle := func(r *savedRow) gtk.Widgetter { return findImage(r.row, "list-drag-handle-symbolic") }
	name := func(r *savedRow) gtk.Widgetter { return labelOf(r.row, "Bee") }
	if press(false, handle) {
		t.Error("a long press on the handle opens the menu")
	}
	if !press(true, handle) {
		t.Error("a right click on the handle opens no menu")
	}
	if !press(false, name) {
		t.Error("a long press on the name opens no menu")
	}
}
