package richtext

import (
	"encoding/xml"
	"strings"
)

// blockElements start a new line in PlainText, like a paragraph does.
var blockElements = map[string]bool{
	"address": true, "article": true, "aside": true, "audio": true,
	"blockquote": true, "canvas": true, "dd": true, "div": true, "dl": true,
	"fieldset": true, "figcaption": true, "figure": true, "footer": true,
	"form": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true,
	"h6": true, "header": true, "hgroup": true, "hr": true, "li": true, "noscript": true,
	"ol": true, "output": true, "p": true, "pre": true, "section": true,
	"table": true, "tfoot": true, "ul": true, "video": true,
}

// PlainText returns the text of message HTML or of Pango markup: tags are
// dropped, entities decoded, and <br> and the start and end of a block
// element start a new line. A <br> after text right before a block or its
// end leaves an empty line, as Parse shows it.
// Text after markup the decoder cannot read is left out.
func PlainText(markup string) string {
	if markup == "" {
		return ""
	}
	d := xml.NewDecoder(strings.NewReader(markup))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity

	var b strings.Builder
	atBreak := false
	text, broken := false, false // text on this line; a <br> after text since the last block
	block := func() {
		if !atBreak || broken {
			b.WriteByte('\n')
		}
		atBreak, text, broken = true, false, false
	}
	for {
		tok, err := d.Token()
		if err != nil {
			return b.String()
		}
		switch t := tok.(type) {
		case xml.CharData:
			if len(t) > 0 {
				b.Write(t)
				atBreak, text = false, true
			}
		case xml.StartElement:
			if t.Name.Local == "br" {
				b.WriteByte('\n')
				atBreak, text, broken = true, false, text || broken
			} else if blockElements[t.Name.Local] {
				block()
			}
		case xml.EndElement:
			if blockElements[t.Name.Local] {
				block()
			}
		}
	}
}
