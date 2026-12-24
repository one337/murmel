package richtext

import (
	"strings"
	"testing"
)

func TestPlainTextStripsTagsAndEntities(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"empty", "", ""},
		{"plain untouched", "hello world", "hello world"},
		{"bold", "<b>BOLD</b>", "BOLD"},
		{
			"htmlstrip scenario message",
			"<b>BOLD</b><img src='http://localhost/x.png'>plain",
			"BOLDplain",
		},
		{
			"image with attributes and nested entities",
			`<a href="http://evil/&amp;">link</a><img alt="x&gt;y" src="http://localhost/e.png"/>tail`,
			"linktail",
		},
		{"entities decoded", "&amp;&lt;&gt;&quot;", "&<>\""},
		{"italic and underline stripped", "<i>it</i> <u>un</u>", "it un"},
		{"span with style stripped", `<span style="color:red">r</span>`, "r"},
		{"br becomes newline", "a<br>b", "a\nb"},
		{"paragraph becomes newline", "<p>a</p><p>b</p>", "\na\nb\n"},
		{"text after a block starts a new line", "<p>a</p>b", "\na\nb"},
		{"text after a quote starts a new line", "<blockquote>q</blockquote>r", "\nq\nr"},
		{"list items are lines", "bring:<ul><li>a</li><li><b>b</b></li></ul>c", "bring:\na\nb\nc"},
		{"br before a list leaves an empty line", "a<br/><ul><li>b</li></ul>", "a\n\nb\n"},
		{"two br before a list", "a<br/><br/><ul><li>b</li></ul>", "a\n\n\nb\n"},
		{"text after a br before a list", "a<br/>b<ul><li>c</li></ul>", "a\nb\nc\n"},
		{"br at the end of a paragraph", "<p>a<br/></p><p>b</p>", "\na\n\nb\n"},
		{"br between lists", "<ul><li>a</li></ul><br/><ul><li>b</li></ul>", "\na\n\nb\n"},
		{"unclosed tag tolerated", "<b>bold", "bold"},
		// Tag stripped, inner text survives as INERT characters: rows
		// render via SetText on markup-disabled labels, so "alert(1)"
		// cannot execute or style anything.
		{"script tag stripped, content inert", "x<script>alert(1)</script>y", "xalert(1)y"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PlainText(tc.in); got != tc.want {
				t.Fatalf("PlainText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestPlainTextDropsImageOnlyMessage: a message that is ONLY an <img> must
// sanitize to the empty string - there is no text left to render and no URL
// is ever handed to a widget.
func TestPlainTextDropsImageOnlyMessage(t *testing.T) {
	got := PlainText(`<img src="http://localhost/x.png" width="1" height="1">`)
	if got != "" {
		t.Fatalf("image-only message sanitized to %q, want empty", got)
	}
}

// TestPlainTextRTLEmojiRoundtrip: bidirectional text and astral-plane
// codepoints must survive sanitization byte-identically.
func TestPlainTextRTLEmojiRoundtrip(t *testing.T) {
	const in = "مرحبا 🌍 <b>bold</b> שלום 👨‍👩‍👧‍👦"
	const want = "مرحبا 🌍 bold שלום 👨‍👩‍👧‍👦"
	if got := PlainText(in); got != want {
		t.Fatalf("PlainText RTL/emoji = %q, want %q", got, want)
	}
}

// TestPlainTextDecodesEntitiesToInertText: entity-encoded angle brackets
// decode to literal characters ("<b>" from "&lt;b&gt;"). This is safe by
// construction: chat rows render via SetText on markup-disabled labels
// (grep-verified: no SetMarkup/SetUseMarkup(true) anywhere in chat/), so
// decoded text is never interpreted as markup.
func TestPlainTextDecodesEntitiesToInertText(t *testing.T) {
	if got := PlainText("&lt;b&gt;"); got != "<b>" {
		t.Fatalf("PlainText(\"&lt;b&gt;\") = %q, want %q", got, "<b>")
	}
	// Raw tags never survive as tags - only their inner text does.
	inputs := []string{
		"<b>", "</b>", "<img src=x>", "<<b>nested</b>>",
		"<foo bar='<b>'>text</foo>",
	}
	for _, in := range inputs {
		if got := PlainText(in); strings.Contains(got, "<b>") || strings.Contains(got, "<img") {
			t.Fatalf("PlainText(%q) = %q retains markup", in, got)
		}
	}
}

// Cells and rows of a table stay apart, in the text and in the preview.
func TestPlainTextOfTables(t *testing.T) {
	for _, tt := range []struct{ name, html, plain, preview string }{
		{"rows", `<table><tr><th>Day</th><th>Time</th></tr><tr><td>Friday</td><td>8 pm</td></tr></table>`,
			"\nDay\tTime\nFriday\t8 pm\n", "Day | Time\nFriday | 8 pm"},
		{"text around", `Dates:<table><tr><td>a</td><td>b</td></tr></table>See you`,
			"Dates:\na\tb\nSee you", "Dates:\na | b\nSee you"},
		{"spaces between the tags", "<p>x</p>\n<table>\n <tr>\n  <td>a</td>\n  <td>b</td>\n </tr>\n <tr>\n  <td>c</td></tr>\n</table>",
			"\nx\n\n\na\tb\nc\n", "x\na | b\nc"},
		{"empty cells", `<table><tr><td></td><td>a</td><td></td></tr><tr><td></td><td></td><td>b</td></tr></table>`,
			"\n\ta\t\n\t\tb\n", " | a | \n |  | b"},
		{"paragraphs and lists in cells", `<table><tr><td><p>a</p><p>b</p></td><td>c<br/>d<ul><li>e</li><li>f</li></ul></td></tr></table>`,
			"\na b\tc d e f\n", "a b | c d e f"},
		{"formatting", `<table><tr><td><b>a</b>b</td><td><a href="https://example.org/">c</a></td></tr></table>`,
			"\nab\tc\n", "ab | c"},
		{"a table in a cell", `<table><tr><td>a<table><tr><td>b</td><td>c</td></tr><tr><td>d</td></tr></table></td><td>e</td></tr><tr><td>f</td></tr></table>g`,
			"\na b c d\te\nf\ng", "a b c d | e\nf\ng"},
		{"a frame around text", `<table><tr><td><p>a</p><p>b</p></td></tr></table>`, "\na\nb\n", "a b"},
		{"a frame around a table", `<table><tr><td><table><tr><td>a</td><td>b</td></tr></table></td></tr></table>`, "\na\tb\n", "a | b"},
		{"caption and sections", `<table><caption>Plan</caption><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td>c</td><td>d</td></tr></tbody></table>`,
			"\nPlan\na\tb\nc\td\n", "Plan\na | b\nc | d"},
		{"text before a cell without a row", `<table>Plan<td>a<td>b</table>`, "\nPlan\na\tb\n", "Plan\na | b"},
		{"empty rows", `<table><tr><td></td><td></td></tr><tr><td>a</td><td>b</td></tr></table>`, "\n\t\na\tb\n", "a | b"},
		{"ends left out", `<TABLE><TR><TD>a<TD>b<TR><TD>c<TD>d</TABLE>e`, "\na\tb\nc\td\ne", "a | b\nc | d\ne"},
		{"two tables", `<table><tr><td>a</td><td>b</td></tr></table><table><tr><td>c</td><td>d</td></tr></table>`,
			"\na\tb\nc\td\n", "a | b\nc | d"},
		{"separators as characters", "a\x1fb\x1ec<b>d</b>", "abcd", "abcd"},
		{"no table", "<p>a\tb</p><p>c</p>", "\na\tb\nc\n", "a b c"},
	} {
		if got := PlainText(tt.html); got != tt.plain {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.plain)
		}
		if got := Preview(tt.html); got != tt.preview {
			t.Errorf("%s: preview %q, want %q", tt.name, got, tt.preview)
		}
	}
}
