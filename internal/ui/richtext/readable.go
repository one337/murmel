package richtext

import (
	"fmt"
	"math"
	"regexp"
	"strconv"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/weakref"
)

// Text in a colour someone chose has to be readable in the light and in the
// dark style. Its hue stays, its lightness moves away from the background
// until the contrast is enough. Only what is shown changes: the text itself
// keeps the colour it was sent with.

// minContrast is a little more than the 4.5:1 of the accessibility
// guidelines, for the rounding when GTK draws the background.
const minContrast = 4.55

// rgb is a colour in sRGB, each part from 0 to 1.
type rgb [3]float64

// Backdrop tells the colour that a text stands on. A widget cannot be asked
// for its background: style.css gives it to two invisible boxes, which must
// be somewhere inside that background.
type Backdrop struct {
	// Box has to be put next to the text.
	Box        *gtk.Box
	base, tint weakref.Ref[*gtk.Box]
}

// NewBackdrop returns a Backdrop without a place.
func NewBackdrop() *Backdrop {
	swatch := func(class string) *gtk.Box {
		b := gtk.NewBox(gtk.OrientationHorizontal, 0)
		b.AddCSSClass(class)
		b.SetVisible(false)
		return b
	}
	// Side by side: the tint may be mixed from the colour of the text
	// around, which a box inside the other would not have.
	box, base, tint := gtk.NewBox(gtk.OrientationHorizontal, 0), swatch("rich-base"), swatch("rich-tint")
	box.SetVisible(false)
	box.Append(base)
	box.Append(tint)
	return &Backdrop{Box: box, base: weakref.New(base), tint: weakref.New(tint)}
}

// color is the background, false once its boxes are gone.
func (b *Backdrop) color() (c rgb, ok bool) {
	base, ok := b.base.Get()
	if !ok {
		return c, false
	}
	tint, ok := b.tint.Get()
	if !ok {
		return c, false
	}
	below, above := base.Color(), tint.Color()
	a := float64(above.Alpha())
	for i, v := range [3][2]float32{{below.Red(), above.Red()}, {below.Green(), above.Green()}, {below.Blue(), above.Blue()}} {
		c[i] = float64(v[0])*(1-a) + float64(v[1])*a
	}
	return c, true
}

// Readable is the colour #rrggbb as text on the backdrop shows it.
func (b *Backdrop) Readable(color string) string {
	if on, ok := b.color(); ok {
		return readable(color, on)
	}
	return color
}

// WhileShown runs f now and then whenever the background may have another
// colour, as long as w is shown. f must not hold w.
func (b *Backdrop) WhileShown(w gtk.Widgetter, f func()) {
	var watches []coreglib.SignalHandle
	sm := adw.StyleManagerGetDefault()
	// A change of style is announced before the new style is computed.
	later := func() { glib.IdleAdd(f) }
	widget := gtk.BaseWidget(w)
	widget.ConnectMap(func() {
		f()
		for _, prop := range []string{"dark", "accent-color-rgba", "high-contrast"} {
			watches = append(watches, sm.NotifyProperty(prop, later))
		}
	})
	widget.ConnectUnmap(func() {
		for _, h := range watches {
			sm.HandlerDisconnect(h)
		}
		watches = nil
	})
}

// foreground matches a colour in markup, as span writes it.
var foreground = regexp.MustCompile(`foreground="(#[0-9a-f]{6})"`)

// colored reports whether text in markup has a colour of its own.
func colored(markup string) bool { return foreground.MatchString(markup) }

// recolor keeps the colours in markup, the text of l, readable on b.
func recolor(l *gtk.Label, markup string, b *Backdrop) {
	ref, last := weakref.New(l), ""
	b.WhileShown(l, func() {
		now := foreground.ReplaceAllStringFunc(markup, func(m string) string {
			return `foreground="` + b.Readable(foreground.FindStringSubmatch(m)[1]) + `"`
		})
		if now != last { // setting the text drops a selection in it
			last = now
			ref.Do(func(l *gtk.Label) { l.SetMarkup(now) })
		}
	})
}

// readable is color, or the nearest lightness of its hue that has enough
// contrast on the background on. Black, which has no hue, becomes white
// where it cannot stay.
func readable(color string, on rgb) string {
	c, ok := hexColor(color)
	if !ok || contrast(c, on) >= minContrast {
		return color
	}
	step, end := -0.01, "#000000"
	if contrast(rgb{1, 1, 1}, on) > contrast(rgb{}, on) {
		step, end = 0.01, "#ffffff"
	}
	if c == (rgb{}) {
		return end
	}
	l, a, b := oklab(c)
	for l += step; l > 0 && l < 1; l += step {
		// As much of the colour as there is at this lightness.
		out := fromOKLab(l, a, b)
		for part := 0.95; !inRange(out) && part > 0; part -= 0.05 {
			out = fromOKLab(l, a*part, b*part)
		}
		hex := out.hex()
		if shown, _ := hexColor(hex); contrast(shown, on) >= minContrast {
			return hex
		}
	}
	return end
}

func hexColor(s string) (c rgb, ok bool) {
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return c, false
	}
	return rgb{float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255}, true
}

func (c rgb) hex() string {
	var v [3]int
	for i, x := range c {
		v[i] = int(math.Round(min(max(x, 0), 1) * 255))
	}
	return fmt.Sprintf("#%02x%02x%02x", v[0], v[1], v[2])
}

func inRange(c rgb) bool {
	return min(c[0], c[1], c[2]) >= -0.001 && max(c[0], c[1], c[2]) <= 1.001
}

// linear and gamma turn a part of an sRGB colour into light and back.
func linear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func gamma(v float64) float64 {
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

// contrast is the ratio of the web's accessibility guidelines, 1 to 21.
func contrast(a, b rgb) float64 {
	light := func(c rgb) float64 {
		return 0.2126*linear(c[0]) + 0.7152*linear(c[1]) + 0.0722*linear(c[2]) + 0.05
	}
	x, y := light(a), light(b)
	return max(x, y) / min(x, y)
}

// oklab is the colour as lightness and two colour axes, in which a change
// of the lightness keeps the hue.
func oklab(c rgb) (l, a, b float64) {
	red, green, blue := linear(c[0]), linear(c[1]), linear(c[2])
	x := math.Cbrt(0.4122214708*red + 0.5363325363*green + 0.0514459929*blue)
	y := math.Cbrt(0.2119034982*red + 0.6806995451*green + 0.1073969566*blue)
	z := math.Cbrt(0.0883024619*red + 0.2817188376*green + 0.6299787005*blue)
	return 0.2104542553*x + 0.7936177850*y - 0.0040720468*z,
		1.9779984951*x - 2.4285922050*y + 0.4505937099*z,
		0.0259040371*x + 0.7827717662*y - 0.8086757660*z
}

func fromOKLab(l, a, b float64) rgb {
	cube := func(v float64) float64 { return v * v * v }
	x := cube(l + 0.3963377774*a + 0.2158037573*b)
	y := cube(l - 0.1055613458*a - 0.0638541728*b)
	z := cube(l - 0.0894841775*a - 1.2914855480*b)
	return rgb{
		gamma(4.0767416621*x - 3.3077115913*y + 0.2309699292*z),
		gamma(-1.2684380046*x + 2.6097574011*y - 0.3413193965*z),
		gamma(-0.0041960863*x - 0.7034186147*y + 1.7076147010*z),
	}
}
