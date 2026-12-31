package richtext

import (
	"encoding/base64"
	"math/rand/v2"
	"strings"
	"testing"
)

// markup is the text of blocks; the parts of list items have > for each
// level and the marker before them.
func markup(blocks []Block) []string {
	var out []string
	for _, b := range blocks {
		s := b.Markup
		if b.Image != nil {
			s = "[img]"
		}
		out = append(out, inList(b)+s)
	}
	return out
}

func inList(b Block) string {
	if b.List == nil {
		return ""
	}
	return strings.Repeat(">", b.List.Level) + b.Marker + " "
}

func TestParse(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG fake"))
	for _, tt := range []struct {
		name string
		in   string
		want []string
	}{
		{"plain keeps newlines", "one\ntwo & three", nil},
		{"plain", "Hallo Welt", []string{"Hallo Welt"}},
		{"inline", "Hi <b>bold <i>both</i></b> end", []string{"Hi <b>bold <i>both</i></b> end"}},
		{"strong em", "<strong>a</strong><em>b</em>", []string{"<b>a</b><i>b</i>"}},
		{"misnested", "<b>a<i>b</b>c</i>", []string{"<b>a<i>b</i></b>c"}}, // the decoder closes <i> with </b>
		{"br", "a<br>b", []string{"a\nb"}},
		{"paragraphs", "<p>one</p><p>two</p>", []string{"one\ntwo"}},
		{"list", "<ul><li>x</li><li>y</li></ul>", []string{">• x", ">• y"}},
		{"lines of an item", "<ul><li>x<br/>y<br/><br/><b>z</b><br/></li><li>a</li></ul>b<br/>c", []string{">• x\ny\n\n<b>z</b>\n", ">• a", "b\nc"}},
		{"an image link in an item", "<ul><li>x<br/><img src=\"https://a.b/c.png\"/></li></ul>", []string{">• x", "> "}},
		{"an image in an item", "<ul><li>x<img src=\"data:image/png;base64," + png + "\">y<br/>z</li></ul>c", []string{">• x", "> [img]", "> y\nz", "c"}},
		{"preformatted text in an item", "<ul><li>x<pre>a<br/>b</pre></li></ul>", []string{">• x\na\nb"}},
		// A line break after text counts right before a block or its end,
		// as in the official client; without text before, once. Beside a list
		// the empty lines belong to the paragraph before.
		{"br before a list", "a<br/><ul><li>x</li></ul>b", []string{"a\n", ">• x", "b"}},
		{"two br before a list", "a<br/><br/><ul><li>x</li></ul>", []string{"a\n\n", ">• x"}},
		{"br and white space before a list", "a<br/>\n <ul><li>x</li></ul>", []string{"a\n", ">• x"}},
		{"text after a br before a list", "a<br/>b<ul><li>x</li></ul>", []string{"a\nb", ">• x"}},
		{"no br before a list", "a<ul><li>x</li></ul>b", []string{"a", ">• x", "b"}},
		{"br before a heading", "a<br/><h2>b</h2>c", []string{"a\n\n<b><span size=\"150%\">b</span></b>\nc"}},
		{"br before a paragraph", "a<br/><p>b</p>", []string{"a\n\nb"}},
		{"br at the end of a paragraph", "<p>a<br/></p><p>b</p>", []string{"a\n\nb"}},
		{"br after a list", "<ul><li>x</li></ul><br/>b", []string{">• x\n", "b"}},
		{"br between lists", "<ul><li>x</li></ul><br/><ul><li>y</li></ul>", []string{">• x\n", ">• y"}},
		{"empty paragraph", "<p>a</p><p><br/></p><p>b</p>", []string{"a\n\nb"}},
		{"br at the end", "a<br/>", []string{"a"}},
		{"whitespace", "<p>  lots   of\n space </p>", []string{"lots of space"}},
		{"escaping", "<b>1 &lt; 2 &amp; &quot;q&quot;</b>", []string{"<b>1 &lt; 2 &amp; &#34;q&#34;</b>"}},
		{"safe link", `<a href="https://x.org/?a=1&b=2">site</a>`, []string{`<a href="https://x.org/?a=1&amp;b=2">site</a>`}},
		{"unsafe link", `<a href="javascript:alert(1)">click</a>`, []string{"click"}},
		{"script dropped", "<script>evil()</script>ok", []string{"ok"}},
		{"unknown tags", `<blink><span style="x">t</span></blink>`, []string{"t"}},
		{"remote image", `see <img src="https://tracker/x.png">`, []string{"see", ""}},
		{"data image", "pic:<img src=\"data:image/png;base64," + png + "\">after", []string{"pic:", "[img]", "after"}},
		{"image only", "<img src=\"data:image/png;base64," + png + "\"/>", []string{"[img]"}},
		{"empty", "<p> </p>", nil},
	} {
		got := markup(Parse(tt.in))
		if tt.name == "plain keeps newlines" {
			if len(got) != 1 || got[0] != "one\ntwo &amp; three" {
				t.Errorf("%s: %q", tt.name, got)
			}
			continue
		}
		if len(got) != len(tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("%s: block %d = %q, want %q", tt.name, i, got[i], tt.want[i])
			}
		}
	}
}

func TestDataImageDecoded(t *testing.T) {
	data := []byte("\x89PNG\r\n\x1a\nrest")
	blocks := Parse(`<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(data) + `">`)
	if len(blocks) != 1 || string(blocks[0].Image) != string(data) {
		t.Fatalf("image not decoded: %+v", blocks)
	}
	for _, b := range Parse(`<img src="data:image/png;base64,!!!notbase64">`) {
		if b.Image != nil {
			t.Fatal("broken data URI decoded as an image")
		}
	}
}

func TestFit(t *testing.T) {
	for _, tt := range []struct{ w, h, mw, mh, ww, wh int }{
		{800, 600, 400, 0, 400, 300},
		{800, 600, 400, 200, 266, 200},
		{100, 50, 400, 300, 100, 50},
		{1, 197, 2, 2, 1, 2},
		{1600, 1200, 800, 800, 800, 600},
		{1200, 1600, 800, 800, 600, 800},
		{300, 200, 800, 800, 300, 200},
	} {
		if w, h := Fit(tt.w, tt.h, tt.mw, tt.mh); w != tt.ww || h != tt.wh {
			t.Errorf("Fit(%d,%d,%d,%d) = %d,%d, want %d,%d", tt.w, tt.h, tt.mw, tt.mh, w, h, tt.ww, tt.wh)
		}
	}
}

func TestDataURIVariants(t *testing.T) {
	data := []byte("\x89PNG\r\n\x1a\nsome image bytes!")
	std := base64.StdEncoding.EncodeToString(data)
	for name, src := range map[string]string{
		"plain":        "data:image/png;base64," + std,
		"upper case":   "DATA:IMAGE/PNG;BASE64," + std,
		"parameters":   "data:image/png;charset=utf-8;base64," + std,
		"url encoded":  "data:image/png;base64," + strings.ReplaceAll(strings.ReplaceAll(std, "+", "%2B"), "/", "%2F"),
		"wrapped":      "data:image/png;base64," + std[:10] + "\n  " + std[10:],
		"no padding":   "data:image/png;base64," + strings.TrimRight(std, "="),
		"url-safe b64": "data:image/png;base64," + base64.RawURLEncoding.EncodeToString(data),
	} {
		got, ok := decodeDataURI(src)
		if !ok || string(got) != string(data) {
			t.Errorf("%s: not decoded", name)
		}
	}
	if _, ok := decodeDataURI("data:text/html;base64," + std); ok {
		t.Error("non-image data URI accepted")
	}
}

// A fault does not hide what comes after it, and what comes after it gets
// the same checks.
func TestFaultyHTML(t *testing.T) {
	for _, tt := range []struct{ name, html, markup, plain string }{
		{"less-than sign", `a < b <b>c</b>`, "a &lt; b <b>c</b>", "a < b c"},
		{"stray end", `a</i> <b>b</b>`, "a <b>b</b>", "a b"},
		{"end with an attribute", `<b>a</b href>b`, "<b>a</b>b", "ab"},
		{"dashes in a comment", `a<!-- x -- y -->b`, "ab", "ab"},
		{"comment without an end", `a<!-- b`, "a&lt;!-- b", "a<!-- b"},
		{"control character", "a\x01b<b>c</b>", "ab<b>c</b>", "abc"},
		{"control character without markup", "a\x01b", "ab", "ab"},
		{"encoding", `<?xml version="1.0" encoding="latin1"?>a<b>b</b>`, "a<b>b</b>", "ab"},
		{"quotes", `<a href="https://example.org>x</a> <b>c</b>`, `&lt;a href="<a href="https://example.org">https://example.org</a>&gt;x <b>c</b>`, `<a href="https://example.org>x c`},
		{"unclosed block", `<b><div>a`, "<b>\na</b>", "\na\n"},
		{"script", `a < b<script>x</script>c`, "a &lt; bc", "a < bxc"},
		{"unsafe link", `a < b<a href="javascript:x">c</a>`, "a &lt; bc", "a < bc"},
	} {
		blocks := Parse(tt.html)
		if len(blocks) != 1 {
			t.Errorf("%s: %d paragraphs", tt.name, len(blocks))
			continue
		}
		if got := strings.ReplaceAll(blocks[0].Markup, "&#34;", `"`); got != tt.markup {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.markup)
		}
		if got := PlainText(tt.html); got != tt.plain {
			t.Errorf("%s: plain text %q, want %q", tt.name, got, tt.plain)
		}
	}
	if got := Parse(`a < b<img src="https://example.org/i.png">c`); len(got) != 3 || got[0].Markup != "a &lt; b" || got[1].Missing == nil || got[2].Markup != "c" {
		t.Errorf("image on the web after a fault: %+v", got)
	}
	if got := Parse(`a < b<table><tr><td>c</i></td><td>d</td></tr></table>`); len(got) != 2 || got[1].Table == nil || len(got[1].Table.Cells) != 2 {
		t.Errorf("table after a fault: %+v", got)
	}
}

// Whatever the faults in a text are, its end is shown.
func TestFaultyHTMLKeepsTheEnd(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	parts := []string{"<", ">", "&", `"`, "'", "=", "/", "a", " ", "<p>", "</p>", "<b>", "</i>", "</b x>", "<br>", "<a href=x>", "</a>", "<table>", "<td>", "</tr>", "<li>", "<ul", "<o:p>", "]]>", "\x02", "&foo;", "<p a=1 a=2>"}
	for range 20000 {
		var b strings.Builder
		for range 1 + r.IntN(8) {
			b.WriteString(parts[r.IntN(len(parts))])
		}
		s := b.String() + "<u>ENDE</u>"
		if strings.Contains(s, `="`) || strings.Contains(s, "='") {
			continue // the rest may be the value of an attribute
		}
		shown := ""
		eachBlock(Parse(s), func(b Block) { shown += PlainText(b.Markup) })
		if !strings.Contains(shown, "ENDE") || !strings.Contains(PlainText(s), "ENDE") {
			t.Fatalf("%q shows %q, as plain text %q", s, shown, PlainText(s))
		}
	}
}

func TestSeparatorLines(t *testing.T) {
	for html, want := range map[string]string{
		`a<hr/>b`:                   "a|-|b",
		`<p>a<hr width="50%">b</p>`: "a|-|b",
		`<hr/><hr/>`:                "-|-",
		`a<br/><hr/>b`:              "a|-|b",
		`<b>a<hr/>b</b>`:            "<b>a</b>|-|<b>b</b>",
		`<ul><li>a<hr/>b</li></ul>`: ">• a|> -|> b",
		`<img src="data:image/png;base64,QUJD"/><hr/>`:       "image|-",
		`<table><tr><td>a<hr/>b</td><td>c</td></tr></table>`: "[a|-|b][c]",
		`<script><hr/></script>a`:                            "a",
	} {
		if got := outline(Parse(html)); got != want {
			t.Errorf("%s: %q, want %q", html, got, want)
		}
	}
	// Of too many some are shown, and nothing between them is lost.
	for _, html := range []string{strings.Repeat("a<hr/>", 1000), "<table><tr><td>" + strings.Repeat("a<hr/>", 500) + "</td><td>" + strings.Repeat("a<hr/>", 500) + "</td></tr></table>"} {
		rules, texts := 0, 0
		eachBlock(Parse(html), func(b Block) {
			if b.Rule {
				rules++
			}
			texts += strings.Count(b.Markup, "a")
		})
		if rules != maxRules || texts != 1000 {
			t.Errorf("%d lines and %d texts, want %d and 1000", rules, texts, maxRules)
		}
	}
}

// outline is a short form of blocks.
func outline(blocks []Block) string {
	var out []string
	for _, b := range blocks {
		switch in := inList(b); {
		case b.Rule:
			out = append(out, in+"-")
		case b.Image != nil:
			out = append(out, in+"image")
		case b.Table != nil:
			cells := ""
			for _, c := range b.Table.Cells {
				cells += "[" + outline(c.Blocks) + "]"
			}
			out = append(out, in+cells)
		default:
			out = append(out, in+b.Markup)
		}
	}
	return strings.Join(out, "|")
}
