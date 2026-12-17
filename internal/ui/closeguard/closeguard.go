// Package closeguard lets a dialog with input that is not saved yet ask
// before it closes, also when the window closes or the app quits with the
// dialog open: the window settles such dialogs first and goes on only once
// they are closed.
//
// Everything here runs on the main loop.
package closeguard

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// Guard is what a dialog tells the window about its input.
type Guard struct {
	// Unsaved reports whether closing now would lose input.
	Unsaved func() bool
	// Ask asks the user what to do with the input and calls done with
	// true once the dialog has closed (discarded or saved), with false
	// when it stays open (cancelled, or saving failed).
	Ask func(done func(closed bool))
}

// guards are the guards of the open dialogs, by the dialog's native
// pointer; a guard goes when its dialog closes. The guards hold their
// dialogs only weakly (see Set).
var guards = map[uintptr]Guard{}

// Set guards d until it closes. g's functions must not hold d (or the
// widgets in it) strongly: the map would keep them alive.
func Set(d *adw.Dialog, g Guard) {
	key := coreglib.BaseObject(d).Native()
	guards[key] = g
	d.ConnectClosed(func() { delete(guards, key) })
}

// Unsaved reports whether d has a guard with input that is not saved.
func Unsaved(d *adw.Dialog) bool {
	g, ok := guards[coreglib.BaseObject(d).Native()]
	return ok && g.Unsaved()
}

// Settle closes d, asking first when it has unsaved input; done learns
// whether d closed.
func Settle(d *adw.Dialog, done func(closed bool)) {
	if g, ok := guards[coreglib.BaseObject(d).Native()]; ok && g.Unsaved() {
		g.Ask(done)
		return
	}
	d.ForceClose()
	done(true)
}
