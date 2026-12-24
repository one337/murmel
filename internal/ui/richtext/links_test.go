package richtext

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/pango"
)

func TestLinkSchemes(t *testing.T) {
	for _, tt := range []struct {
		href string
		want linkKind
	}{
		{"http://example.org/", linkOpen},
		{"HTTPS://example.org/", linkOpen},
		{"mumble://example.org/Lobby", linkOpen},
		{"mailto:anna@example.org", linkOpen},
		{"steam://connect/203.0.113.7:27015", linkAsk},
		{"javascript:alert(1)", linkNever},
		{"file:///etc/passwd", linkNever},
		{"ftp://example.org/", linkNever},
		{"smb://example.org/share", linkNever},
		{"data:text/html,x", linkNever},
		{"example.org", linkNever},
		{"", linkNever},
	} {
		if got := kindOf(tt.href); got != tt.want {
			t.Errorf("kindOf(%q) = %d, want %d", tt.href, got, tt.want)
		}
	}
	// A scheme that is never opened leaves only its text.
	if got := markup(Parse(`<a href="file:///etc/passwd">notes</a>`)); len(got) != 1 || got[0] != "notes" {
		t.Errorf("file link: %q", got)
	}
	if got := markup(Parse(`<a href="steam://run/1">play</a>`)); len(got) != 1 || !strings.HasPrefix(got[0], `<a href="steam://run/1"`) {
		t.Errorf("steam link: %q", got)
	}
}

func TestBareAddressesBecomeLinks(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"plain text", "see https://example.org/a.", `see <a href="https://example.org/a">https://example.org/a</a>.`},
		{"in html", "<b>go: mumble://example.net/Lobby</b>", `<b>go: <a href="mumble://example.net/Lobby">mumble://example.net/Lobby</a></b>`},
		{"brackets", "(https://example.org/x_(y))", `(<a href="https://example.org/x_(y)">https://example.org/x_(y)</a>)`},
		{"mailto", "mail mailto:anna@example.org!", `mail <a href="mailto:anna@example.org">mailto:anna@example.org</a>!`},
		{"steam", "steam://run/1", `<a href="steam://run/1">steam://run/1</a>`},
		{"ampersand", "https://example.org/?a=1&b=2", `<a href="https://example.org/?a=1&amp;b=2">https://example.org/?a=1&amp;b=2</a>`},
		{"not inside a link", `<a href="https://example.org/">https://example.org/</a>`, `<a href="https://example.org/">https://example.org/</a>`},
		{"other schemes stay text", "ftp://example.org/ javascript:alert(1) file:///x", "ftp://example.org/ javascript:alert(1) file:///x"},
		{"no valid address stays text", "https://example.org:x/", "https://example.org:x/"},
		{"no scheme stays text", "example.org www.example.org", "example.org www.example.org"},
	} {
		got := markup(Parse(tt.in))
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// Plain text keeps its line breaks around a link.
	if got := markup(Parse("one\nhttps://example.org/\ntwo")); len(got) != 1 || !strings.HasPrefix(got[0], "one\n<a ") || !strings.HasSuffix(got[0], "</a>\ntwo") {
		t.Errorf("line breaks: %q", got)
	}
}

func TestBareLinksFollowTheSchemes(t *testing.T) {
	for scheme := range schemes {
		addr := scheme + "://host.example/x"
		if scheme == "mailto" {
			addr = "mailto:anna@host.example"
		}
		if got := Addresses("a " + addr + " b"); len(got) != 1 || got[0] != [2]int{2, 2 + len(addr)} {
			t.Errorf("%s written as text: found %v", addr, got)
		}
	}
	for _, addr := range []string{"ftp://host.example/", "file:///etc/passwd", "javascript:alert(1)", "irc://host.example/"} {
		if got := Addresses(addr); len(got) != 0 {
			t.Errorf("%s written as text: found %v", addr, got)
		}
	}
}

func TestLinksAreRecordedWithTheirText(t *testing.T) {
	blocks := Parse(`<p>Rules: <a href="https://example.org/rules">the <b>rules</b></a></p><p>and https://example.net/</p>`)
	var links []Link
	for _, b := range blocks {
		links = append(links, b.Links...)
	}
	want := []Link{{"https://example.org/rules", "the rules"}, {"https://example.net/", "https://example.net/"}}
	if len(links) != len(want) {
		t.Fatalf("links %q, want %q", links, want)
	}
	for i := range want {
		if links[i] != want[i] {
			t.Errorf("link %d = %q, want %q", i, links[i], want[i])
		}
	}
	// A paragraph break inside a link stays in its text.
	if got := Parse(`<a href="https://example.org/">one<p>two</p></a>`); len(got) != 1 || len(got[0].Links) != 1 || got[0].Links[0].Text != "one\ntwo" {
		t.Errorf("link over a paragraph break: %+v", got)
	}
	// An image inside a link splits it: each block records what it shows.
	blocks = Parse(`<a href="https://example.org/">one<img src="data:image/png;base64,iVBORw0KGgo=">two</a>`)
	var texts []string
	for _, b := range blocks {
		for _, l := range b.Links {
			texts = append(texts, l.Text)
		}
	}
	if strings.Join(texts, "|") != "one|two" {
		t.Errorf("link around an image: %q", texts)
	}
}

func TestMisleadingLinkText(t *testing.T) {
	for _, tt := range []struct {
		text, href string
		want       bool
	}{
		{"example.org", "https://example.com.invalid/login", true},
		{"https://example.org/rules", "https://evil.example/", true},
		{"www.example.org", "https://example.org/x", false},
		{"EXAMPLE.org", "https://example.org/x", false},
		{"https://example.org/rules", "https://example.org/rules", false},
		{"example.org:8080", "https://example.org/", false},
		{"Game Night", "mumble://example.net/Games", false},
		{"v1.2", "https://example.org/", false},
		{"see example.org", "https://evil.example/", false}, // a sentence, not an address
		{"anna@example.org", "mailto:anna@example.org", false},
		{"anna@example.org", "mailto:anna@evil.example", true},
		{"bücher.example", "https://xn--bcher-kva.example/", false},
		{"[image]", "https://example.org/x.png", false},
	} {
		if got := misleading(tt.text, tt.href); got != tt.want {
			t.Errorf("misleading(%q, %q) = %v, want %v", tt.text, tt.href, got, tt.want)
		}
	}
}

func TestShownTargetUsesASCIIHostNames(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.org/a":         "https://example.org/a",
		"https://exаmple.org/a":         "https://xn--exmple-4nf.org/a", // Cyrillic а
		"mumble://bücher.example:64738": "mumble://xn--bcher-kva.example:64738",
		"mailto:anna@example.org":       "mailto:anna@example.org",
	} {
		if got := shownTarget(in); got != want {
			t.Errorf("shownTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLinkRangesInTheShownText(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want []string
	}{
		{`Rules: <a href="https://example.org/">the <b>rules</b></a> and https://example.net/ &amp; more`, []string{"the rules", "https://example.net/"}},
		{`<b>bold <a href="https://example.org/">link</a></b>`, []string{"link"}},
		{"no links here", nil},
	} {
		blocks := Parse(tt.in)
		if len(blocks) != 1 {
			t.Fatalf("%q: %d blocks", tt.in, len(blocks))
		}
		plain := strings.ReplaceAll(linkOpenTag.ReplaceAllString(blocks[0].Markup, "<span>"), "</a>", "</span>")
		_, text, _, err := pango.ParseMarkup(plain, 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range linkRanges(blocks[0].Markup) {
			got = append(got, text[r[0]:r[1]])
		}
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("%q: links at %q, want %q", tt.in, got, tt.want)
		}
		if len(blocks[0].Links) != len(tt.want) {
			t.Errorf("%q: %d recorded links for %d ranges", tt.in, len(blocks[0].Links), len(tt.want))
		}
	}
}
