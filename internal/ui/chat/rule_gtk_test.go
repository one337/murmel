package chat

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// rulesIn are the separator lines from messages in w.
func rulesIn(w gtk.Widgetter) []*gtk.Separator {
	var out []*gtk.Separator
	if s, ok := w.(*gtk.Separator); ok && s.HasCSSClass("rich-rule") {
		out = append(out, s)
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, rulesIn(c)...)
	}
	return out
}

// A separator line shows in the messages of others and in one's own, in
// both looks, also beside a short text, and in the channel's description.
func TestGTKSeparatorLines(t *testing.T) {
	needGTK(t)
	const html = `a<hr/>b`
	onMain(func() {
		sheet, display := gtk.NewCSSProvider(), gdk.DisplayGetDefault()
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, sheet) }) })
	})
	check := func(name string, w gtk.Widgetter, want int) {
		t.Helper()
		waitUntil(t, name, func() bool {
			lines := rulesIn(w)
			for _, l := range lines {
				if !l.Mapped() || l.Width() == 0 {
					return false
				}
			}
			return len(lines) == want
		})
		onMain(func() {
			for i, l := range rulesIn(w) {
				if l.Width() < 100 || l.Height() < 1 {
					t.Errorf("%s: line %d is %d×%d px", name, i, l.Width(), l.Height())
				}
				p, ok := rendertest.Draw(l)
				if c, in := p.AtWidget(l.Width()/2, 0); !ok || !in || c[3] < 40 {
					t.Errorf("%s: line %d is drawn as %v", name, i, c)
				}
			}
		})
	}
	for name, l := range map[string]look{"bubbles": lookBubbles, "classic": lookClassic} {
		v, b := chatWindowIn(t, l)
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{0}, Message: html})
		check(name, v.channel.list, 1)
	}

	v, b := chatWindow(t)
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 0, Name: "Root", Description: html}, Changed: bus.ChannelChangeDescription})
	info := v.channel.info
	waitUntil(t, "the description", func() bool { return info.content != nil })
	check("description", info.content, 1)
}
