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
		`<ul><li>Kein Spam</li><li><b>Fragen</b> an Admins</li></ul><p><span style="color:red">Rot</span> <u>ist</u> <font face="Serif">da</font><br>zweite Zeile</p>` +
		`<a href="javascript:alert(1)">böse</a>`
	got := Parse(in)
	want := []Line{
		{Kind: HeadingLine, Runs: []Run{{Text: "Willkommen in der Lobby"}}},
		// A collapsed space stays in the element it was written in.
		{Runs: []Run{{Text: "Hier "}, {Text: "bitte", Format: Format{Bold: true}}, {Text: " die "}, {Text: "Regeln", Format: Format{Italic: true}},
			{Text: " und "}, {Text: "Infos", Link: "https://example.org"}, {Text: "."}}},
		{Kind: ItemLine, Runs: []Run{{Text: "Kein Spam"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "Fragen", Format: Format{Bold: true}}, {Text: " an Admins"}}},
		{Runs: []Run{{Text: "Rot", Format: Format{Color: "#ff0000"}}, {Text: " "}, {Text: "ist", Format: Format{Underline: true}}, {Text: " da"}}},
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
		{Runs: []Run{{Text: "fett ", Format: Format{Bold: true}}, {Text: "und "}, {Text: "beides", Link: "https://a.b/?x=1&y=2", Format: Format{Bold: true, Italic: true}}}},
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
		`<p><u>unter</u> <s>durch</s> <span style="color:#ff0000">rot</span> <a href="https://example.org/w">Wiki</a> <b>fett</b></p>`,
	} {
		if got := HTML(Parse(in)); got != in {
			t.Errorf("%s\n saved as %s", in, got)
		}
	}
}

// Empty lines stay when a description is read and written again, those
// Murmel wrote and those of other clients. The image is written as it was.
func TestEmptyLinesRoundTrip(t *testing.T) {
	const (
		img   = `<img src="https://example.org/a.png"/>`
		blank = "<p><br/></p>"
		qt    = `<p style="-qt-paragraph-type:empty; margin-top:12px"><br/></p>`
	)
	for _, c := range []struct{ name, in, want string }{
		{"own form", "<p>a</p>" + blank + "<p>b</p>", "<p>a</p>" + blank + "<p>b</p>"},
		{"a bare br, as 0.8.0 wrote it", "<p>a</p><br/><p>b</p>", "<p>a</p>" + blank + "<p>b</p>"},
		{"two empty lines", "<p>a</p><br/><br/><p>b</p>", "<p>a</p>" + blank + blank + "<p>b</p>"},
		{"Qt's empty paragraph", "a\n" + qt + "\n<p>b</p>", "<p>a</p>" + blank + "<p>b</p>"},
		{"a paragraph with a space", "<p>a</p><p>&nbsp;</p><p>b</p>", "<p>a</p>" + blank + "<p>b</p>"},
		{"lines of text", "a<br/>b<br/><br/>c", "<p>a</p><p>b</p>" + blank + "<p>c</p>"},
		{"br before a list", "a<br/>\n<ul><li>b</li></ul><br/>c", "<p>a</p>" + blank + "<ul><li>b</li></ul>" + blank + "<p>c</p>"},
		{"two br before a list", "a<br/><br/><ul><li>b</li></ul>", "<p>a</p>" + blank + blank + "<ul><li>b</li></ul>"},
		{"no empty line before a list", "a<ul><li>b</li></ul>c", "<p>a</p><ul><li>b</li></ul><p>c</p>"},
		{"text after a br before a list", "a<br/>b<ul><li>c</li></ul>", "<p>a</p><p>b</p><ul><li>c</li></ul>"},
		{"an image after a br before a paragraph", "a<br/>" + img + "<p>b</p>", "<p>a</p>" + img + "<p>b</p>"},
		{"br at the end of a paragraph", "<p>a<br/></p><p>b</p>", "<p>a</p>" + blank + "<p>b</p>"},
		{"after a heading", "<h2>a</h2><br/><p>b</p>", "<h2>a</h2>" + blank + "<p>b</p>"},
		{"br after an image ends its line", img + "<br/>a", img + "<p>a</p>"},
		{"empty line after an image", img + "<br/><br/>a", img + blank + "<p>a</p>"},
		{"empty line between images", img + blank + img, img + blank + img},
		{"br between images", img + "<br/>" + img, img + img},
		{"br before an image", "a<br/>" + img, "<p>a</p>" + img},
		{"a list stays one list", "<ul><li>a<br/></li><li>b<br/><br/>c</li></ul>", "<ul><li>a</li><li>b<br/><br/>c</li></ul>"},
		{"line breaks in an item", "<ul><li><b>a</b><br>\n b <a href=\"https://a.b\">c<br/>d</a></li></ul>", `<ul><li><b>a</b><br/>b <a href="https://a.b">c<br/>d</a></li></ul>`},
		{"none at an item's ends", "<ul><li><br/>a<br/><br/></li></ul><p>b</p>", "<ul><li>a</li></ul><p>b</p>"},
		{"none at the ends", "<br/><p>a</p><br/><br/>", "<p>a</p>"},
		{"empty elements are no lines", "<p>a</p><p></p><div> </div><p>b</p>", "<p>a</p><p>b</p>"},
	} {
		got := HTML(Parse(c.in))
		if got != c.want {
			t.Errorf("%s: %s\n saved as %s\n want     %s", c.name, c.in, got, c.want)
		}
		if again := HTML(Parse(got)); again != got {
			t.Errorf("%s: saved again as %s, want %s", c.name, again, got)
		}
	}
}
