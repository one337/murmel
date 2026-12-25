package richedit

import (
	"slices"
	"testing"
)

// Formatting from other clients is read, and written again in a paragraph
// that was changed: colours and sizes as they were sent.
func TestFormatIsKept(t *testing.T) {
	for in, want := range map[string]string{
		`<p><u>a</u><s>b</s><code>c</code>H<sub>2</sub>O<sup>3</sup></p>`:                                                ``,
		`<p><ins>a</ins><del>b</del><tt>c</tt><em>d</em><strong>e</strong></p>`:                                          `<p><u>a</u><s>b</s><code>c</code><i>d</i><b>e</b></p>`,
		`<p><span style=" font-weight:600; font-style:italic; text-decoration: underline line-through;">a</span>b</p>`:   `<p><b><i><u><s>a</s></u></i></b>b</p>`,
		`<p><span style="font-size:18pt; color:#ffff00">a</span></p>`:                                                    `<p><span style="color:#ffff00;font-size:18pt">a</span></p>`,
		`<p><font color="yellow" size="5" face="Courier">a</font></p>`:                                                   `<p><span style="color:#ffff00;font-size:x-large"><code>a</code></span></p>`,
		`<p><big>a</big><small>b</small><span style="font-size:300px">c</span><span style="font-size:150%">d</span></p>`: `<p><span style="font-size:large">a</span><span style="font-size:small">b</span><span style="font-size:300px">c</span><span style="font-size:15pt">d</span></p>`,
		`<p style="color:red">a<b>b</b></p>`:                                                                             `<p><span style="color:#ff0000">a</span><span style="color:#ff0000"><b>b</b></span></p>`,
		`<ul style="color:red"><li>a</li></ul><p>b</p>`:                                                                  `<ul><li><span style="color:#ff0000">a</span></li></ul><p>b</p>`,
		// What clients built on Qt write out although nobody chose it.
		`<p><a href="https://example.org/"><span style="text-decoration: underline; color:#0000ff;">a</span></a></p>`:   `<p><a href="https://example.org/">a</a></p>`,
		`<h2><b><span style="font-size:x-large">a</span></b></h2>`:                                                      `<h2><b>a</b></h2>`,
		`<h2><span style="font-size:x-large; font-weight:600">a</span></h2>`:                                            `<h2>a</h2>`,
		`<h1><span style="font-size:30pt; color:#00ff00">a</span></h1>`:                                                 `<h1><span style="color:#00ff00;font-size:30pt">a</span></h1>`,
		`<html><head></head><body style="font-family:'Courier'; font-size:8pt; font-weight:600"><p>a</p></body></html>`: `<p>a</p>`,
		// Nothing from outside gets into the attribute.
		`<p><span style="color:&quot;red; font-size:&quot;1pt">a</span></p>`: `<p>a</p>`,
	} {
		if want == "" {
			want = in
		}
		got := HTML(Parse(in))
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
		if again := HTML(Parse(got)); again != got {
			t.Errorf("%s: read again it is %s", got, again)
		}
	}
}

// Cells from a spreadsheet or a web page come without their colours.
func TestPastedCellsHaveNoColors(t *testing.T) {
	lines := pastedLines(`<table style="color:red"><tr><td><b>a</b> <span style="font-size:20pt; font-family:Courier">b</span></td><td><sup>c</sup></td></tr></table>`)
	i := slices.IndexFunc(lines, func(l Line) bool { return l.Kind == FixedLine })
	if i < 0 || lines[i].Raw != newTableStart+`<tr><td><b>a </b>b</td><td>c</td></tr></table>` {
		t.Errorf("%+v", lines)
	}
}
