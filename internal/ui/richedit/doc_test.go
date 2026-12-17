package richedit

import (
	"encoding/base64"
	"encoding/xml"
	"html"
	"io"
	"reflect"
	"strings"
	"testing"
)

// png1x1 is a minimal PNG file.
var png1x1 = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")

func TestParse(t *testing.T) {
	in := `<h2>Willkommen   in der Lobby</h2><p>Hier <b>bitte</b> die <i>Regeln</i> und <a href="https://example.org">Infos</a>.</p>` +
		`<ul><li>Kein Spam</li><li><b>Fragen</b> an Admins</li></ul><p><span style="color:red">Rot</span> <u>ist</u> weg<br>zweite Zeile</p>` +
		`<a href="javascript:alert(1)">böse</a>`
	got := Parse(in)
	want := []Line{
		{Kind: HeadingLine, Runs: []Run{{Text: "Willkommen in der Lobby"}}},
		// A collapsed space stays in the element it was written in.
		{Runs: []Run{{Text: "Hier "}, {Text: "bitte", Bold: true}, {Text: " die "}, {Text: "Regeln", Italic: true},
			{Text: " und "}, {Text: "Infos", Link: "https://example.org"}, {Text: "."}}},
		{Kind: ItemLine, Runs: []Run{{Text: "Kein Spam"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "Fragen", Bold: true}, {Text: " an Admins"}}},
		{Runs: []Run{{Text: "Rot ist weg"}}},
		{Runs: []Run{{Text: "zweite Zeile"}}},
		{Runs: []Run{{Text: "böse"}}}, // unsafe link dropped, text kept
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parse:\n got %+v\nwant %+v", got, want)
	}
}

func TestRoundTripIsXML(t *testing.T) {
	lines := []Line{
		{Kind: ImageLine, Image: png1x1},
		{Kind: HeadingLine, Runs: []Run{{Text: "Titel & <Mehr>"}}},
		{Runs: []Run{{Text: "fett ", Bold: true}, {Text: "und "}, {Text: "beides", Bold: true, Italic: true, Link: "https://a.b/?x=1&y=2"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei"}}},
		{Runs: []Run{{Text: "Ende"}}},
	}
	out := HTML(lines)
	if !strings.HasPrefix(out, `<img src="data:image/png;base64,`) {
		t.Errorf("image first: %.60s", out)
	}
	d := xml.NewDecoder(strings.NewReader("<root>" + out + "</root>"))
	for {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("not well-formed XML: %v\n%s", err, out)
		}
	}
	// Read back, the image carries its attributes; written again, the
	// text is the same.
	back := Parse(out)
	if len(back) == 0 || len(back[0].Attrs) != 1 || back[0].Attrs[0].Name != "src" {
		t.Fatalf("image read back without its src attribute: %+v", back)
	}
	back[0].Attrs = nil
	if !reflect.DeepEqual(back, lines) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", back, lines)
	}
	if again := HTML(Parse(out)); again != out {
		t.Fatalf("written again:\n got %s\nwant %s", again, out)
	}
}

// Images read from HTML are written back with all their attributes and
// their src unchanged, whether Murmel can read them or not: a picture on
// the web, an unreadable data image, a readable one in an encoding Murmel
// would not write itself. An image without src is dropped.
func TestImagesKeepTheirAttributes(t *testing.T) {
	wrapped := "data:image/jpg;base64," + base64.StdEncoding.EncodeToString(png1x1)[:20] + "\n" + base64.StdEncoding.EncodeToString(png1x1)[20:]
	imgs := []struct{ name, html, src string }{
		{"web", `<img src="https://example.org/a.png?x=1&amp;y=2" alt="Karte" width="64" height="32" class="x"/>`, "https://example.org/a.png?x=1&y=2"},
		{"unknown format", `<img alt="Logo" src="data:image/webp;base64,UklGRhIAAABXRUJQVlA4"/>`, "data:image/webp;base64,UklGRhIAAABXRUJQVlA4"},
		{"broken base64", `<img src='data:image/png;base64,@@@'>`, "data:image/png;base64,@@@"},
		{"other encoding", `<IMG SRC="` + wrapped + `" title="t">`, wrapped},
	}
	for _, c := range imgs {
		t.Run(c.name, func(t *testing.T) {
			in := "<p>vorher</p>" + c.html + "<p>nachher</p>"
			lines := Parse(in)
			if len(lines) != 3 || lines[1].Kind != ImageLine {
				t.Fatalf("parsed %+v; want paragraph, image, paragraph", lines)
			}
			out := HTML(lines)
			if !strings.Contains(out, `="`+html.EscapeString(c.src)+`"`) {
				t.Errorf("src not written back unchanged:\n%s", out)
			}
			back := Parse(out)
			if len(back) != 3 || !reflect.DeepEqual(back[1].Attrs, lines[1].Attrs) {
				t.Errorf("attributes changed:\n got %+v\nwant %+v", back, lines[1].Attrs)
			}
		})
	}
	if got := Parse(`<p>a</p><img src=""/><img alt="x"/><p>b</p>`); len(got) != 2 {
		t.Errorf("images without src: %+v; want them dropped", got)
	}
}

func TestParsePlainText(t *testing.T) {
	got := Parse("Zeile eins\nZeile zwei\n")
	if len(got) != 2 || got[1].Runs[0].Text != "Zeile zwei" {
		t.Fatalf("got %+v", got)
	}
}

// Headings keep their level from HTML: h1 and h3–h6 are written back as
// they came; h2, the level Murmel gives a heading, needs no mark.
func TestHeadingLevelsRoundTrip(t *testing.T) {
	for _, c := range []struct {
		in    string
		level int
		out   string
	}{
		{"<h1>Eins</h1>", 1, "<h1>Eins</h1>"},
		{"<h2>Zwei</h2>", 0, "<h2>Zwei</h2>"},
		{"<H3>Drei</H3>", 3, "<h3>Drei</h3>"},
		{"<h6>Sechs</h6>", 6, "<h6>Sechs</h6>"},
	} {
		lines := Parse(c.in)
		if len(lines) != 1 || lines[0].Kind != HeadingLine || lines[0].Level != c.level {
			t.Errorf("%s: read %+v, want one heading of level %d", c.in, lines, c.level)
			continue
		}
		if got := HTML(lines); got != c.out {
			t.Errorf("%s: written %s, want %s", c.in, got, c.out)
		}
	}
	// A level outside 1–6 (not from HTML) is written as h2.
	if got := HTML([]Line{{Kind: HeadingLine, Level: 9, Runs: []Run{{Text: "x"}}}}); got != "<h2>x</h2>" {
		t.Errorf("level 9 written %s, want <h2>x</h2>", got)
	}
}

// Spaces next to a link, bold or italic text stay where the HTML has
// them, inside or outside the element: saving a description written
// elsewhere does not move them.
func TestSpacesStayInTheirElement(t *testing.T) {
	for _, in := range []string{
		`<p>Regeln im <a href="https://example.org/w">Wiki</a> lesen.</p>`,
		`<p>Regeln im <a href="https://example.org/w">Wiki </a>lesen.</p>`,
		`<p>Regeln im<a href="https://example.org/w"> Wiki</a> lesen.</p>`,
		`<p><b>fett</b> normal <i>kursiv</i> ende</p>`,
		`<p><b>fett </b>normal<i> kursiv</i></p>`,
	} {
		if got := HTML(Parse(in)); got != in {
			t.Errorf("%s\n saved as %s", in, got)
		}
	}
}
