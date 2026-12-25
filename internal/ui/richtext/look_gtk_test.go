package richtext

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/pango"
)

// Text is drawn between 80 % and 150 % of the usual size, whatever was sent,
// and GTK takes every formatting the parser writes.
func TestGTKTextSizes(t *testing.T) {
	needGTK(t)
	onMain(func() {
		width := func(html string) int {
			_, labels, _ := BuildText(Parse(html), Options{})
			if len(labels) != 1 {
				t.Errorf("%s: %d paragraphs", html, len(labels))
				return 0
			}
			w, _ := labels[0].Layout().Size()
			if got := labels[0].Text(); got != strings.Repeat("Murmel", 20) {
				t.Errorf("%s shows %q", html, got)
			}
			return w / pango.SCALE
		}
		text := strings.Repeat("Murmel", 20)
		usual := width("<i></i>" + text)
		for _, tt := range []struct {
			html    string
			percent int
		}{{`<span style="font-size:48pt">`, 150}, {`<span style="font-size:1pt">`, 80}, {`<span style="font-size:12pt">`, 120}, {strings.Repeat("<big>", 100), 150}, {strings.Repeat("<small>", 100), 80}} {
			if got := width(tt.html+text) * 100 / usual; got < tt.percent-8 || got > tt.percent+8 { // letters are fitted to whole pixels
				t.Errorf("%.40s: shown at %d %%, want %d", tt.html, got, tt.percent)
			}
		}
		for _, html := range []string{
			`<span style="color:red;font-weight:bold;font-style:italic;text-decoration:underline line-through;font-family:monospace;vertical-align:sub;font-size:18pt">`,
			`<sup><font size="7" color="blue" face="Courier">`, `<h1><code>`,
		} {
			width(html + text)
			_, labels, _ := BuildText(Parse(html+text), Options{})
			if labels[0].Label() == text {
				t.Errorf("%s: GTK refused the formatting", html)
			}
		}
	})
}
