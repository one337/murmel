package richtext

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestLists(t *testing.T) {
	for in, want := range map[string]string{
		// Numbers, letters and bullets.
		`<ol><li>x</li><li>y</li></ol>`:                                                                     ">1. x|>2. y",
		`<ol start="9"><li>x</li><li>y</li><li value="3">z</li><li>a</li></ol>`:                             ">9. x|>10. y|>3. z|>4. a",
		`<ol start="0"><li>x</li></ol><ol type="a" start="-1"><li>x</li></ol>`:                              ">0. x|>-1. x",
		`<ol start="99999999999999999999"><li>x</li></ol><ol start="2000000000"><li>x</li></ol>`:            ">1. x|>1000000000. x",
		`<ol type="a" start="26"><li>x</li><li>y</li></ol><ol type="A" start="703"><li>x</li></ol>`:         ">z. x|>aa. y|>AAA. x",
		`<ol type="i" start="1994"><li>x</li></ol><ol type="I" start="4"><li>x</li></ol>`:                   ">mcmxciv. x|>IV. x",
		`<ol type="i" start="4000"><li>x</li></ol>`:                                                         ">4000. x",
		`<ul type="square"><li>x</li><li type="circle">y</li></ul>`:                                         ">▪ x|>◦ y",
		`<ol style="list-style-type: lower-latin"><li>x</li><li style="list-style:none inside">y</li></ol>`: ">a. x|> y",
		`<ul type="nonsense"><li>x</li></ul>`:                                                               ">• x",
		// Lists in lists, in the item or after it.
		`<ol><li>x<ol><li>y</li></ol>z</li><li>a</li></ol>`:                                      ">1. x|>>1. y|> z|>2. a",
		`<ul><li>x</li><ul><li>y</li><ul><li>z</li><ul><li>a</li></ul></ul></ul><li>b</li></ul>`: ">• x|>>◦ y|>>>▪ z|>>>>▪ a|>• b",
		`<ul><li>x</li></ul><ul style="-qt-list-indent: 2;"><li>y</li></ul>`:                     ">• x|>>◦ y",
		`<ul style="margin:0; -qt-list-indent: 1;"><li style="margin:0">x</li></ul>`:             ">• x",
		`<ul style="-qt-list-indent: 999999999"><li>x</li></ul>`:                                 strings.Repeat(">", 100) + "▪ x",
		`<ul><li><ul><li>x</li></ul></li></ul>`:                                                  ">• |>>◦ x",
		// Without a list, without items, without text.
		`<li>x</li>y`: ">• x|> y", `<ul>x</ul>y`: "> x|y", `<ol><li></li><li>x</li></ol>`: ">1. |>2. x", `</ul></li>x`: "x", `<ul></ul>x`: "x",
		// Formatting goes on, and text after the list is outside of it.
		`<b>x<ul><li>y</li></ul>z</b>`: "<b>x</b>|>• <b>y</b>|<b>z</b>",
		`<ul><li>x<table><tr><td>a</td><td><ol><li>b</li></ol></td></tr></table></li></ul>`: ">• x|> [a][>1. b]",
		`<ul><li><table><tr><td>a</td></tr></table></li></ul>`:                              ">• a",
	} {
		if got := outline(Parse(in)); got != want {
			t.Errorf("%s:\n got %q\nwant %q", in, got, want)
		}
	}
}

// The markers of a list take the place the longest of them needs.
func TestMarkerWidth(t *testing.T) {
	blocks := Parse(`<ol start="99"><li>a</li><li>b<ul><li>c</li></ul></li></ol>`)
	if got := []int{blocks[0].List.Chars, blocks[1].List.Chars, blocks[2].List.Chars}; !slices.Equal(got, []int{4, 4, 1}) {
		t.Errorf("widths %v", got)
	}
}

// Of very many items the last ones share one text; nothing is lost.
func TestManyItems(t *testing.T) {
	var b strings.Builder
	b.WriteString("<ol>")
	for i := range 3 * maxItems {
		b.WriteString("<li>x" + strconv.Itoa(i+1) + "</li>")
	}
	blocks := Parse(b.String() + "</ol><ul><li>y<ul><li>z</li></ul></li></ul>end")
	if len(blocks) != maxItems+1 {
		t.Fatalf("%d blocks, want %d", len(blocks), maxItems+1)
	}
	if last := blocks[maxItems-1]; last.Marker != "500." || last.Markup != "x500" {
		t.Errorf("the last item of its own: %q %q", last.Marker, last.Markup)
	}
	rest := strings.Split(blocks[maxItems].Markup, "\n")
	if blocks[maxItems].List != nil || len(rest) != 2*maxItems+3 || rest[0] != "501. x501" ||
		!slices.Equal(rest[2*maxItems-1:], []string{"1500. x1500", "• y", "\u2003◦ z", "end"}) {
		t.Errorf("the rest: %d lines, %q … %q", len(rest), rest[0], rest[len(rest)-4:])
	}
}

// Nor do many lists with one item each get more rows.
func TestManyLists(t *testing.T) {
	if n := len(Parse(strings.Repeat("<ul><li>x</li></ul>", 3*maxItems))); n != maxItems+1 {
		t.Errorf("%d blocks, want %d", n, maxItems+1)
	}
	// Those in the cells of a table count, too.
	cell := "<td>" + strings.Repeat("<ul><li>x</li></ul>", maxItems) + "</td>"
	n := 0
	eachBlock(Parse("<table><tr>"+cell+cell+"</tr></table>"), func(b Block) {
		if b.List != nil {
			n++
		}
	})
	if n != maxItems {
		t.Errorf("%d items of their own in a table, want %d", n, maxItems)
	}
}

// The text of a cell has the markers of the lists in it.
func TestCellTextHasMarkers(t *testing.T) {
	blocks := Parse(`<table><tr><td>a<ol><li>b</li><li>c</li></ol></td><td>d</td></tr></table>`)
	if got := blocks[0].Table.Text(); got != "a 1. b 2. c, d" {
		t.Errorf("%q", got)
	}
}
