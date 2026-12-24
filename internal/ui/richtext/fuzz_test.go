package richtext

import (
	"bytes"
	"image"
	"strings"
	"testing"
)

// FuzzParse feeds arbitrary markup to Parse and PlainText. Neither may
// panic, what they read must be well-formed, every link must be one a click
// may open and every markup one that can be read again.
func FuzzParse(f *testing.F) {
	f.Add(`<p>a<b>b</b><a href="https://example.org">link</a><br/><img src="data:image/png;base64,iVBORw0KGgo="/></p>`)
	f.Add(`<i><u>unclosed <a href="javascript:x">x</a>`)
	f.Add(`<table><tr><th colspan="2">a</th></tr><tr><td rowspan="9">b<table><tr><td>c</td></tr></table></td>d<td>e</table>`)
	f.Add("plain &amp; text\n<script>x</script>")
	f.Add(`a < b</i><!-- x -- y --><a href=javascript:x>c</a href><p a="1" a=2>d<p>`)
	f.Add(`<b>a<hr>b<table><tr><td>c<hr/></td><td>d</td></tr></table>`)
	f.Add("<!DOCTYPE html><?xml version=\"1.0\" encoding=\"latin1\"?>a\x01<o:p>b</o:p>]]><![CDATA[c]]><!x<>")
	f.Fuzz(func(t *testing.T, s string) {
		tidy := Tidy(s)
		if !WellFormed(tidy) {
			t.Fatalf("%q repaired as %q: not well-formed", s, tidy)
		}
		eachBlock(Parse(s), func(b Block) {
			if !WellFormed(b.Markup) {
				t.Fatalf("%q: markup %q is not well-formed", s, b.Markup)
			}
			for _, l := range b.Links {
				if !SafeLink(l.Href) {
					t.Fatalf("%q: link to %q", s, l.Href)
				}
			}
		})
		if text := PlainText(s) + Preview(s); strings.ContainsAny(text, cellEnd+rowEnd) {
			t.Fatalf("%q: marks of a table in the text %q", s, text)
		}
	})
}

// FuzzCheckImage checks that every image CheckImage accepts decodes as an
// image of at most maxSide pixels per side.
func FuzzCheckImage(f *testing.F) {
	f.Add(pngOf(f, 40, 30), uint16(64))
	f.Add(pngOf(f, 40, 30), uint16(39))
	f.Add(webpHeader(40, 30), uint16(MaxImageSide))
	f.Add([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), uint16(1))
	f.Add([]byte("\xff\xd8\xff\xc0\x00\x11\x08\x00\x01\x00\x01\x03\x01\x11\x00\x02\x11\x00\x03\x11\x00"), uint16(2))
	f.Fuzz(func(t *testing.T, data []byte, maxSide uint16) {
		if !CheckImage(data, int(maxSide)) {
			return
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("accepted image does not decode: %v", err)
		}
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > int(maxSide) || cfg.Height > int(maxSide) {
			t.Fatalf("accepted %d×%d image with limit %d", cfg.Width, cfg.Height, maxSide)
		}
	})
}
