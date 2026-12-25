package rendertest

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// Cursor reports whether v draws its text cursor: where it is, there is a
// dark line as high as the text. For the light style, while the cursor does
// not blink (gtk-cursor-blink); main loop only.
func Cursor(v *gtk.TextView) bool {
	at, _ := v.CursorLocations(nil)
	x, y := v.BufferToWindowCoords(gtk.TextWindowWidget, at.X(), at.Y())
	p, ok := Draw(v)
	if !ok || at.Height() == 0 {
		return false
	}
	for col := x - 1; col <= x+1; col++ {
		dark := 0
		for i := range at.Height() {
			if c, ok := p.AtWidget(col, y+i); ok && c[3] >= 200 && max(c[0], c[1], c[2]) < 90 {
				dark++
			}
		}
		if dark >= at.Height()-1 {
			return true
		}
	}
	return false
}
