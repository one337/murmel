package richedit

import (
	"slices"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/richtext"
)

// The elements the editor writes and the styles the official client writes
// for the same formatting are the same to the editor, and look the same in
// messages and descriptions.
func TestElementsAndStylesReadTheSame(t *testing.T) {
	looks := func(s string) string {
		t.Helper()
		blocks := richtext.Parse(s)
		if len(blocks) != 1 {
			t.Fatalf("%s: %d blocks", s, len(blocks))
		}
		attrs, text, _, err := pango.ParseMarkup(blocks[0].Markup, 0)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		all := strings.Split(strings.ToLower(attrs.String()), "\n")
		slices.Sort(all)
		return text + ": " + strings.Join(all, ", ")
	}
	for _, tt := range []struct{ element, style string }{
		{`<b>x</b>`, `<span style=" font-weight:600;">x</span>`},
		{`<i>x</i>`, `<span style=" font-style:italic;">x</span>`},
		{`<u>x</u>`, `<span style=" text-decoration: underline;">x</span>`},
		{`<s>x</s>`, `<span style=" text-decoration: line-through;">x</span>`},
		{`<u><s>x</s></u>`, `<span style=" text-decoration: underline line-through;">x</span>`},
		{`<code>x</code>`, `<span style=" font-family:'monospace';">x</span>`},
		{`<sub>x</sub>`, `<span style=" vertical-align:sub;">x</span>`},
		{`<sup>x</sup>`, `<span style=" vertical-align:super;">x</span>`},
	} {
		element, style := `<p>a `+tt.element+` b</p>`, `<p style=" margin-top:12px;">a `+tt.style+` b</p>`
		if got, want := HTML(Parse(style)), HTML(Parse(element)); got != want || want != element {
			t.Errorf("the editor reads %s as %s, and %s as %s", style, got, element, want)
		}
		got, want := looks(style), looks(element)
		if got != want {
			t.Errorf("%s looks like\n%s\nand %s like\n%s", style, got, element, want)
		}
		if want == looks(`<p>a x b</p>`) {
			t.Errorf("%s shows no formatting", element)
		}
	}
}
