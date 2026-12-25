package richtext

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// shape writes blocks on one line each: text as it is, a table as
// "rows×columns" and its cells as "row,column+rows+columns:text", with "!"
// for a header and "<", "=" or ">" for how it is aligned.
func shape(blocks []Block) []string {
	var out []string
	for _, b := range blocks {
		switch {
		case b.Image != nil:
			out = append(out, "image")
		case b.Table == nil:
			out = append(out, b.Markup)
		default:
			s := fmt.Sprintf("%d×%d", b.Table.Rows, b.Table.Columns)
			for _, c := range b.Table.Cells {
				s += fmt.Sprintf(" %d,%d+%d+%d%s", c.Row, c.Column, c.RowSpan, c.ColumnSpan, map[float32]string{0: "<", 0.5: "=", 1: ">"}[c.Align])
				if c.Header {
					s += "!"
				}
				s += strings.Join(shape(c.Blocks), "|")
			}
			out = append(out, s)
		}
	}
	return out
}

func TestParseTables(t *testing.T) {
	for _, tt := range []struct {
		name, html string
		want       []string
	}{
		{"plain", `a<table border="1"><tr><td>1</td><td>2</td></tr><tr><td>3</td><td>4</td></tr></table>b`,
			[]string{"a", "2×2 0,0+1+1<1 0,1+1+1<2 1,0+1+1<3 1,1+1+1<4", "b"}},
		{"sections and headers", "<table>\n<thead>\n<tr><th>A</th><th align=\"right\">B</th></tr></thead>\n<tbody><tr><td align=\"center\">1</td><td style=\"color:red; text-align: right\">2</td></tr></tbody></table>",
			[]string{"2×2 0,0+1+1=!A 0,1+1+1>!B 1,0+1+1=1 1,1+1+1><span foreground=\"#ff0000\" alpha=\"100%\">2</span>"}},
		{"formatting and links", `<b><table><tr><td><i>a</i> <a href="https://example.org/">b</a></td><td>c<br/>d</td></tr></table></b>`,
			[]string{`1×2 0,0+1+1<<i>a</i> <a href="https://example.org/">b</a> 0,1+1+1<c` + "\nd"}},
		{"cells over columns", `<table><tr><td colspan="2">a</td><td>b</td></tr><tr><td>c</td><td>d</td><td>e</td></tr></table>`,
			[]string{"2×3 0,0+1+2<a 0,2+1+1<b 1,0+1+1<c 1,1+1+1<d 1,2+1+1<e"}},
		{"cells over rows", `<table><tr><td>a</td><td rowspan="2">b</td><td>c</td></tr><tr><td>d</td><td>e</td></tr><tr><td>f</td></tr></table>`,
			[]string{"3×3 0,0+1+1<a 0,1+2+1<b 0,2+1+1<c 1,0+1+1<d 1,2+1+1<e 2,0+1+1<f"}},
		{"a cell over more rows than there are", `<table><tr><td rowspan="900000000">a</td><td rowspan="x">b</td></tr><tr><td colspan="-1">c</td></tr></table>`,
			[]string{"2×2 0,0+2+1<a 0,1+1+1<b 1,1+1+1<c"}},
		{"a wide cell above a tall one", `<table><tr><td>a</td><td rowspan="2">b</td></tr><tr><td colspan="3">c</td></tr></table>`,
			[]string{"2×2 0,0+1+1<a 0,1+2+1<b 1,0+1+1<c"}},
		{"a table in a cell", `<table><tr><td>a<table><tr><td>b</td></tr><tr><td>c</td></tr></table>d</td><td>e</td></tr></table>`,
			[]string{"1×2 0,0+1+1<a\nb\nc\nd 0,1+1+1<e"}},
		{"ends left out", `<table><tr><td>a<td>b<tr><td>c<td>d</table>e`,
			[]string{"2×2 0,0+1+1<a 0,1+1+1<b 1,0+1+1<c 1,1+1+1<d", "e"}},
		{"cut off", `<table><tr><td>a</td><td>b`, []string{"1×2 0,0+1+1<a 0,1+1+1<b"}},
		{"text outside of the cells", `<table>x<caption>T</caption><tr>y<td>a</td><td>b</td></tr></table>`,
			[]string{"xTy", "1×2 0,0+1+1<a 0,1+1+1<b"}},
		{"cells without a row", `<table><td>a</td><td>b</td></table>`, []string{"1×2 0,0+1+1<a 0,1+1+1<b"}},
		{"one cell", `<table bgcolor="#ff0000"><tr><td>a<p>b</p></td></tr></table>`, []string{"a\nb"}},
		{"nothing in it", `a<table><tr><td></td><td> </td></tr></table>b`, []string{"a", "b"}},
		{"an empty cell", `<table><tr><td></td><td>a</td></tr></table>`, []string{"1×2 0,0+1+1< 0,1+1+1<a"}},
		{"a script in a cell", `<table><tr><td><script>x<td>y</td></script>a</td><td>b</td></tr></table>`,
			[]string{"1×2 0,0+1+1<a 0,1+1+1<b"}},
		{"an image in a cell", `<table><tr><td><img src="data:image/png;base64,iVBORw0KGgo="/></td><td>b</td></tr></table>`,
			[]string{"1×2 0,0+1+1<image 0,1+1+1<b"}},
	} {
		got := shape(Parse(tt.html))
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
	}
}

// A table that is too large is shown as text, with nothing left out.
func TestParseTableLimits(t *testing.T) {
	table := func(rows, columns int) string {
		return "<table>" + strings.Repeat("<tr>"+strings.Repeat("<td>a</td>", columns)+"</tr>", rows) + "</table>"
	}
	for _, tt := range []struct {
		name, html    string
		tables, texts int
	}{
		{"most columns", table(2, MaxTableColumns), 1, 0},
		{"one column more", table(2, MaxTableColumns+1), 0, 2 * (MaxTableColumns + 1)},
		{"a cell over too many columns", `<table><tr><td colspan="51">a</td><td>b</td></tr></table>`, 0, 2},
		{"most cells", table(MaxTableCells/10, 10), 1, 0},
		{"one row more", table(MaxTableCells/10+1, 10), 0, MaxTableCells + 10},
		{"many tables", strings.Repeat(table(50, 10), 3), 2, 500},
	} {
		tables, texts := 0, 0
		for _, b := range Parse(tt.html) {
			if b.Table != nil {
				tables++
			} else {
				texts++
			}
		}
		if tables != tt.tables || texts != tt.texts {
			t.Errorf("%s: %d tables and %d paragraphs, want %d and %d", tt.name, tables, texts, tt.tables, tt.texts)
		}
	}
}

// Images in cells count like the others.
func TestImagesInTables(t *testing.T) {
	img := Block{Image: pngOf(t, 4, 4)}
	cell := Cell{Blocks: []Block{img, img, img, img, img}}
	blocks := []Block{{Markup: "a"}, {Table: &Table{Cells: []Cell{cell, cell}}}}
	if !HasImages(blocks) || HasImages(blocks[:1]) {
		t.Error("HasImages does not look into tables, or finds what is not there")
	}
	if n := len(ShownImages(blocks)); n != maxImagesPerMessage {
		t.Errorf("%d images shown, want %d", n, maxImagesPerMessage)
	}
}
