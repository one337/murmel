package richedit

import (
	"slices"
	"strings"
	"testing"
)

// Lists are read with their markers, numbers and levels, and written so that
// they are read the same again.
func TestLists(t *testing.T) {
	for _, c := range []struct{ html, markers, saved string }{ // saved "": as html
		{"<ol><li>a</li><li>b</li></ol>", "1. 2.", ""},
		{`<ol type="a"><li>a</li></ol><ol type="I"><li>b</li><li>c</li></ol>`, "a. I. II.", ""},
		{`<ol type="A" start="3"><li>a</li><li>b</li></ol>`, "C. D.", ""},
		{`<ol start="0"><li>a</li><li>b</li></ol>`, "0. 1.", ""},
		{"<ol><li>a</li></ol><ol><li>b</li></ol>", "1. 1.", ""},
		{"<ol><li>a</li></ol><p>x</p><ol><li>b</li></ol>", "1.  1.", ""},
		{`<ol><li>a</li></ol><p>x</p><ol start="2"><li>b</li><li>c</li></ol>`, "1.  2. 3.", ""},
		{`<ol><li>a</li><li value="7">b</li><li>c</li></ol>`, "1. 7. 8.", `<ol><li>a</li></ol><ol start="7"><li>b</li><li>c</li></ol>`},
		{"<ul><li>a<ol><li>b</li><li>c</li></ol></li><li>d<ol><li>e</li></ol></li></ul>", "• 1. 2. • 1.", ""},
		{"<ol><li>a<ul><li>b<ul><li>c</li></ul></li></ul></li><li>d</li></ol>", "1. ◦ ▪ 2.", ""},
		{`<ul type="square"><li>a</li></ul><ul><li>b</li></ul>`, "▪ •", ""},
		{`<ul style="list-style-type:none"><li>a</li></ul>`, "", ""},
		// Clients built on Qt put an inner list beside the item, or after the
		// list with its level.
		{"<ul><li>a</li><ul><li>b</li></ul></ul>", "• ◦", "<ul><li>a<ul><li>b</li></ul></li></ul>"},
		{`<ul style="-qt-list-indent: 1;"><li>a</li></ul><ol style="-qt-list-indent: 2;"><li>b</li></ol>`, "• 1.", "<ul><li>a<ol><li>b</li></ol></li></ul>"},
		{`<ol style="-qt-list-indent: 2;"><li>a</li></ol>`, "1.", "<ol><ol><li>a</li></ol></ol>"},
		// Browsers often have paragraphs in items.
		{"<ol><li><p>a</p></li><li><p>b</p></li></ol>", "1. 2.", "<ol><li>a</li><li>b</li></ol>"},
		{"<ol><li><p>a</p><p>x</p></li><li>b</li></ol>", "1.  2.", `<ol><li>a</li></ol><p>x</p><ol start="2"><li>b</li></ol>`},
		{"<li>a</li>", "•", "<ul><li>a</li></ul>"},
	} {
		lines := Parse(c.html)
		if got := strings.TrimSpace(strings.Join(Markers(lines), " ")); got != c.markers {
			t.Errorf("%s: markers %q, want %q", c.html, got, c.markers)
		}
		want := c.saved
		if want == "" {
			want = c.html
		}
		saved := HTML(lines)
		if saved != want {
			t.Errorf("%s: saved as %s, want %s", c.html, saved, want)
		}
		again := Parse(saved)
		if got := HTML(again); got != saved || !slices.Equal(Markers(again), Markers(lines)) {
			t.Errorf("%s: read again it is %s", saved, got)
		}
		for i, l := range again {
			if l.Item != lines[i].Item {
				t.Errorf("%s: line %d is %+v, before %+v", saved, i, l.Item, lines[i].Item)
			}
		}
	}
}

// However deep a list claims to be, saving it stays small.
func TestListDepthIsBounded(t *testing.T) {
	lines := Parse(`<ul style="-qt-list-indent: 100;"><li>a</li></ul>`)
	if got := lines[0].Depth; got != maxItemDepth {
		t.Errorf("depth %d", got)
	}
}
