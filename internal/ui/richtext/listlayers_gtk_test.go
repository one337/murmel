package richtext

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/rendertest"
)

// drawnApart compares the pixels of both texts of a list, drawn one without
// the other: how far (px) a word of the text for selecting is at most from
// the one that is seen, across and down, and which.
func drawnApart(t *testing.T, list *listText, root *gtk.Widget, drawn [2]rendertest.Pixels) (across, down int, where string) {
	t.Helper()
	var ink [2]func(x, y int) int
	for i, p := range drawn {
		ink[i] = func(x, y int) int {
			c, _ := p.AtWidget(x, y)
			return int(c[3]) * (765 - int(c[0]) - int(c[1]) - int(c[2])) / 765
		}
	}
	words, line := 0, 0
	for _, it := range list.items {
		at, ok := it.label.ComputeBounds(root)
		if !ok {
			t.Error("no place")
			return
		}
		_, oy := it.label.LayoutOffsets()
		text := it.label.Text()
		start, _ := list.view.Buffer().IterAtLine(line)
		base := start.Offset() + utf8.RuneCountInString(it.marker) + 1
		line += 1 + strings.Count(text, "\n")
		pos := 0
		for _, word := range strings.Fields(text) {
			from := pos + strings.Index(text[pos:], word)
			pos = from + len(word)
			a := it.label.Layout().IndexToPos(from)
			last := []rune(word)
			b := it.label.Layout().IndexToPos(pos - len(string(last[len(last)-1:])))
			if a.Y() != b.Y() && (a.Y()+a.Height() <= b.Y() || b.Y()+b.Height() <= a.Y()) {
				continue // wraps inside
			}
			x0, x1 := int(at.X())+min(a.X(), b.X())/pango.SCALE, int(at.X())+max(a.X()+a.Width(), b.X()+b.Width())/pango.SCALE
			y0, y1 := int(at.Y())+oy+min(a.Y(), b.Y())/pango.SCALE, int(at.Y())+oy+max(a.Y()+a.Height(), b.Y()+b.Height())/pango.SCALE
			view := list.view.IterLocation(list.view.Buffer().IterAtOffset(base + utf8.RuneCountInString(text[:from])))
			if d := float64(view.Y()) - float64(at.Y()) - float64(oy) - float64(a.Y())/pango.SCALE; max(d, -d) > 1 {
				where += fmt.Sprintf(" %q is %.1f px down;", word, d)
				down = max(down, 2)
			}
			total := 0
			for y := y0; y <= y1; y++ {
				for x := x0; x <= x1; x++ {
					total += ink[0](x, y)
				}
			}
			if total == 0 {
				t.Errorf("%q is not drawn", word)
				continue
			}
			best, bx, by := -1, 0, 0
			for dy := -7; dy <= 7; dy++ {
				for dx := -5; dx <= 5; dx++ {
					sum := 0
					for y := y0; y <= y1; y++ {
						for x := x0; x <= x1; x++ {
							d := ink[0](x, y) - ink[1](x+dx, y+dy)
							sum += max(d, -d)
						}
					}
					// Between two pixels both fit; the nearer one counts.
					if max(dx, -dx) > 1 || max(dy, -dy) > 1 {
						sum += sum / 10
					}
					if best < 0 || sum < best {
						best, bx, by = sum, dx, dy
					}
				}
			}
			words++
			if best > total*85/100 {
				t.Errorf("%q: no such word behind (%d of %d)", word, best, total)
			}
			if max(bx, -bx) > across || max(by, -by) > down {
				where += fmt.Sprintf(" %q %d,%d", word, bx, by)
			}
			across, down = max(across, bx, -bx), max(down, by, -by)
		}
	}
	return across, down, fmt.Sprintf("%d words;%s", words, where)
}

// The text for selecting is behind the one that is seen, to the pixel but
// for rounding: in every format, width, font and text size.
func TestGTKListLayers(t *testing.T) {
	needGTK(t)
	long := strings.Repeat("Some words that wrap in a narrow window. ", 4)
	texts := []struct{ name, html string }{
		{"wrapped", `<ul><li>` + long + `</li><li>short</li></ul>`},
		{"nested", `<ol><li>one<ul><li>` + long + `<ol><li>deep ` + long + `</li></ol></li></ul></li><li>two</li></ol>`},
		{"two digits", `<ol start="98"><li>` + long + `</li><li>b</li><li>` + long + `</li></ol>`},
		{"bold", `<ul><li>plain <b>` + long + `</b> plain</li></ul>`},
		{"80 %", `<ul><li><span style="font-size:1pt">` + long + `</span></li><li>a <span style="font-size:1pt">small</span> word, ` + long + `</li></ul>`},
		{"150 %", `<ul><li><span style="font-size:48pt">` + long + `</span></li><li>a <span style="font-size:48pt">large</span> word, ` + long + `</li></ul>`},
		{"emoji", `<ul><li>😀 a 👩‍👩‍👧 b 🇩🇪 c ❤️ ` + long + `</li><li>👍🏽</li></ul>`},
		{"links", `<ul><li><a href="https://example.org/a">` + long + `</a></li><li>a <a href="https://example.org/b">link</a> here</li></ul>`},
		{"many", `<ol>` + strings.Repeat(`<li><span style="font-size:1pt">small</span></li><li>😀</li><li>usual</li><li><span style="font-size:48pt">large</span></li>`, 6) + `</ol>`},
	}
	set := gtk.SettingsGetDefault()
	var font string
	var dpi int
	var css *gtk.CSSProvider
	onMain(func() {
		font, _ = set.ObjectProperty("gtk-font-name").(string)
		dpi, _ = set.ObjectProperty("gtk-xft-dpi").(int)
		css = gtk.NewCSSProvider()
		gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), css, gtk.STYLE_PROVIDER_PRIORITY_USER)
	})
	t.Cleanup(func() {
		onMain(func() {
			set.SetObjectProperty("gtk-font-name", font)
			set.SetObjectProperty("gtk-xft-dpi", dpi)
			gtk.StyleContextRemoveProviderForDisplay(gdk.DisplayGetDefault(), css)
		})
	})
	for _, f := range []struct {
		name, font string
		scale      float64
	}{{"usual", font, 1}, {"DejaVu Serif", "DejaVu Serif 11", 1}, {"150 % text", font, 1.5}, {"200 % text", "Sans 14", 2}} {
		onMain(func() {
			set.SetObjectProperty("gtk-font-name", f.font)
			set.SetObjectProperty("gtk-xft-dpi", int(96*1024*f.scale))
		})
		for _, c := range texts {
			if f.scale == 2 && c.name != "80 %" {
				continue // small text beside its marker is the hard case
			}
			for _, width := range []int{360, 1000} {
				win, list := shownList(t, c.html, width, Options{Selectable: true})
				waitFor(t, "the width", func() bool { return win.Width() == width })
				onMain(func() { list.place() })
				waitFor(t, "the places", func() bool { return list.placed })
				var root *gtk.Widget
				onMain(func() {
					root = gtk.BaseWidget(list.rows.Parent())
					list.rows.SetName("front")
					list.view.SetName("behind")
				})
				var drawn [2]rendertest.Pixels
				for i, sheet := range []string{"#behind { opacity: 0; }", "#front { opacity: 0; } #behind text { color: black; }"} {
					frames := 0
					onMain(func() {
						css.LoadFromString("label, label link { color: black; text-decoration: none; }" + sheet)
						root.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
							frames++
							root.QueueDraw()
							return frames < 4
						})
					})
					waitFor(t, "the style", func() bool { return frames >= 4 })
					waitFor(t, "a drawing", func() (ok bool) {
						drawn[i], ok = rendertest.Draw(root)
						return ok
					})
				}
				onMain(func() {
					across, down, where := drawnApart(t, list, root, drawn)
					if across > 1 || down > 1 {
						t.Errorf("%s, %s, %d px: up to %d px across and %d px down; %s", f.name, c.name, width, across, down, where)
					}
					css.LoadFromString("")
					win.Close()
				})
			}
		}
	}
}
