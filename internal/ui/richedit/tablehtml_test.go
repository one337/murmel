package richedit

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/ui/richtext"
)

// merged has cells over several rows and columns, header cells, attributes
// and formatting the editor does not know.
const merged = `<table class='x' width="100%"><caption>c</caption><thead><tr bgcolor="#eee"><th>A</th><th colspan="2" align="left">B</th><th>C</th></tr></thead>` + "\n " +
	`<tbody><tr><td rowspan='3' style="color:red">d<br/>e</td><td>f</td><td title="rowspan='9'">g</td><td align="right"><u>1</u></td></tr>` +
	`<tr><td colspan="2" rowspan="2"><table><tr><td>in</td></tr></table></td><td align="right">2</td></tr><tr><td align="right">3</td></tr></tbody></table>`

// grid is what stands at each place of a table, "-" where nothing does.
func grid(t *table) (out [][]string) {
	for row := range t.shape.Rows {
		var line []string
		for column := range t.shape.Columns {
			s := "-"
			if i := t.at(row, column); i >= 0 {
				s = t.cell(i)
			}
			line = append(line, s)
		}
		out = append(out, line)
	}
	return out
}

func gridOf(t *testing.T, s string) [][]string {
	t.Helper()
	if !richtext.WellFormed(s) {
		t.Fatalf("not well-formed: %s", s)
	}
	table := readTable(s)
	if table == nil {
		t.Fatalf("no table: %s", s)
	}
	return grid(table)
}

func sameGrid(a, b [][]string) bool { return slices.EqualFunc(a, b, slices.Equal[[]string]) }

func withoutColumn(g [][]string, column int) (out [][]string) {
	for _, line := range g {
		out = append(out, slices.Delete(slices.Clone(line), column, column+1))
	}
	return out
}

// filled is g without columns at its end that no cell stands in any more, and
// with an empty cell where there is none. It changes g.
func filled(g [][]string) [][]string {
	for len(g) > 0 && len(g[0]) > 0 && !slices.ContainsFunc(g, func(line []string) bool { return line[len(line)-1] != "-" }) {
		g = withoutColumn(g, len(g[0])-1)
	}
	for _, line := range g {
		for i, s := range line {
			if s == "-" {
				line[i] = "" // it may have got an empty cell
			}
		}
	}
	return g
}

// withoutRow is a copy of g without row.
func withoutRow(g [][]string, row int) (out [][]string) {
	for i, line := range g {
		if i != row {
			out = append(out, slices.Clone(line))
		}
	}
	return out
}

// numbered gives every cell its own text, so that each place shows which
// cell it has.
func numbered(t *table) *table {
	for i := range t.cells {
		t = readTable(t.setCell(i, fmt.Sprintf("n%d", i)))
	}
	return t
}

// checkChanges inserts and deletes every row and column of the table s:
// what else is in it keeps its place next to the others.
func checkChanges(t *testing.T, s string) {
	t.Helper()
	table := numbered(readTable(s))
	before := grid(table)
	for at := range table.shape.Rows + 1 {
		if changed, ok := table.insertRow(at); ok {
			g := gridOf(t, changed)
			if len(g) != len(before)+1 || !sameGrid(slices.Delete(slices.Clone(g), at, at+1), before) {
				t.Errorf("row before %d of\n%s\nis\n%s", at, table.html, changed)
			}
		}
	}
	for at := range table.shape.Columns + 1 {
		if changed, ok := table.insertColumn(at); ok {
			g := gridOf(t, changed)
			if len(g[0]) != len(before[0])+1 || !sameGrid(withoutColumn(g, at), before) {
				t.Errorf("column before %d of\n%s\nis\n%s", at, table.html, changed)
			}
		}
	}
}

func checkDeletes(t *testing.T, s string) {
	t.Helper()
	table := numbered(readTable(s))
	before := grid(table)
	for row := range table.shape.Rows {
		if changed := table.deleteRow(row); changed != "" && !sameGrid(filled(gridOf(t, changed)), filled(withoutRow(before, row))) {
			t.Errorf("without row %d\n%s\nis\n%s", row, table.html, changed)
		}
	}
	for column := range table.shape.Columns {
		if changed := table.deleteColumn(column); changed != "" && !sameGrid(filled(gridOf(t, changed)), filled(withoutColumn(before, column))) {
			t.Errorf("without column %d\n%s\nis\n%s", column, table.html, changed)
		}
	}
}

func TestTableRowsAndColumns(t *testing.T) {
	for _, s := range []string{newTable(3, 3), merged} {
		checkChanges(t, s)
		checkDeletes(t, s)
	}
}

// Only the cell written changes, every other byte stays.
func TestTableSetCell(t *testing.T) {
	table := readTable(merged)
	if table.html != merged {
		t.Fatalf("reading changed it: %s", table.html)
	}
	for i := range table.cells {
		before, after := merged[:table.cells[i].inner.from], merged[table.cells[i].inner.to:]
		if got := table.setCell(i, "<b>new</b>"); got != before+"<b>new</b>"+after {
			t.Errorf("cell %d: %s", i, got)
		}
	}
}

func TestTableInsertedCells(t *testing.T) {
	const plain = `<table><tr><th>A</th><th align="right">B</th></tr><tr><th>x</th><td align="right">1</td></tr></table>`
	for _, c := range []struct {
		what, got, want string
	}{
		{"below the header", first(readTable(plain).insertRow(1)), `<tr><td></td><td align="right"></td></tr>`},
		{"below a row with a header cell", first(readTable(plain).insertRow(2)), `<tr><th></th><td align="right"></td></tr>`},
	} {
		if !strings.Contains(c.got, c.want) {
			t.Errorf("%s: %s", c.what, c.got)
		}
	}
	if got, want := first(readTable(plain).insertColumn(1)), `<table><tr><th>A</th><th></th><th align="right">B</th></tr><tr><th>x</th><td></td><td align="right">1</td></tr></table>`; got != want {
		t.Errorf("column: %s", got)
	}
}

func first(s string, _ bool) string { return s }

// The last row or column takes the table with it, and one that is as large
// as Murmel shows them gets no larger.
func TestTableLimits(t *testing.T) {
	if got := readTable(newTable(1, 3)).deleteRow(0); got != "" {
		t.Errorf("the only row: %q", got)
	}
	if got := readTable(newTable(3, 1)).deleteColumn(0); got != "" {
		t.Errorf("the only column: %q", got)
	}
	wide := readTable(newTable(2, richtext.MaxTableColumns))
	if _, ok := wide.insertColumn(0); ok {
		t.Error("too many columns")
	}
	many := readTable(newTable(richtext.MaxTableCells/10, 10))
	if _, ok := many.insertRow(0); ok {
		t.Error("too many cells by a row")
	}
	if _, ok := many.insertColumn(0); ok {
		t.Error("too many cells by a column")
	}
}

// Cells and rows without an end tag can be written into, and cells said to
// be larger than there is room for do not grow with the table.
func TestTableReadsOddCells(t *testing.T) {
	odd := readTable(`<table><tr><td rowspan="9">a</td><td/><td colspan="1">c</td></tr><tr/></table>`)
	want := `<table><tr><td rowspan="2">a</td><td></td><td colspan="1">c</td></tr><tr></tr></table>`
	if odd == nil || odd.html != want {
		t.Fatalf("read as %+v", odd)
	}
	checkChanges(t, want)
	for _, s := range []string{"", "text", "<p>a</p>", "<table></table>", "<table><td>a</td></table>", "<table><tr><td>a</td></tr><td>b</td></table>"} {
		if readTable(s) != nil {
			t.Errorf("%q can be changed", s)
		}
	}
}

func TestCellHTML(t *testing.T) {
	for _, c := range []struct {
		lines []Line
		want  string
	}{
		{nil, ""},
		{[]Line{{Runs: []Run{{Text: "a<"}}}}, "a&lt;"},
		{[]Line{{Runs: []Run{{Text: "a", Format: Format{Bold: true}}}}, {}, {Runs: []Run{{Text: "b"}}}}, "<b>a</b><br/><br/>b"},
		{[]Line{{Runs: []Run{{Text: "a"}}}, {Kind: ItemLine, Runs: []Run{{Text: "b"}}}}, "<p>a</p><ul><li>b</li></ul>"},
	} {
		if got := cellHTML(c.lines); got != c.want {
			t.Errorf("%+v: %s", c.lines, got)
		}
	}
}

// Whatever a table from others looks like: changing it leaves the rest in
// its place.
func FuzzTableChanges(f *testing.F) {
	f.Add(merged)
	f.Add(newTable(2, 2))
	f.Add(`<table><tr></tr><tr><td rowspan="2"title="x">a</td></tr><tr><td>b</td></tr></table>`)
	f.Add(`<table><tr><td rowspan="2">a</td><td colspan="3">b</td></tr><tr><td>c</td><td rowspan="0">d</td></tr><tr/></table>`)
	f.Add(`<table><tr><td>a</td><td rowspan="2">b</td></tr><tr></tr></table>`)
	f.Add("<table>0<hr></table>")
	f.Fuzz(func(t *testing.T, s string) {
		s = richtext.Tidy(s)
		table := readTable(s)
		if table == nil || len(table.cells) > 60 || table.shape.Columns > 12 {
			return
		}
		checkChanges(t, table.html)
		checkDeletes(t, table.html)
	})
}
