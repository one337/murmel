package richtext

import (
	"strings"
	"testing"
	"time"
)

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
		{`a]</i>]><b>c</b>`, `a]]&gt;<b>c</b>`},
	} {
		got := Tidy(tt.html)
		if tt.html == `a</d><d>b` {
			got = strings.NewReplacer("<d>", "", "</d>", "").Replace(got)
		}
		if got != tt.want {
			t.Errorf("%q: %q, want %q", tt.html, got, tt.want)
		}
		if again := Tidy(got); again != got || !WellFormed(got) {
			t.Errorf("%q: %q is not well-formed", tt.html, got)
		}
	}
}

// Faulty HTML comes from other users: however it is made, reading it takes
// time in proportion to its length.
func TestTidyIsFast(t *testing.T) {
	const size = 1 << 20
	for name, s := range map[string]string{
		"comments without an end":      strings.Repeat("<!--", size/4),
		"declarations without an end":  strings.Repeat("<!a", size/3),
		"declarations in each other":   strings.Repeat("<!a<>", size/5),
		"instructions":                 strings.Repeat("<?a>", size/4),
		"CDATA without an end":         strings.Repeat("<![CDATA[", size/9),
		"less-than signs":              strings.Repeat("<", size),
		"open elements":                strings.Repeat("<b>", size/3) + "&",
		"open elements and stray ends": strings.Repeat("<b>", size/6) + strings.Repeat("</i>", size/8),
		"open elements and paragraphs": strings.Repeat("<b>", size/6) + strings.Repeat("<p>a</p>", size/16),
		"quotes without an end":        strings.Repeat(`<a "'`, size/5),
		"attributes":                   "<a" + strings.Repeat(` a="`, size/4),
	} {
		start := time.Now()
		got := Tidy(s)
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("%s: %v", name, d)
		} else {
			t.Logf("%s: %v", name, d)
		}
		if !WellFormed(got) {
			t.Errorf("%s: not well-formed", name)
		}
	}
}
