package rendertest

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Contrast is the ratio, 1 to 21, of the web's accessibility guidelines
// between the background and the text in the area at x, y of p, w wide and h
// high: the colours of most pixels. The text has to be large, so that enough
// pixels lie wholly in its strokes. 0: there is no text.
func (p Pixels) Contrast(x, y, w, h int) (ratio float64, text, background [4]byte) {
	count := map[[4]byte]int{}
	for i := range w * h {
		if c, ok := p.At(x+i%w, y+i/w); ok {
			count[c]++
		}
	}
	most := func() (best [4]byte) {
		for c, n := range count {
			if n > count[best] {
				best = c
			}
		}
		return best
	}
	background = most()
	delete(count, background)
	text = most()
	if count[text] < 20 {
		return 0, text, background
	}
	a, b := light(text), light(background)
	return max(a, b) / min(a, b), text, background
}

func light(c [4]byte) float64 {
	sum := 0.05
	for i, part := range [3]float64{0.2126, 0.7152, 0.0722} {
		v := float64(c[i]) / 255
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		sum += part * v
	}
	return sum
}

// TextLine is where line k of the text in v is in w.
func TextLine(v *gtk.TextView, k int, w gtk.Widgetter) (x, y, width, height int) {
	it, _ := v.Buffer().IterAtLine(k)
	r := v.IterLocation(it)
	x, y = v.BufferToWindowCoords(gtk.TextWindowWidget, r.X(), r.Y())
	b, _ := v.ComputeBounds(w)
	return x + int(b.X()), y + int(b.Y()), v.Width() - x, r.Height()
}
