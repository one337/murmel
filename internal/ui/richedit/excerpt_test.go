package richedit

import (
	"slices"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/ui/richtext"
)

// An excerpt comes out as it went in, with the white space at its edges and
// with empty lines.
func TestExcerptKeepsItsEdges(t *testing.T) {
	red := Format{Color: "#ff0000", Bold: true}
	for _, lines := range [][]Line{
		{{Runs: []Run{{Text: " a  b\t"}}}},
		{{}, {Runs: []Run{{Text: "a"}}}, {}, {}},
		{{Kind: ItemLine}, {Kind: ItemLine, Item: Item{Depth: 1, Mark: "lower-alpha"}, Runs: []Run{{Text: "x "}, {Text: "y", Format: red}}}},
		{{Kind: HeadingLine, Level: 3, Runs: []Run{{Text: "h", Link: "https://example.org/"}}}, {Kind: FixedLine, Raw: "<hr/>"}},
	} {
		got := readExcerpt(packExcerpt(lines))
		if !slices.EqualFunc(got, lines, func(a, b Line) bool { return HTML([]Line{a}) == HTML([]Line{b}) && textOf(a) == textOf(b) }) {
			t.Errorf("%q came out as %+v, want %+v", packExcerpt(lines), got, lines)
		}
	}
}

// Whoever puts an excerpt on the clipboard, it is read like a message.
func TestExcerptIsReadLikeAMessage(t *testing.T) {
	got := HTML(readExcerpt(`<p onclick="x()">a<script>evil()</script> <a href="javascript:x()">b</a> <a href="https://example.org/">c</a><font color="nonsense">d</font>`))
	if want := `<p>a b <a href="https://example.org/">c</a>d</p>`; got != want {
		t.Errorf("read as %s, want %s", got, want)
	}
	for src, want := range map[string]bool{"data:image/png;base64,AA": true, "https://example.org/a.png": true, "file:///etc/passwd": false, "": false} {
		l, ok := takenImage(Line{Kind: ImageLine, Attrs: []Attr{{"src", src}, {"onerror", "x()"}, {"width", "3"}}})
		if ok != want || len(l.Attrs) != 2 {
			t.Errorf("image from %q taken: %v with %v, want %v", src, ok, l.Attrs, want)
		}
	}
}

// A selection in a shown message is found in its HTML, with the formatting
// and the level of its lines; other programs get inner items indented.
func TestExcerptsOfAMessage(t *testing.T) {
	const doc = `<h2>Head</h2>one <b>two</b> three<br/><br/>four<ol><li>a a<ul><li><i>b</i></li><li>c</li></ul></li><li>d</li></ol>` +
		`<table><tr><td>k</td><td>l <u>m</u><br/>n</td></tr></table>end`
	all := richtext.Letters("Head one two three four a a b c d k l m n end")
	for _, c := range []struct {
		before, text, rich, plain string
	}{
		{"", "Head", "<h2>Head</h2>", "Head"},
		{"H", "ea", "<p>ea</p>", "ea"},
		{"Head", "one two three", "<p>one <b>two</b> three</p>", "one two three"},
		{"Headone", " two ", "<p> <b>two</b> </p>", " two "},
		{"Headone", "two three\n\nfo", "<p><b>two</b> three</p><p><br/></p><p>fo</p>", "two three\n\nfo"},
		{"Head", "one two three\n", "<p>one <b>two</b> three</p><p><br/></p>", "one two three\n"},
		{"Headonetwothreefour", "a a", "<ol><li>a a</li></ol>", "a a"},
		{"Headonetwothreefoura", "a", "<p>a</p>", "a"},
		{"Headonetwothreefoura", "a\nb\nc\nd", "<ol><li>a<ul><li><i>b</i></li><li>c</li></ul></li><li>d</li></ol>", "a\n  ◦ b\n  ◦ c\n2. d"},
		{"Headonetwothreefouraab", "c\nd", "<ul><ul><li>c</li></ul></ul><ol><li>d</li></ol>", "  ◦ c\n2. d"},
		{"Headonetwothreefouraabcdk", "m\nn", "<p><u>m</u></p><p>n</p>", ""},
		{"Headonetwothreefouraabcdkl", "m\nn", "<p><u>m</u></p><p>n</p>", "m\nn"},
		{"Headonetwothreefouraabcdklmn", "nd", "", ""},
		{"Head", "other", "", ""},
		{"Head", " ", "", ""},
	} {
		if !strings.HasPrefix(all, c.before) {
			t.Fatalf("%q is not the start of the message", c.before)
		}
		rich, plain := Excerpts(doc)(len([]rune(c.before)), c.text)
		if c.rich != "" && c.plain == "" {
			// Not what is there.
			if rich != "" {
				t.Errorf("%q after %q: %s", c.text, c.before, rich)
			}
			continue
		}
		if got := HTML(readExcerpt(rich)); got != c.rich || plain != c.plain {
			t.Errorf("%q after %q: %s and %q, want %s and %q", c.text, c.before, got, plain, c.rich, c.plain)
		}
	}
}

// The text before and after an image is found.
func TestExcerptsAroundAnImage(t *testing.T) {
	const doc = `one<img src="data:image/png;base64,` + "AAAA\nBBBB" + `" alt="x"/><b>two</b> three`
	if rich, _ := Excerpts(doc)(3, "two three"); HTML(readExcerpt(rich)) != "<p><b>two</b> three</p>" {
		t.Errorf("behind the image: %s", rich)
	}
	if rich, _ := Excerpts(doc)(0, "one"); HTML(readExcerpt(rich)) != "<p>one</p>" {
		t.Errorf("before the image: %s", rich)
	}
}

func para(text string) Line {
	l := Line{}
	if text != "" {
		l.Runs = []Run{{Text: text}}
	}
	return l
}

func itemAt(text string, depth int) Line {
	l := para(text)
	l.Kind, l.Depth = ItemLine, depth
	return l
}

func headingOf(text string) Line {
	l := para(text)
	l.Kind = HeadingLine
	return l
}

// The first line joins the text before, the last the text after; what stands
// between keeps its kind.
func TestFitLinesIntoAPlace(t *testing.T) {
	rule := Line{Kind: FixedLine, Raw: "<hr/>"}
	numbered := itemAt("", 1)
	numbered.Mark, numbered.Restart, numbered.Number = "decimal", true, 4
	for _, c := range []struct {
		name string
		in   []Line
		at   gap
		want string // P, H, R or I with the depth
	}{
		{"word", []Line{para("x")}, gap{kind: headingOf(""), before: true, after: true}, "H"},
		{"heading on an empty line", []Line{headingOf("x")}, gap{}, "H"},
		{"heading before text", []Line{headingOf("x")}, gap{after: true}, "P"},
		{"items into text", []Line{itemAt("x", 0), itemAt("y", 1)}, gap{before: true, after: true}, "P I1"},
		{"items on an empty line", []Line{itemAt("x", 0), itemAt("y", 1)}, gap{}, "I0 I1"},
		{"whole lines before text", []Line{itemAt("x", 0), {}}, gap{after: true}, "I0 P"},
		{"whole lines before an item", []Line{para("x"), {}}, gap{kind: itemAt("", 1), after: true}, "I1 I1"},
		{"items into an inner list", []Line{itemAt("x", 0), itemAt("y", 1), itemAt("z", 0)}, gap{kind: itemAt("", 2), before: true}, "I2 I3 I2"},
		{"inner items into a list", []Line{itemAt("x", 2), itemAt("y", 1)}, gap{kind: itemAt("", 0), before: true}, "I0 I0"},
		{"paragraphs into a list", []Line{para("x"), para("y")}, gap{kind: itemAt("", 1), before: true}, "I1 I1"},
		{"line in a heading", []Line{para("x"), {}}, gap{kind: headingOf(""), before: true, after: true}, "H P"},
		{"line before a heading", []Line{para("x"), {}}, gap{kind: headingOf(""), after: true}, "P H"},
		{"rule into text", []Line{rule}, gap{before: true, after: true}, "P R P"},
		{"rule on an empty line", []Line{rule}, gap{}, "R"},
		{"rule into an item", []Line{rule}, gap{kind: itemAt("", 1), before: true, after: true}, "I1 R I1"},
		{"text behind a rule", []Line{para("x")}, gap{whole: true, before: true}, "P P"},
		{"text before a rule", []Line{para("x")}, gap{whole: true, after: true}, "P P"},
		{"nothing", nil, gap{after: true}, ""},
	} {
		var got []string
		for _, l := range c.at.fit(c.in) {
			got = append(got, map[Kind]string{ParaLine: "P", HeadingLine: "H", FixedLine: "R", ItemLine: "I" + string(rune('0'+l.Depth))}[l.Kind])
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: %s, want %s", c.name, s, c.want)
		}
	}
	out := gap{kind: numbered, before: true, after: true}.fit([]Line{para("x"), para("y"), {}})
	if !out[0].Restart || out[1].Restart || out[2].Restart || out[1].Mark != "decimal" || out[2].Mark != "decimal" {
		t.Errorf("a list begins anew inside: %+v", out)
	}
}
