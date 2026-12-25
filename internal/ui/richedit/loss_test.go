package richedit

import (
	"slices"
	"testing"
)

// What the official client (1.4.287) writes by itself: colours of links,
// sizes and bold in headings, margins, list styles and empty paragraphs
// that keep the formatting of the line before. Older clients saved whole
// documents with their default font.
func TestLossesIgnoreWhatClientsAdd(t *testing.T) {
	for name, s := range map[string]string{
		"nothing":    "",
		"plain text": "a < b",
		"typed": `Willkommen auf dem Server
<p>Zwei  Leerzeichen und ein Satz.</p>
<p style="-qt-paragraph-type:empty"><br/></p>
<p>Nach einer Leerzeile</p>`,
		"link":             `Regeln: <a href="https://example.org/regeln"><span style="color:#0b8eb2">Regelseite</span></a>`,
		"link, underlined": `<a href="https://example.org/"><span style=" text-decoration: underline; color:#0000ff;">Link</span></a>`,
		"heading": `<h2 style=" margin-top:16px; margin-bottom:12px; margin-left:0px; margin-right:0px; -qt-block-indent:0; text-indent:0px;">` +
			`<b><span style="font-size:x-large">Regeln</span></b></h2><p style="margin-bottom:12px; margin-top:12px">Seid nett.</p>`,
		"list": `<ul style="margin-top: 0px; margin-bottom: 0px; margin-left: 0px; margin-right: 0px; -qt-list-indent: 1;">` +
			`<li style=" margin-top:12px; margin-bottom:0px; margin-left:0px; margin-right:0px; -qt-block-indent:0; text-indent:0px;">eins</li></ul>`,
		"bold heading as a style":    `<h2><span style="font-weight:600">Regeln</span></h2>`,
		"empty line in a large font": `<p style="-qt-paragraph-type:empty; font-size:x-large; font-weight:600; margin-top:12px"><br/></p>`,
		"whole document": `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.0//EN"><html><head><meta name="qrichtext" content="1" />` +
			`<style type="text/css">p, li { white-space: pre-wrap; }</style></head>` +
			`<body style=" font-family:'MS Shell Dlg 2'; font-size:8pt; font-weight:400; font-style:normal;">` +
			`<p style=" margin-top:0px; margin-left:0px; -qt-block-indent:0; text-indent:0px;">Hallo</p></body></html>`,
		"kept":             `<h3>Eins</h3><p><b>fett</b> <i>kursiv</i> <strong>auch</strong></p><ul><li>eins<br/>zwei</li></ul><img src="data:image/png;base64,AA=="/>`,
		"color on nothing": `<p>Text<span style="color:red"> </span></p>`,
	} {
		if got := Losses(s); len(got) > 0 {
			t.Errorf("%s: %v, want none", name, got)
		}
	}
}

func TestLosses(t *testing.T) {
	for _, tt := range []struct {
		s    string
		want []Loss
	}{
		{`normal <u>unter</u>`, []Loss{LostUnderline}},
		{`<span style="text-decoration: underline">a</span>`, []Loss{LostUnderline}},
		{`<s>a</s>`, []Loss{LostStrikethrough}},
		{`<a href="https://example.org/"><s>a</s></a>`, []Loss{LostStrikethrough}},
		{`<span style="TEXT-DECORATION:line-through">a</span>`, []Loss{LostStrikethrough}},
		{`<span style=" font-weight:600;">a</span>`, []Loss{LostEmphasis}},
		{`<span style="font-style:italic">a</span>`, []Loss{LostEmphasis}},
		{`<span style="color:#ff0000">a</span>`, []Loss{LostColors}},
		{`<FONT COLOR="red">a</FONT>`, []Loss{LostColors}},
		{`<a href="https://example.org/"><span style="background-color:yellow">a</span></a>`, []Loss{LostColors}},
		{`<span style="font-size:20pt">a</span>`, []Loss{LostSizes}},
		{`<h2><span style="font-size:30pt">a</span></h2>`, []Loss{LostSizes}},
		// Typed on after a deleted heading, the text stays large.
		{`<b><span style="font-size:x-large">Text</span></b>`, []Loss{LostSizes}},
		{`<big>a</big>`, []Loss{LostSizes}},
		{`<font size="5">a</font>`, []Loss{LostSizes}},
		{`<code>a</code>`, []Loss{LostFonts}},
		{`<font face="Serif">a</font>`, []Loss{LostFonts}},
		{`<span style="font-family:'Serif'">a</span>`, []Loss{LostFonts}},
		{`<p align="center">a</p>`, []Loss{LostAlignment}},
		{`<p style="text-align:right">a</p>`, []Loss{LostAlignment}},
		{`<p><center>a</center></p>`, []Loss{LostAlignment}},
		{`<p><blockquote>a</blockquote></p>`, []Loss{LostIndents}},
		{`<p style="margin-left:40px">a</p>`, []Loss{LostIndents}},
		{`<p style="-qt-block-indent:1">a</p>`, []Loss{LostIndents}},
		{`H<sub>2</sub>O`, []Loss{LostScripts}},
		{`<span style="vertical-align:super">2</span>`, []Loss{LostScripts}},
		{`<ul><li>a<ul><li>b</li></ul></li></ul>`, []Loss{LostNestedLists}},
		{`<ul><li>a<ol><li>b</li></ol></li></ul>`, []Loss{LostNumbering, LostNestedLists}},
		// What holds the paragraphs stays when one is edited. Qt puts an
		// inner list beside the item, not into it.
		{`<center><p>a</p><ol><li>b</li></ol></center><blockquote>c</blockquote><ul><li>a</li><ul><li>b</li></ul></ul>`, nil},
		{`<div style="color:red">a</div>`, nil},
		{`<font color="red"><p>a</p></font>`, []Loss{LostColors}},
		// Also behind a fault that ends what the XML reader reads.
		{`a < b</i> <u>c</u>`, []Loss{LostUnderline}},
		{`<table><tr><td>a</td></tr></table>`, []Loss{LostTables}},
		// A table and a separator line stay whole; those in an item or a
		// heading are not shown, and a frame around text is that text.
		{`a<hr/>b<hr>c`, nil},
		{`<table><tr><td>a</td><td bgcolor="#ff0000"><hr/>b</td></tr></table>`, nil},
		// The text in its cells can be edited.
		{`<table><tr><td><u>a</u></td><td>b</td></tr></table>`, []Loss{LostUnderline}},
		{`<ul><li>a<hr/>b<table><tr><td>c</td><td>d</td></tr></table></li></ul>`, []Loss{LostTables, LostSeparators}},
		{`<a href="https://example.org/"><img src="data:image/png;base64,AA=="/></a>`, []Loss{LostLinks}},
		{`<a href="javascript:alert(1)">a</a>`, []Loss{LostLinks}},
		// Each kind once, in a fixed order.
		{`<hr/><span style="color:red">a</span><u>b</u><u>c</u>`, []Loss{LostUnderline, LostColors}},
	} {
		if got := Losses(tt.s); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", tt.s, got, tt.want)
		}
	}
}

// What the editor writes itself never loses anything.
func TestLossesOfOwnHTML(t *testing.T) {
	lines := []Line{
		{Kind: HeadingLine, Level: 1, Runs: []Run{{Text: "Titel"}}},
		{Runs: []Run{{Text: "fett", Bold: true, Italic: true, Link: "https://example.org/"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "eins" + ItemBreak + "zwei"}}},
		{Kind: ImageLine, Image: png1x1},
	}
	if got := Losses(HTML(lines)); len(got) > 0 {
		t.Errorf("losses %v in %s", got, HTML(lines))
	}
}
