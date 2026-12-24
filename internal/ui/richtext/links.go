package richtext

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"golang.org/x/net/idna"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/ui/gfileio"
)

// linkKind is what a click on a link does, by its scheme.
type linkKind uint8

const (
	// linkNever: the link stays text and is never opened.
	linkNever linkKind = iota
	// linkOpen: opened right away.
	linkOpen
	// linkAsk: opened only after a question that shows the whole link
	// (it starts another app).
	linkAsk
)

// schemes are the link schemes a click may open; any other is shown as
// plain text.
var schemes = map[string]linkKind{
	"http":   linkOpen,
	"https":  linkOpen,
	"mumble": linkOpen,
	"mailto": linkOpen,
	"steam":  linkAsk,
}

// AsksFirst reports whether a click on a link to href asks before it
// opens the link (one that starts another app).
func AsksFirst(href string) bool { return kindOf(href) == linkAsk }

func kindOf(href string) linkKind {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return linkNever
	}
	return schemes[strings.ToLower(u.Scheme)]
}

// Link is one link of a message: where it leads and the text it shows.
type Link struct {
	Href, Text string
}

// bareLink finds addresses written as plain text: exactly the schemes of
// schemes (TestBareLinksFollowTheSchemes); mailto has no "//".
var bareLink = regexp.MustCompile(`(?i)\b(?:(?:https?|mumble|steam)://|mailto:)[^\s<>"]+`)

// Addresses finds the addresses written as text in s that a click may
// open, as [start, end) byte ranges: the same ones Parse makes links.
func Addresses(s string) [][2]int {
	var out [][2]int
	at := 0
	for at < len(s) {
		loc := bareLink.FindStringIndex(s[at:])
		if loc == nil {
			break
		}
		start := at + loc[0]
		end := start + len(trimLink(s[start:at+loc[1]]))
		if safeLink(s[start:end]) {
			out = append(out, [2]int{start, end})
		}
		at = end
	}
	return out
}

// trimLink drops punctuation that ends the sentence rather than the
// address, and a closing bracket without an opening one in the address.
func trimLink(s string) string {
	for s != "" {
		last := s[len(s)-1]
		switch {
		case strings.IndexByte(".,;:!?'", last) >= 0:
			s = s[:len(s)-1]
			continue
		case last == ')' && strings.Count(s, "(") < strings.Count(s, ")"),
			last == ']' && strings.Count(s, "[") < strings.Count(s, "]"):
			s = s[:len(s)-1]
			continue
		}
		break
	}
	return s
}

// shownTarget is a link as the tooltip shows it: a host name with
// non-ASCII letters is written in its ASCII form (xn--…), so a look-alike
// letter from another alphabet does not pass for the familiar name.
func shownTarget(href string) string {
	u, err := url.Parse(href)
	if err != nil || u.Host == "" {
		return href
	}
	host := u.Hostname()
	ascii, err := idna.ToASCII(host)
	if err != nil || ascii == host {
		return href
	}
	return strings.Replace(href, host, ascii, 1)
}

// misleading reports whether a link's text is itself an address that
// names another host than the link leads to ("example.org" leading to
// another site). Descriptive texts ("Game Night") are not.
func misleading(text, href string) bool {
	shown := addressHost(strings.TrimSpace(text), true)
	if shown == "" {
		return false
	}
	target := addressHost(href, false)
	return target != "" && shown != target
}

// addressHost is the host an address names, normalised for comparison
// (lower case, ASCII form, without "www."), or "" when s is no address.
// Without a scheme (guess), s counts as an address only when it has no
// spaces and ends in a name like a top-level domain.
func addressHost(s string, guess bool) string {
	if s == "" || strings.ContainsAny(s, " \t\n") {
		return ""
	}
	u, err := url.Parse(s)
	if err == nil && strings.EqualFold(u.Scheme, "mailto") {
		_, domain, ok := strings.Cut(strings.SplitN(u.Opaque, "?", 2)[0], "@")
		if !ok {
			return ""
		}
		return normHost(domain)
	}
	if err != nil || u.Host == "" {
		if !guess {
			return ""
		}
		u, err = url.Parse("http://" + s)
		if err != nil || u.Host == "" {
			return ""
		}
		labels := strings.Split(strings.TrimSuffix(u.Hostname(), "."), ".")
		tld := labels[len(labels)-1]
		if len(labels) < 2 || !strings.HasPrefix(tld, "xn--") && !isLetters(tld) {
			return ""
		}
	}
	return normHost(u.Hostname())
}

func isLetters(s string) bool {
	if len(s) < 2 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

func normHost(h string) string {
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	if a, err := idna.ToASCII(h); err == nil {
		h = a
	}
	return strings.TrimPrefix(h, "www.")
}

// linkOpenTag matches the opening tag of a link in label markup.
var linkOpenTag = regexp.MustCompile(`<a\b[^>]*>`)

// linkRanges finds where the links of markup lie in the text the label
// shows, as [start, end) byte ranges in order. Each link becomes a span
// with a property the parser never writes (letter spacing), and Pango
// reports where those spans are.
func linkRanges(markup string) [][2]int {
	m := strings.ReplaceAll(linkOpenTag.ReplaceAllString(markup, `<span letter_spacing="1">`), "</a>", "</span>")
	attrs, _, _, err := pango.ParseMarkup(m, 0)
	if err != nil || attrs == nil {
		return nil
	}
	var out [][2]int
	for _, a := range attrs.Attributes() {
		if a.Klass().Type() == pango.AttrTypeLetterSpacing {
			out = append(out, [2]int{int(a.StartIndex()), int(a.EndIndex())})
		}
	}
	return out // Pango keeps attributes ordered by their start
}

// linkAt is the target of the link at x, y (widget coordinates) of l,
// whose links lie at ranges (linkRanges) and lead to links; "" elsewhere.
func linkAt(l *gtk.Label, ranges [][2]int, links []Link, x, y int) string {
	ox, oy := l.LayoutOffsets()
	index, _, inside := l.Layout().XYToIndex((x-ox)*pango.SCALE, (y-oy)*pango.SCALE)
	if !inside {
		return ""
	}
	for i, r := range ranges {
		if index >= r[0] && index < r[1] && i < len(links) {
			return links[i].Href
		}
	}
	return ""
}

// launch opens uri with the desktop's handler (in a sandbox through the
// OpenURI portal). Tests replace it.
var launch = func(parent *gtk.Window, uri string) {
	l := gtk.NewURILauncher(uri)
	l.Launch(context.Background(), parent, func(res gio.AsyncResulter) {
		if err := l.LaunchFinish(res); err != nil {
			slog.Info("richtext: link not opened", "err", logerr.Cause(err))
		}
	})
}

// openLink handles a click on a link: never-schemes do nothing, others
// open, after a question where the scheme starts another app or the
// link's text names another address.
func openLink(from gtk.Widgetter, href string, links []Link) {
	parent := gfileio.WindowOf(from)
	switch kindOf(href) {
	case linkNever:
		return
	case linkAsk:
		// TRANSLATORS: Question before a chat link that starts another program (e.g. steam://).
		ask(from, i18n.Tr("Open in Another App?"),
			// TRANSLATORS: %s is the whole link.
			fmt.Sprintf(i18n.Tr("This link opens another app on your computer:\n%s"), shownTarget(href)),
			func() { launch(parent, href) })
		return
	}
	for _, l := range links {
		if l.Href == href && misleading(l.Text, href) {
			// TRANSLATORS: Question before a chat link whose text is another address than its target.
			ask(from, i18n.Tr("Open Link?"),
				// TRANSLATORS: The first %s is the link's text, the second the address it leads to.
				fmt.Sprintf(i18n.Tr("The link text says “%s”, but the link leads to\n%s"), l.Text, shownTarget(href)),
				func() { launch(parent, href) })
			return
		}
	}
	launch(parent, href)
}

// ask shows a question with Cancel and Open Link; yes runs on Open Link.
func ask(from gtk.Widgetter, heading, body string, yes func()) {
	d := adw.NewAlertDialog(heading, body)
	d.AddResponse("cancel", i18n.Tr("_Cancel"))
	d.AddResponse("open", i18n.Tr("_Open Link"))
	d.SetResponseAppearance("open", adw.ResponseSuggested)
	d.SetDefaultResponse("open")
	d.SetCloseResponse("cancel")
	d.ConnectResponse(func(id string) {
		if id == "open" {
			yes()
		}
	})
	d.Present(from)
}
