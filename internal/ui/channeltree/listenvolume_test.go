package channeltree

import (
	"slices"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// openOwnListenerMenu opens the menu of one's own row in Games (listener
// tree) and returns it.
func openOwnListenerMenu(t *testing.T, tree *Tree) *gtk.PopoverMenu {
	t.Helper()
	own := listenerRowID(1, 2)
	focusRow(t, tree, own)
	onMain(func() { tree.menuForFocused() })
	// The row may still hold an earlier, closed menu: take the open one.
	var pop *gtk.PopoverMenu
	waitFor(t, "the menu to open", func() bool {
		if tree.menu != nil && tree.menu.row == own {
			pop = tree.menu.popover
		}
		return pop != nil
	})
	return pop
}

// entrySensitive reports whether the menu entry labelled label is shown and
// not greyed out.
func entrySensitive(t *testing.T, pop *gtk.PopoverMenu, label string) bool {
	t.Helper()
	var found *gtk.Label
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if l, ok := coreglib.BaseObject(w).Cast().(*gtk.Label); ok && l.Text() == label && found == nil {
			found = l
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(pop)
	if found == nil {
		t.Errorf("no menu entry %q", label)
		return false
	}
	return found.IsSensitive()
}

// The menu of one's own listener row has the volume slider built like the
// user menu's (5–200 %, the same slider, a reset entry), then "Stop
// Listening". Moving the slider and the reset entry ask for the volume of
// that channel.
func TestGTKListenerMenuSetsTheVolume(t *testing.T) {
	needGTK(t)
	tree, b, _ := listenerTree(t)
	volumes := record[bus.ListeningVolumeRequested](t, b)
	pop := openOwnListenerMenu(t, tree)
	onMain(func() {
		scale, ok := find[*gtk.Scale](pop)
		if !ok {
			t.Error("no volume slider in one's own listener menu")
			return
		}
		if a := scale.Adjustment(); a.Lower() != 5 || a.Upper() != 200 || scale.Value() != 100 {
			t.Errorf("slider %v..%v at %v, want 5..200 at 100", a.Lower(), a.Upper(), scale.Value())
		}
		box := gtk.BaseWidget(scale).Parent()
		if title, ok := find[*gtk.Label](box); !ok || title.Text() != "Listening Volume" || !gtk.BaseWidget(box).HasCSSClass("local-volume") {
			t.Errorf("the slider's title or style differs from the user menu's: %v", title)
		}
		if entrySensitive(t, pop, "Reset Volume") {
			t.Error("reset is not greyed out at 100 %")
		}
		scale.SetValue(50)
		if !entrySensitive(t, pop, "Reset Volume") {
			t.Error("reset is greyed out at 50 %")
		}
		if !pop.ActivateAction("ctx.listen-volume-reset", nil) {
			t.Error("the menu has no reset entry")
		}
	})
	got := volumes(2)
	want := []bus.ListeningVolumeRequested{
		{ChannelRef: bus.ChannelRef{ChannelID: 2}, Volume: 0.5}, {ChannelRef: bus.ChannelRef{ChannelID: 2}, Volume: 1},
	}
	if !slices.Equal(got, want) {
		t.Errorf("the menu asked for %+v, want %+v", got, want)
	}
	onMain(func() {
		model := gio.BaseMenuModel(pop.MenuModel())
		if n := model.NItems(); n != 2 {
			t.Errorf("the menu has %d sections, want the volume and Stop Listening", n)
			return
		}
		vol := gio.BaseMenuModel(model.ItemLink(0, "section"))
		if vol.NItems() != 2 || vol.ItemAttributeValue(1, "action", nil).String() != "ctx.listen-volume-reset" {
			t.Error("the volume section is not the slider with its reset entry")
		}
		if stop := gio.BaseMenuModel(model.ItemLink(1, "section")); stop.ItemAttributeValue(0, "action", nil).String() != "ctx.stop-listening" {
			t.Error("the second section is not Stop Listening")
		}
		pop.Popdown()
	})
}

// One's own listener row shows a listening volume other than 100 % with the
// wrench on the ear (the ear without its outer wave), in its tooltip and in
// its description; the menu opens at it, also when it lies below the
// slider's range. Other listeners' rows show only the ear. Back at 100 %
// the wrench goes, the ear is whole again and the row no longer tells the
// volume.
func TestGTKListenerRowShowsTheVolume(t *testing.T) {
	needGTK(t)
	tree, b, _ := listenerTree(t)
	me := func() *listenerRowWidgets { return tree.listenerRows[listenerKey{1, 2}] }
	bob := func() *listenerRowWidgets { return tree.listenerRows[listenerKey{2, 1}] }

	b.Emit(bus.ListeningVolumesChanged{Volumes: map[uint32]float64{2: 0.5, 1: 0.5}})
	waitFor(t, "the volume to show", func() bool { return me().ear.emblem.Visible() })
	waitFor(t, "the ear to be laid out", func() bool { return gtk.BaseWidget(me().ear.emblem).Width() > 0 })
	onMain(func() {
		r := me()
		if got := listenerIcons(r); !slices.Equal(got, []string{"murmel-listen-adjusted-symbolic", "murmel-wrench-symbolic"}) {
			t.Errorf("own row shows %v, want the ear with the wrench", got)
		}
		checkUnit(t, r.ear, r.root)
		want := "You are listening in on this channel, volume 50%"
		if r.tip.text != want || r.text.desc != want {
			t.Errorf("tooltip %q, description %q, want %q", r.tip.text, r.text.desc, want)
		}
		if got := listenerIcons(bob()); !slices.Equal(got, []string{"listen-symbolic"}) {
			t.Errorf("bob's row shows %v, want only the ear", got)
		}
		if want := "bob is listening in on this channel"; bob().tip.text != want {
			t.Errorf("bob's tooltip %q, want %q", bob().tip.text, want)
		}
	})
	pop := openOwnListenerMenu(t, tree)
	onMain(func() {
		scale, _ := find[*gtk.Scale](pop)
		if scale.Value() != 50 {
			t.Errorf("the menu opens at %v, want 50", scale.Value())
		}
		pop.Popdown()
	})
	waitFor(t, "the menu to close", func() bool { return tree.menu == nil })

	b.Emit(bus.ListeningVolumesChanged{Volumes: map[uint32]float64{2: 0.03}})
	waitFor(t, "the new volume", func() bool { return tree.listenVolumes[2] == 0.03 })
	pop = openOwnListenerMenu(t, tree)
	onMain(func() {
		scale, _ := find[*gtk.Scale](pop)
		if s := valueText(t, scale); scale.Value() != 5 || s != "3%" {
			t.Errorf("a volume of 3 %% opens the slider at %v showing %q, want 5 and 3 %%", scale.Value(), s)
		}
		pop.Popdown()
	})
	waitFor(t, "the menu to close", func() bool { return tree.menu == nil })

	b.Emit(bus.ListeningVolumesChanged{})
	waitFor(t, "the volume to go", func() bool { return !me().ear.emblem.Visible() })
	// The row has the focus: its description stays until the focus
	// leaves, the change is told (announced) instead.
	onMain(func() {
		if got := listenerIcons(me()); !slices.Equal(got, []string{"listen-symbolic"}) {
			t.Errorf("own row at 100 %% shows %v, want only the ear", got)
		}
		if want := "You are listening in on this channel"; me().tip.text != want {
			t.Errorf("tooltip at 100 %% %q, want %q", me().tip.text, want)
		}
		if told := describe(me().text.told, 0); told != "You are listening in on this channel" {
			t.Errorf("the row tells %q, want it without the volume", told)
		}
	})
}
