package channeltree

import (
	"fmt"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// maxVolumePercent is the right end of the volume sliders.
const maxVolumePercent = 200

// addVolumeControl appends a volume slider to section of a menu, followed
// by the entry that sets it back to 100 % (greyed out while it is at
// 100 %). id names the slider's custom item and, with "-reset", the entry's
// action in group (shown in the menu as "ctx.<id>-reset"). The slider goes
// from minPercent to 200 % in steps of 5 with a mark at 100 %; volume is
// the current factor (1 = 100 %). A volume outside that range puts the
// slider at its nearest end and is shown as it is until the slider moves.
// set gets each new factor. The returned widget is the slider, for the
// popover's AddChild under id.
func addVolumeControl(section *gio.Menu, group *gio.SimpleActionGroup, id, title string, minPercent, volume float64, set func(float64)) gtk.Widgetter {
	item := gio.NewMenuItem("", "")
	item.SetAttributeValue("custom", glib.NewVariantString(id))
	section.AppendItem(item)
	reset := gio.NewSimpleAction(id+"-reset", nil)
	group.AddAction(reset)
	// TRANSLATORS: Menu entry below a volume slider: sets it back to 100 %.
	section.Append(i18n.Tr("Reset Volume"), "ctx."+id+"-reset")

	box, scale := volumeSlider(title, minPercent, volume, func(v float64, atDefault bool) {
		reset.SetEnabled(!atDefault)
		set(v)
	})
	reset.SetEnabled(!isDefaultVolume(volume))
	self := weakref.New(scale)
	reset.ConnectActivate(func(*glib.Variant) {
		self.Do(func(scale *gtk.Scale) { scale.SetValue(100) })
	})
	return box
}

// isDefaultVolume reports whether factor shows as 100 %.
func isDefaultVolume(factor float64) bool { return percent(factor) == 100 }

// volumeSlider is a titled volume slider (minPercent..200 %, step 5, mark
// at 100 %, value on the right). volume is the current factor; one outside
// the range is shown as it is until the slider moves. set gets each new
// factor and whether it shows as 100 %.
func volumeSlider(title string, minPercent, volume float64, set func(v float64, atDefault bool)) (*gtk.Box, *gtk.Scale) {
	box := gtk.NewBox(gtk.OrientationVertical, 2)
	box.AddCSSClass("local-volume")
	label := gtk.NewLabel(title)
	label.SetXAlign(0)
	label.AddCSSClass("caption-heading")
	scale := gtk.NewScaleWithRange(gtk.OrientationHorizontal, minPercent, maxVolumePercent, 5)
	scale.SetValue(volume * 100)
	// outside: the volume lies outside the slider's range and the slider
	// has not moved; it is shown as it is.
	outside := volume*100 > maxVolumePercent || volume*100 < minPercent
	shown := func(v float64) float64 {
		if outside {
			return volume * 100
		}
		return v
	}
	scale.AddMark(100, gtk.PosBottom, "")
	scale.SetDrawValue(true)
	scale.SetValuePos(gtk.PosRight)
	scale.SetFormatValueFunc(func(_ *gtk.Scale, v float64) string { return volumeText(shown(v)) })
	scale.SetSizeRequest(200, -1)
	self := weakref.New(scale)
	scale.ConnectValueChanged(func() {
		self.Do(func(scale *gtk.Scale) {
			outside = false
			v := scale.Value()
			scale.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyValueText},
				[]coreglib.Value{*coreglib.NewValue(volumeText(v))})
			set(v/100, isDefaultVolume(v/100))
		})
	})
	// Up and Down go to the menu entry above or below, as everywhere else
	// in the menu; Left and Right (Page Up/Down, Home, End) set the value.
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		handled := false
		self.Do(func(scale *gtk.Scale) { handled = sliderKey(scale, keyval, state) })
		return handled
	})
	scale.AddController(keys)
	// Screen readers name the slider by its title and read its value as it
	// is shown.
	scale.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyValueText},
		[]coreglib.Value{*coreglib.NewValue(label.Text()), *coreglib.NewValue(volumeText(shown(scale.Value())))})
	box.Append(label)
	box.Append(scale)
	return box, scale
}

// volumeText is a slider value (percent) as it is shown and read out.
func volumeText(v float64) string {
	// TRANSLATORS: a volume in percent, shown next to a volume slider and
	// read out by screen readers; %d is the number.
	return fmt.Sprintf(i18n.Tr("%d%%"), int(v+0.5))
}

// sliderKey moves the focus from the volume slider to the menu entry
// above or below it on Up or Down.
func sliderKey(scale *gtk.Scale, keyval uint, state gdk.ModifierType) bool {
	if state&(gdk.ShiftMask|gdk.ControlMask|gdk.AltMask|gdk.SuperMask) != 0 {
		return false
	}
	var dir gtk.DirectionType
	switch keyval {
	case gdk.KEY_Up, gdk.KEY_KP_Up:
		dir = gtk.DirUp
	case gdk.KEY_Down, gdk.KEY_KP_Down:
		dir = gtk.DirDown
	default:
		return false
	}
	if p := scale.Ancestor(gtk.GTypePopover); p != nil {
		gtk.BaseWidget(p).ChildFocus(dir)
	}
	return true
}
