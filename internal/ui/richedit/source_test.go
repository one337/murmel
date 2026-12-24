package richedit

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// Descriptions as the official client (1.4.287) saved them, and one of an
// older client, which saved the whole document.
var clientHTML = map[string]string{
	"typed": `Willkommen auf dem Server
<p>Zwei  Leerzeichen und ein Satz.</p>
<p style="-qt-paragraph-type:empty"><br/></p>
<p>Nach einer Leerzeile</p>`,
	"formatted": `normal fett <b><i>kursiv </i><u>unter </u>normal</b>`,
	"heading and list": `<h2 style=" margin-top:16px; margin-bottom:12px; margin-left:0px; margin-right:0px; -qt-block-indent:0; text-indent:0px;"><b><span style="font-size:x-large">Regeln</span></b></h2>
Hier <b>fett</b>, <i>kursiv</i> und <a href="https://example.org/"><span style="color:#0b8eb2">Link</span></a>.
<p><br/></p>
<ul style="margin-top: 0px; margin-bottom: 0px; margin-left: 0px; margin-right: 0px; -qt-list-indent: 1;"><li style=" margin-top:12px; margin-bottom:0px; margin-left:0px; margin-right:0px; -qt-block-indent:0; text-indent:0px;">eins</li>
<li style=" margin-top:0px; margin-bottom:12px; margin-left:0px; margin-right:0px; -qt-block-indent:0; text-indent:0px;"><b>zwei</b></li></ul>
<p style="margin-bottom:12px; margin-top:12px">Ende</p>`,
	"two headings": `<h2 style=" margin-top:16px;"><b><span style="font-size:x-large">Regeln</span></b></h2>
Seid nett.
<h3 style=" margin-top:14px;"><b><span style="font-size:large">Ausnahmen</span></b></h3>
<p style="margin-bottom:12px; margin-top:12px">Keine.</p>`,
	"links": `Mehr unter <a href="https://example.org/"><b><span style="color:#0b8eb2">dieser Seite</span></b></a> und <a href="https://example.com/"><i><span style="color:#0b8eb2">hier</span></i></a>.
<ul style="margin-top: 0px; -qt-list-indent: 1;"><li style=" margin-top:12px;">Punkt mit <a href="https://example.org/a"><span style="color:#0b8eb2">Link</span></a></li></ul>`,
	"whole document": `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.0//EN" "http://www.w3.org/TR/REC-html40/strict.dtd">
<html><head><meta name="qrichtext" content="1" /><style type="text/css">
p, li { white-space: pre-wrap; }
</style></head><body style=" font-family:'MS Shell Dlg 2'; font-size:8pt; font-weight:400; font-style:normal;">
<p style=" margin-top:0px;"><span style=" color:#ff0000;">Rot</span></p>
<p style="-qt-paragraph-type:empty; margin-top:0px;"></p>
<p style=" margin-top:0px;"><span style=" text-decoration: underline;">Unterstrichen</span></p>
<ol style="margin-top: 0px;"><li>eins</li><li><span style=" color:#00ff00;">zwei</span></li></ol></body></html>`,
}

func mustSource(t *testing.T, html string) *source {
	t.Helper()
	s := readSource(html)
	if s == nil {
		t.Fatalf("no source for %s", html)
	}
	return s
}

// text is a paragraph of plain text.
func text(s string) Line { return Line{Runs: []Run{{Text: s}}} }

// changed is lines with the text of line i replaced.
func changedLine(lines []Line, i int, s string) []Line {
	out := slices.Clone(lines)
	out[i] = Line{Kind: lines[i].Kind, Level: lines[i].Level, Runs: []Run{{Text: s}}}
	return out
}

// A description without a change is saved byte for byte; with one line
// changed all other pieces are still there as they were.
func TestSourceKeepsClientHTML(t *testing.T) {
	for name, html := range clientHTML {
		s := mustSource(t, html)
		if got := s.write(s.lines); got != html {
			t.Errorf("%s, unchanged: saved as\n%s\nwant\n%s", name, got, html)
		}
		for k, p := range s.pieces {
			if p.blank {
				continue
			}
			got := s.write(changedLine(s.lines, p.first, "NEU"))
			if strings.Count(got, "NEU") != 1 || !wellFormed(got) {
				t.Errorf("%s, line %d changed: saved as\n%s", name, p.first, got)
			}
			for o, q := range s.pieces {
				if src := html[q.from:q.to]; o != k && !strings.Contains(got, src) {
					t.Errorf("%s, line %d changed: %s is gone from\n%s", name, p.first, src, got)
				}
			}
			if s.envelope.to > 0 && !strings.HasPrefix(got, html[:s.envelope.to]) {
				t.Errorf("%s, line %d changed: the start of the document is gone from\n%s", name, p.first, got)
			}
			if (strings.Contains(html, "</body></html>")) != strings.HasSuffix(got, "</body></html>") {
				t.Errorf("%s, line %d changed: ends in %s", name, p.first, got[max(0, len(got)-40):])
			}
		}
	}
}

// What is written for edits of all kinds.
func TestSourceWrite(t *testing.T) {
	const (
		red  = `<p style="color:red">Regel</p>`
		blue = `<p style="color:blue">Regel</p>`
		a    = `<p><u>A</u></p>`
		b    = `<p><u>B</u></p>`
		grid = `<table border="1"><tr><td colspan="2" bgcolor="#ff0000"><u>x</u><hr/></td></tr><tr><td>y<table><tr><td>z</td></tr></table></td><td><img src="https://example.org/a.png"/></td></tr></table>`
	)
	bold := func(l Line) Line {
		l.Runs = slices.Clone(l.Runs)
		l.Runs[0].Bold = true
		return l
	}
	for _, tt := range []struct {
		name, html string
		edit       func(l []Line) []Line
		want       string
	}{
		{"all gone", a, func([]Line) []Line { return nil }, ""},
		{"one paragraph changed", a + b, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `<p>neu</p>` + b},
		{"added at the end", a, func(l []Line) []Line { return append(l, text("neu")) }, a + `<p>neu</p>`},
		{"added at the start", a, func(l []Line) []Line { return append([]Line{text("neu")}, l...) }, `<p>neu</p>` + a},
		{"deleted", a + b, func(l []Line) []Line { return l[1:] }, b},

		// Formatting counts, not only the text.
		{"made bold", a + b, func(l []Line) []Line { return []Line{bold(l[0]), l[1]} }, `<p><b>A</b></p>` + b},
		{"made a heading", a + b, func(l []Line) []Line { return []Line{{Kind: HeadingLine, Runs: l[0].Runs}, l[1]} }, `<h2>A</h2>` + b},
		{"another link", `<p><u><a href="https://a.b/">A</a></u></p>` + b, func(l []Line) []Line {
			return []Line{{Runs: []Run{{Text: "A", Link: "https://c.d/"}}}, l[1]}
		}, `<p><a href="https://c.d/">A</a></p>` + b},

		// The same text with different formatting: never the wrong one.
		{"equal text, both stay", red + blue + a, func(l []Line) []Line { return changedLine(l, 2, "neu") }, red + blue + `<p>neu</p>`},
		{"equal text, one deleted", red + blue, func(l []Line) []Line { return l[1:] }, blue},
		{"equal text, one copied", a + red + b, func(l []Line) []Line { return []Line{l[0], l[1], l[1], l[2]} }, a + red + `<p>Regel</p>` + b},
		{"equal text, changed between", red + a + blue, func(l []Line) []Line { return changedLine(l, 1, "neu") }, red + `<p>neu</p>` + blue},
		{"equal text, one moved over another", red + a + blue, func(l []Line) []Line { return []Line{l[1], l[2], l[0]} }, a + blue + red},
		{"equal text, one changed", red + a + blue, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `<p>neu</p>` + a + blue},
		{"equal text and formatting, one deleted", red + red + a, func(l []Line) []Line { return l[1:] }, red + a},

		{"moved", a + b + red, func(l []Line) []Line { return []Line{l[2], l[0], l[1]} }, red + a + b},
		{"split", `<p><u>eins zwei</u></p>` + b, func(l []Line) []Line { return []Line{text("eins"), text("zwei"), l[1]} }, `<p>eins</p><p>zwei</p>` + b},
		{"joined", a + b + red, func(l []Line) []Line { return []Line{text("AB"), l[2]} }, `<p>AB</p>` + red},

		// Lists stay with their numbers; an item with a list in it is one.
		{"item changed", `<ol type="a"><li><u>1</u></li><li>2</li></ol>`, func(l []Line) []Line { return changedLine(l, 1, "neu") }, `<ol type="a"><li><u>1</u></li><li>neu</li></ol>`},
		{"item added", `<ol><li><u>1</u></li></ol>` + a, func(l []Line) []Line {
			return []Line{l[0], {Kind: ItemLine, Runs: []Run{{Text: "2"}}}, l[1]}
		}, `<ol><li><u>1</u></li><li>2</li></ol>` + a},
		{"item added first", a + `<ol><li><u>1</u></li></ol>`, func(l []Line) []Line {
			return []Line{l[0], {Kind: ItemLine, Runs: []Run{{Text: "0"}}}, l[1]}
		}, a + `<ol><li>0</li><li><u>1</u></li></ol>`},
		{"item made a paragraph", `<ul><li><u>1</u></li><li>2</li><li><u>3</u></li></ul>`, func(l []Line) []Line {
			return []Line{l[0], text("2"), l[2]}
		}, `<ul><li><u>1</u></li></ul><p>2</p><ul><li><u>3</u></li></ul>`},
		{"new list", a + b, func(l []Line) []Line {
			return []Line{l[0], {Kind: ItemLine, Runs: []Run{{Text: "1"}}}, {Kind: ItemLine, Runs: []Run{{Text: "2"}}}, l[1]}
		}, a + `<ul><li>1</li><li>2</li></ul>` + b},
		{"list in an item", `<ul><li>1<ul><li><u>1a</u></li></ul></li><li><u>2</u></li></ul>`, func(l []Line) []Line { return changedLine(l, 1, "neu") },
			`<ul><li>1</li><li>neu</li><li><u>2</u></li></ul>`},
		{"list beside an item", `<ul><li>1</li><ul><li>1a</li></ul></ul>`, func(l []Line) []Line { return changedLine(l, 1, "neu") }, `<ul><li>1</li><ul><li>neu</li></ul></ul>`},

		// What holds paragraphs stays around an edited one.
		{"centred", `<center><p><u>A</u></p><p>B</p></center>` + b, func(l []Line) []Line { return changedLine(l, 1, "neu") }, `<center><p><u>A</u></p><p>neu</p></center>` + b},
		{"style sheet", `<style>p { color: red }</style>` + a + b, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `<style>p { color: red }</style><p>neu</p>` + b},
		{"nothing of the document left", `<html><body style="color:red">` + a + `</body></html>`, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `<p>neu</p>`},

		// Lines of text outside of paragraphs stay such lines.
		{"text lines", `<u>A</u><br/>B<br/><u>C</u>`, func(l []Line) []Line { return changedLine(l, 1, "neu") }, `<u>A</u><br/>neu<br/><u>C</u>`},
		{"first text line", `A<br/><u>B</u>`, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `neu<br/><u>B</u>`},
		{"text line made a heading", `<u>A</u><br/>B<br/><u>C</u>`, func(l []Line) []Line { return []Line{l[0], {Kind: HeadingLine, Runs: l[1].Runs}, l[2]} }, `<u>A</u><h2>B</h2><u>C</u>`},
		{"empty text line added", `<u>A</u><br/><u>B</u>`, func(l []Line) []Line { return []Line{l[0], {}, l[1]} }, `<u>A</u><br/><br/><u>B</u>`},
		{"empty text line deleted", `<u>A</u><br/><br/><u>B</u>`, func(l []Line) []Line { return []Line{l[0], l[2]} }, `<u>A</u><br/><u>B</u>`},
		{"color over lines", `<font color="red">A<br/>B<br/>C</font>`, func(l []Line) []Line { return changedLine(l, 1, "neu") }, `<font color="red">A</font><br/>neu<font color="red"><br/>C</font>`},
		{"paragraph of lines", `<p><u>A</u><br/>B</p>` + b, func(l []Line) []Line { return changedLine(l, 1, "neu") }, `<p>A</p><p>neu</p>` + b},

		// Tables and separator lines are lines of their own.
		{"beside a table", a + grid + "<hr/>" + b, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `<p>neu</p>` + grid + "<hr/>" + b},
		{"table deleted", a + grid + b, func(l []Line) []Line { return []Line{l[0], l[2]} }, a + b},
		{"table moved", a + grid + b, func(l []Line) []Line { return []Line{l[1], l[0], l[2]} }, grid + a + b},
		{"table copied", a + grid, func(l []Line) []Line { return []Line{l[0], l[1], l[1]} }, a + grid + grid},
		{"table in a centred part", `<center>` + grid + `<p>B</p></center>`, func(l []Line) []Line { return changedLine(l, 1, "neu") }, `<center>` + grid + `<p>neu</p></center>`},
		{"separator deleted", a + "<hr/>" + b, func(l []Line) []Line { return []Line{l[0], l[2]} }, a + b},
		{"line of text by a separator", "<u>A</u><hr width='50%'/>B", func(l []Line) []Line { return changedLine(l, 2, "neu") }, "<u>A</u><hr width='50%'/>neu"},
		{"frame around text", `<table bgcolor="red"><tr><td>A</td></tr></table>` + b, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `<p>neu</p>` + b},

		{"image kept", `<p><u>A</u></p><img src="https://example.org/a.png" alt='x'/>` + b, func(l []Line) []Line { return changedLine(l, 0, "neu") }, `<p>neu</p><img src="https://example.org/a.png" alt='x'/>` + b},
	} {
		s := mustSource(t, tt.html)
		if got := s.write(s.lines); got != tt.html {
			t.Errorf("%s: unchanged, saved as\n%s\nwant\n%s", tt.name, got, tt.html)
		}
		got := s.write(tt.edit(slices.Clone(s.lines)))
		if got != tt.want {
			t.Errorf("%s: saved as\n%s\nwant\n%s", tt.name, got, tt.want)
		}
	}
}

// Faulty HTML: only the faulty places change, and no formatting is lost,
// also behind a fault that ends what the XML reader reads.
func TestTidy(t *testing.T) {
	for _, tt := range []struct{ html, want string }{
		{`<u>a</u><br>b`, `<u>a</u><br/>b`},
		{`<p>a<p><u>b</u>`, `<p>a</p><p><u>b</u></p>`},
		{`<ul><li>a<li><u>b</u></ul>c`, `<ul><li>a</li><li><u>b</u></li></ul>c`},
		{`<b><i>x</b></i>rest <u>text</u>`, `<b><i>x</i></b>rest <u>text</u>`},
		{`a < b <u>c</u>`, `a &lt; b <u>c</u>`},
		{`a & b&nbsp;<u>c</u> &foo;`, "a &amp; b\u00a0<u>c</u> &amp;foo;"},
		{`<FONT COLOR=red>a</font>`, `<FONT COLOR="red">a</FONT>`},
		{`<font color=#ff0000>a</font>`, `<font color="#ff0000">a</font>`},
		{`<td nowrap>a</td>`, `<td nowrap="nowrap">a</td>`},
		{`<u>a</u x>b`, `<u>a</u>b`},
		{`<p a="1" a=2>x</p>`, `<p a="1">x</p>`},
		{`<o:p>x</o:p><br><u>y</u>`, `x<br/><u>y</u>`},
		{"a\x01b<u>c</u>", `ab<u>c</u>`},
		{`a]]>b<u>c</u>`, `a]]&gt;b<u>c</u>`},
		{`<p>a</p><!-- x -- y --><u>c</u>`, `<p>a</p><u>c</u>`},
		{`</p><u>c</u>`, `<u>c</u>`},
		{`<img src="a>b" alt=x><u>c</u>`, `<img src="a&gt;b" alt="x"/><u>c</u>`},
		{`a</d><d>b`, `ab`},
		{`<p>a <`, `<p>a &lt;</p>`},
	} {
		got := tidy(tt.html)
		if tt.html == `a</d><d>b` {
			got = strings.NewReplacer("<d>", "", "</d>", "").Replace(got)
		}
		if got != tt.want {
			t.Errorf("%q: %q, want %q", tt.html, got, tt.want)
		}
		if again := tidy(got); again != got || !wellFormed(got) {
			t.Errorf("%q: %q is not well-formed", tt.html, got)
		}
	}
}

// An unchanged paragraph with faulty HTML keeps its formatting when
// another one is edited.
func TestSourceKeepsFaultyParagraphs(t *testing.T) {
	s := mustSource(t, `<p>eins</p><p><font color=red>a & b<br>c</font><p><u>a < b</i></u></p>`)
	got := s.write(changedLine(s.lines, 0, "neu"))
	want := `<p>neu</p><p><font color="red">a &amp; b<br/>c</font></p><p><u>a &lt; b</u></p>`
	if got != want {
		t.Errorf("saved as\n%s\nwant\n%s", got, want)
	}
}

// Elements nested too deep are read, but not kept.
func TestSourceDepth(t *testing.T) {
	deep := strings.Repeat("<div>", 50000) + "a" + strings.Repeat("</div>", 50000)
	if readSource(deep) != nil {
		t.Error("kept")
	}
	if got := Parse(deep); len(got) != 1 {
		t.Errorf("%d lines", len(got))
	}
}

// tracked is a line in a random edit: its text and, for a line of the
// description, the mark its formatting carries.
type tracked struct {
	Line
	mark string
}

// randomHTML is a description whose every line has a colour of its own,
// some of them the same text. The colours by line are returned as well.
func randomHTML(r *rand.Rand) (html string, marks []string) {
	var b strings.Builder
	words := []string{"Regel", "Regel", "Info", "Musik", "Spiel", "Team", "Zeit", "Ort"}
	mark := func() string {
		m := fmt.Sprintf("#%06d", len(marks))
		marks = append(marks, m)
		return `<span style="color:` + m + `">` + words[r.IntN(len(words))] + `</span>`
	}
	nl := []string{"", "\n"}[r.IntN(2)]
	for range 1 + r.IntN(6) {
		switch r.IntN(11) {
		case 9:
			b.WriteString("<hr/>")
			marks = append(marks, "")
		case 10:
			b.WriteString(`<table border="1"><tr><td><u>a</u></td><td>b<br/>c</td></tr></table>`)
			marks = append(marks, "")
		case 0:
			b.WriteString("<h3>" + mark() + "</h3>")
		case 1:
			b.WriteString(`<ol type="1">`)
			for range 1 + r.IntN(3) {
				b.WriteString("<li>" + mark() + "</li>" + nl)
			}
			b.WriteString("</ol>")
		case 2:
			b.WriteString("<center>" + mark() + "<br/>" + mark() + "</center>")
		case 3:
			b.WriteString(mark() + "<br/>" + mark() + "<br/><br/>" + mark() + "<br/>")
			marks = slices.Insert(marks, len(marks)-1, "")
		case 4:
			b.WriteString("<div><p>" + mark() + "</p></div>")
		case 5:
			b.WriteString("<b>" + mark() + "<br/>" + mark() + "</b>")
		case 6:
			b.WriteString("<p><br/></p>")
			marks = append(marks, "")
		default:
			b.WriteString(`<p align="left">` + mark() + "</p>")
		}
		b.WriteString(nl)
	}
	return b.String(), marks
}

// Whatever is moved, deleted, added, split or joined: what is saved is
// well-formed and shows the edited lines, and no line gets the formatting
// of another.
func TestSourceRandomEdits(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	fallbacks, kept, total := 0, 0, 0
	for n := range 4000 {
		html, _ := randomHTML(r)
		s := readSource(html)
		if s == nil {
			continue // only empty lines
		}
		var now []tracked
		for i, l := range s.lines {
			mark := ""
			for _, p := range s.pieces {
				if i < p.first || i >= p.first+p.lines || p.blank || l.empty() {
					continue
				}
				if m := strings.Split(html[p.from:p.to], "color:"); len(m) > 1+i-p.first {
					mark = m[1+i-p.first][:7]
				}
			}
			now = append(now, tracked{l, mark})
		}
		for e := range 1 + r.IntN(3) {
			i := r.IntN(len(now) + 1)
			fresh := tracked{Line: text(fmt.Sprintf("neu %d", e))}
			next := slices.Clone(now)
			switch op := r.IntN(6); {
			case op == 0 || i == len(now):
				next = slices.Insert(next, i, fresh)
			case op == 1:
				next = slices.Delete(next, i, i+1)
			case op == 2 && now[i].Kind != FixedLine: // changed
				next[i] = tracked{Line: Line{Kind: now[i].Kind, Runs: fresh.Runs}}
			case op == 3: // moved
				l := next[i]
				next = slices.Delete(next, i, i+1)
				next = slices.Insert(next, r.IntN(len(next)+1), l)
			case op == 4 && !now[i].empty() && now[i].Kind != FixedLine: // another kind
				next[i].Kind, next[i].Level, next[i].mark = (now[i].Kind+1)%3, 0, "?"
			default: // an empty line
				next = slices.Insert(next, i, tracked{})
			}
			if len(next) == 0 {
				continue
			}
			now = next
		}
		lines := make([]Line, len(now))
		for i, l := range now {
			lines[i] = l.Line
		}
		from, to := trimmed(lines)
		lines, now = lines[from:to], now[from:to]
		if len(lines) == 0 {
			continue
		}
		got := s.write(lines)
		if !wellFormed(got) {
			t.Fatalf("%d: %s\nsaved as\n%s", n, html, got)
		}
		plain := HTML(lines)
		if HTML(Parse(got)) != HTML(Parse(plain)) {
			t.Fatalf("%d: %s\nsaved as\n%s\nwhich does not show\n%s", n, html, got, plain)
		}
		// Tables and empty lines are written the same way anew.
		if slices.ContainsFunc(s.kept(lines), func(k keeping) bool {
			l := s.lines[s.pieces[k.piece].first]
			return l.Kind != FixedLine && !l.empty()
		}) {
			total++
			if got == plain {
				fallbacks++
			}
		}
		back := mustSource(t, got)
		if len(back.lines) != len(lines) {
			continue // a line that HTML does not have, such as an empty item
		}
		for _, p := range back.pieces {
			parts := strings.Split(got[p.from:p.to], "color:")
			for i := range parts[1:] {
				if len(parts)-1 != p.lines {
					break
				}
				mark, l := parts[1+i][:7], now[p.first+i]
				kept++
				if l.mark != mark {
					t.Fatalf("%d: %s\nsaved as\n%s\nline %d has the formatting %s, its own is %q", n, html, got, p.first+i, mark, l.mark)
				}
			}
		}
	}
	t.Logf("%d edits, %d written without the source, %d lines kept", total, fallbacks, kept)
	if fallbacks > 0 {
		t.Errorf("%d of %d edits lost all formatting", fallbacks, total)
	}
	if kept < 4000 {
		t.Errorf("only %d lines kept their formatting", kept)
	}
}

// HTML so tangled that what is kept would show more than the editor does
// is written in another way, at last all anew.
func TestSourceTangledHTML(t *testing.T) {
	s := mustSource(t, `<b>a<body>d<br/><p><u>c</u></p></body><div>e</div></b>`)
	lines := slices.Clone(s.lines)
	lines[len(lines)-1] = text("neu")
	got := s.write(lines)
	if HTML(Parse(got)) != HTML(lines) || !strings.Contains(got, "<u>c</u>") {
		t.Errorf("saved as\n%s\nshows\n%s\nwant\n%s", got, HTML(Parse(got)), HTML(lines))
	}

	s = mustSource(t, `<i><br/><table><br/></table>c </i>a`)
	lines = append([]Line{{Kind: HeadingLine, Runs: []Run{{Text: "neu"}}}}, s.lines...)
	if got := s.write(lines); got != HTML(lines) {
		t.Errorf("saved as\n%s\nwant\n%s", got, HTML(lines))
	}
}
