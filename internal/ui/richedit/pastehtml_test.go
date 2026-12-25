package richedit

import (
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/one337/murmel/internal/ui/richtext"
)

// What LibreOffice Calc and Firefox offer for copied cells.
const (
	calcHTML = `<!DOCTYPE html>

<html>
<head>
	
	<meta http-equiv="content-type" content="text/html; charset=utf-8"/>
	<title></title>
	<meta name="generator" content="LibreOffice 26.8.3.1 (Linux)"/>
	<style type="text/css">
		body,div,table,thead,tbody,tfoot,tr,th,td,p { font-family:"Liberation Sans"; font-size:x-small }
		a.comment-indicator:hover + comment { background:#ffd; position:absolute; display:block; border:1px solid black; padding:0.5em;  } 
	</style>
	
</head>

<body>
<table cellspacing="0" border="0">
	<colgroup width="80"></colgroup>
	<colgroup width="51"></colgroup>
	<tr>
		<td height="17" align="left" bgcolor="#FFFF00"><b><font face="Carlito" color="#C9211E">Day</font></b></td>
		<td align="left" data-sheets-value="{ &quot;1&quot;: 2, &quot;2&quot;: &quot;Players&quot;}">Players</td>
	</tr>
	<tr>
		<td height="17" align="left" data-sheets-value="{ &quot;1&quot;: 2, &quot;2&quot;: &quot;Friday&quot;}">Friday &amp; more</td>
		<td align="right" sdval="12" sdnum="1033;">12</td>
	</tr>
	<tr>
		<td height="17" align="left"><br></td>
		<td align="right" sdval="3.5" sdnum="1033;">3.5</td>
	</tr>
</table>
</body>

</html>
`
	calcTable   = newTableStart + `<tr><td><b>Day</b></td><td>Players</td></tr><tr><td>Friday &amp; more</td><td align="right">12</td></tr><tr><td></td><td align="right">3.5</td></tr></table>`
	firefoxHTML = `<meta http-equiv="content-type" content="text/html; charset=utf-8"><p>Before the <b>table</b></p><table border="1"><thead><tr><th>Day</th><th>Time</th></tr></thead><tbody><tr><td>Thursday</td><td><a href="https://example.org/a">20:00</a></td></tr><tr><td>Friday</td><td>two<br>lines</td></tr></tbody></table><p>After the table</p>`
	firefoxOut  = newTableStart + `<tr><th>Day</th><th>Time</th></tr><tr><td>Thursday</td><td><a href="https://example.org/a">20:00</a></td></tr><tr><td>Friday</td><td>two<br/>lines</td></tr></table>`
)

func TestPastedLines(t *testing.T) {
	utf16le := func(s string) string {
		b := []byte{0xff, 0xfe}
		for _, u := range utf16.Encode([]rune(s)) {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
		return string(b)
	}
	row := func(n int) string { return "<tr>" + strings.Repeat("<td>x</td>", n) + "</tr>" }
	for _, c := range []struct{ name, in, want string }{
		{"Calc", calcHTML, calcTable},
		{"Firefox", firefoxHTML, "<p>Before the table</p>" + firefoxOut + "<p>After the table</p>"},
		{"UTF-16", utf16le(firefoxHTML), "<p>Before the table</p>" + firefoxOut + "<p>After the table</p>"},
		{"text only", "<p>a <b>b</b></p>", ""},
		{"one cell", "<table><tr><td>a</td></tr></table>", ""},
		{"no text", "<table><tr><td> </td><td><br></td></tr></table>", ""},
		{"an image", `<img src="https://example.org/a.png">`, ""},
		{"spans", `<table><tr><td rowspan="2">a</td><td colspan="2">b</td></tr><tr><td>c</td><td>d</td></tr></table>`,
			newTableStart + `<tr><td rowspan="2">a</td><td colspan="2">b</td></tr><tr><td>c</td><td>d</td></tr></table>`},
		{"a table in a cell", "<table><tr><td>a<table><tr><td>x</td><td>y</td></tr></table></td><td>b</td></tr></table>",
			newTableStart + "<tr><td>a<br/>x\ty</td><td>b</td></tr></table>"},
		{"an image in a cell", `<table><tr><td>a<img src="https://example.org/a.png"></td><td>b</td></tr></table>`,
			newTableStart + "<tr><td>a</td><td>b</td></tr></table>"},
		{"an unsafe link", `<table><tr><td><a href="javascript:alert(1)">a</a></td><td>b</td></tr></table>`,
			newTableStart + "<tr><td>a</td><td>b</td></tr></table>"},
		{"too many columns", "<table>" + row(richtext.MaxTableColumns+1) + "</table>", ""},
		{"too many cells", "<table>" + strings.Repeat(row(20), richtext.MaxTableCells/20+1) + "</table>", ""},
	} {
		html := decodeHTML([]byte(c.in))
		got := ""
		if lines := pastedLines(html); lines != nil {
			got = HTML(lines)
		}
		if got != c.want {
			t.Errorf("%s:\n%s, want\n%s", c.name, got, c.want)
		}
	}
}

func TestHasCells(t *testing.T) {
	for in, want := range map[string]bool{
		"": false, "<p>a</p>": false, "<table><thead><tr></tr></thead></table>": false, calcHTML: true,
		"<table><tr><td>a</td></tr></table>": true, `<table><tr><td>a<IMG src="b"></td></tr></table>`: false,
		`<table><tr><td>a<img src="b"></td><td>c</td></tr></table>`: true, `<table><tr><td><img src="b"></td><td></td></tr></table>`: false,
		"<TD>a</TD><TH>b</TH>": true, "<table><tr><td>a<td>b</table>": true,
	} {
		if got := hasCells(in); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
}
