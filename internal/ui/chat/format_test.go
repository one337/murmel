package chat

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/richedit"
	"github.com/one337/murmel/internal/ui/richtext"
)

func TestSpansToHTML(t *testing.T) {
	for _, tt := range []struct {
		name  string
		spans []span
		want  string
	}{
		{"plain escaped", []span{{text: "a < b & c"}}, "a &lt; b &amp; c"},
		{"newline", []span{{text: "one\ntwo"}}, "one<br/>two"},
		{"bold run", []span{{text: "hi "}, {text: "there", format: richedit.Format{Bold: true}}, {text: "!"}}, "hi <b>there</b>!"},
		{"merge", []span{{text: "a", format: richedit.Format{Bold: true}}, {text: "b", format: richedit.Format{Bold: true}}}, "<b>ab</b>"},
		{"nested", []span{{text: "x", format: richedit.Format{Bold: true, Italic: true}}, {text: "y", format: richedit.Format{Italic: true}}}, "<b><i>x</i></b><i>y</i>"},
		{"markup stays text", []span{{text: "<b>no</b>"}}, "&lt;b&gt;no&lt;/b&gt;"},
		{"links", []span{{text: "see https://example.org/?a=1&b=2, or mumble://example.net/Lobby."}},
			`see <a href="https://example.org/?a=1&amp;b=2">https://example.org/?a=1&amp;b=2</a>, or <a href="mumble://example.net/Lobby">mumble://example.net/Lobby</a>.`},
		{"bold link", []span{{text: "go ", format: richedit.Format{Bold: true}}, {text: "steam://run/1", format: richedit.Format{Bold: true}}}, `<b>go <a href="steam://run/1">steam://run/1</a></b>`},
		{"other schemes stay text", []span{{text: "file:///etc/passwd javascript:x"}}, "file:///etc/passwd javascript:x"},
	} {
		if got := spansToHTML(tt.spans); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestMessageHTML(t *testing.T) {
	para := func(runs ...richedit.Run) richedit.Line { return richedit.Line{Runs: runs} }
	text := func(s string) richedit.Run { return richedit.Run{Text: s} }
	item := func(s string) richedit.Line {
		return richedit.Line{Kind: richedit.ItemLine, Runs: []richedit.Run{text(s)}}
	}
	numbered := func(depth int, mark, s string) richedit.Line {
		return richedit.Line{Kind: richedit.ItemLine, Item: richedit.Item{Depth: depth, Mark: mark}, Runs: []richedit.Run{text(s)}}
	}
	head := func(s string) richedit.Line {
		return richedit.Line{Kind: richedit.HeadingLine, Runs: []richedit.Run{text(s)}}
	}
	for _, tt := range []struct {
		name  string
		lines []richedit.Line
		want  string
		plain string
	}{
		{"lines", []richedit.Line{para(text("a < b")), para(text("c"))}, "a &lt; b<br/>c", "a < b\nc"},
		{"empty line", []richedit.Line{para(text("a")), para(), para(text("b"))}, "a<br/><br/>b", "a\n\nb"},
		{"bold over lines", []richedit.Line{para(richedit.Run{Text: "a", Format: richedit.Format{Bold: true}}), para(richedit.Run{Text: "b", Format: richedit.Format{Bold: true}})},
			"<b>a<br/>b</b>", "a\nb"},
		{"list", []richedit.Line{para(text("bring:")), item("cake"), item("tea & milk"), para(text("bye"))},
			"bring:<ul><li>cake</li><li>tea &amp; milk</li></ul>bye", "bring:\n• cake\n• tea & milk\nbye"},
		{"empty lines around a list", []richedit.Line{para(text("a")), para(), item("b"), para(), para(text("c"))},
			"a<br/><ul><li>b</li></ul><br/>c", "a\n\n• b\n\nc"},
		{"two empty lines before a list", []richedit.Line{para(text("a")), para(), para(), item("b")},
			"a<br/><br/><ul><li>b</li></ul>", "a\n\n\n• b"},
		{"empty line before a heading", []richedit.Line{para(text("a")), para(), head("News"), para(), para(text("b"))},
			"a<br/><h2>News</h2><br/>b", "a\n\nNews\n\nb"},
		{"two empty lines between lists", []richedit.Line{item("a"), para(), para(), item("b")},
			"<ul><li>a</li></ul><br/><br/><ul><li>b</li></ul>", "• a\n\n\n• b"},
		{"text and empty lines between lists", []richedit.Line{item("a"), para(), para(text("b")), para(), item("c")},
			"<ul><li>a</li></ul><br/>b<br/><ul><li>c</li></ul>", "• a\n\nb\n\n• c"},
		{"empty line between lists", []richedit.Line{item("a"), para(), item("b")},
			"<ul><li>a</li></ul><br/><ul><li>b</li></ul>", "• a\n\n• b"},
		{"numbers and a list in a list", []richedit.Line{
			numbered(0, "decimal", "a"), numbered(1, "lower-alpha", "b"), numbered(1, "lower-alpha", "c"), numbered(0, "decimal", "d"), item("e")},
			`<ol><li>a<ol type="a"><li>b</li><li>c</li></ol></li><li>d</li></ol><ul><li>e</li></ul>`, "1. a\n  a. b\n  b. c\n2. d\n• e"},
		{"heading", []richedit.Line{head("News"), para(text("text"))}, "<h2>News</h2>text", "News\ntext"},
		{"links", []richedit.Line{para(text("see "), richedit.Run{Text: "the <wiki>", Link: "https://example.org/?a=1&b=2", Format: richedit.Format{Bold: true}}),
			item("https://example.org/x")},
			`see <b><a href="https://example.org/?a=1&amp;b=2">the &lt;wiki&gt;</a></b><ul><li><a href="https://example.org/x">https://example.org/x</a></li></ul>`,
			"see the <wiki>\n• https://example.org/x"},
		{"an address as a link's text is not linked twice", []richedit.Line{para(richedit.Run{Text: "https://example.org/a", Link: "https://example.org/b"})},
			`<a href="https://example.org/b">https://example.org/a</a>`, "https://example.org/a"},
	} {
		if got := messageHTML(tt.lines); got != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", tt.name, got, tt.want)
		}
		if got := richedit.PlainText(tt.lines); got != tt.plain {
			t.Errorf("%s: text %q, want %q", tt.name, got, tt.plain)
		}
		// The message reads as it was written.
		var shown []string
		for _, b := range richtext.Parse(tt.want) {
			text := richtext.PlainText(b.Markup)
			if b.Marker != "" {
				text = b.Marker + " " + text
			}
			shown = append(shown, text)
		}
		if got := strings.Join(shown, "\n"); got != strings.ReplaceAll(tt.plain, "\n  ", "\n") {
			t.Errorf("%s: shown as %q, want %q", tt.name, got, tt.plain)
		}
	}
}

func TestTrimMessage(t *testing.T) {
	blank := richedit.Line{Runs: []richedit.Run{{Text: " \t"}}}
	got := trimMessage([]richedit.Line{{}, blank, {Runs: []richedit.Run{{Text: " "}, {Text: " hi ", Format: richedit.Format{Bold: true}}, {Text: " "}}}, blank, {}})
	if len(got) != 1 || len(got[0].Runs) != 1 || got[0].Runs[0] != (richedit.Run{Text: "hi", Format: richedit.Format{Bold: true}}) {
		t.Fatalf("got %+v", got)
	}
	if got := trimMessage([]richedit.Line{blank, {}, blank}); len(got) != 0 {
		t.Fatalf("white space only left %+v", got)
	}
}

func TestConversationKeys(t *testing.T) {
	reg := bus.UserInfo{Session: 5, UserID: 12, Name: "anna"}
	guest := bus.UserInfo{Session: 6, Name: "bob"}
	if keyForUser(reg) != "u:12" || keyForUser(guest) != "n:bob" {
		t.Fatalf("keys: %q %q", keyForUser(reg), keyForUser(guest))
	}
	st := bus.State{SelfSession: 1, Users: map[uint32]bus.UserInfo{
		1: {Session: 1, Name: "me"},
		9: {Session: 9, UserID: 12, Name: "anna"}, // reconnected: new session
	}}
	if s, ok := sessionFor(st, "u:12"); !ok || s != 9 {
		t.Fatalf("sessionFor registered = %d %v", s, ok)
	}
	if _, ok := sessionFor(st, "n:bob"); ok {
		t.Fatal("offline user must not resolve")
	}
}

// TestSpansToHTMLIsXML: servers parse long (image) messages as XML.
func TestSpansToHTMLIsXML(t *testing.T) {
	out := spansToHTML([]span{{text: "a & b\n<c> 'd' \"e\" https://example.org/?x=\"1\"&y='2'", format: richedit.Format{Bold: true}}, {text: "\nf", format: richedit.Format{Italic: true}}})
	d := xml.NewDecoder(strings.NewReader("<document>" + out + "</document>"))
	for {
		_, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("not well-formed XML: %v (%s)", err, out)
		}
	}
}
