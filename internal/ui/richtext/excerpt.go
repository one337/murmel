package richtext

import (
	"strings"
	"unicode"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/weakref"
)

// ExcerptType is the type under which Murmel's texts put formatted text on
// the clipboard for each other. Other programs take the plain text.
const ExcerptType = "application/x-murmel-excerpt"

// Excerpt is the part of a text that is selected.
type Excerpt struct {
	// Raw is the text as GTK offers it when it is dragged or pasted with the
	// middle button of the mouse.
	Raw string
	// Plain is the text for other programs.
	Plain string
	// Rich is the text with its formatting, as the editor writes and reads
	// it; "" if there is only plain text.
	Rich string
}

// Content is what a copied excerpt puts on the clipboard.
func (x Excerpt) Content() *gdk.ContentProvider {
	plain := gdk.NewContentProviderForValue(coreglib.NewValue(x.Plain))
	if x.Rich == "" {
		return plain
	}
	return gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		gdk.NewContentProviderForBytes(ExcerptType, glib.NewBytes([]byte(x.Rich))), plain})
}

// selection is a text in which something can be selected.
type selection struct {
	selected func() bool
	excerpt  func() Excerpt
}

// GTK offers text that is dragged or pasted with the middle button of the
// mouse without its formatting. So the place it comes to has to find out where it
// is from: something was selected last where the focus is or was before.
var focused, before *selection

// WatchSelection has Selected know the text in w: whether some of it is
// selected, and what. Neither function may hold w.
func WatchSelection(w gtk.Widgetter, selected func() bool, excerpt func() Excerpt) {
	s := &selection{selected, excerpt}
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(func() { focused = s })
	focus.ConnectLeave(func() {
		if focused == s {
			focused = nil
		}
		if selected() {
			before = s
		}
	})
	gtk.BaseWidget(w).AddController(focus)
}

// Selected is the text selected last in Murmel, false if none is or it has no
// formatting to offer.
func Selected() (Excerpt, bool) {
	for _, s := range []*selection{focused, before} {
		if s != nil && s.selected() {
			x := s.excerpt()
			return x, x.Rich != ""
		}
	}
	return Excerpt{}, false
}

// Letters is s without white space.
func Letters(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// excerptOf is the excerpt text of a message, after skip letters.
func (o Options) excerptOf(skip int, text string) Excerpt {
	x := Excerpt{Raw: text, Plain: text}
	if o.Excerpt != nil {
		if rich, plain := o.Excerpt(skip, text); rich != "" {
			x.Rich, x.Plain = rich, plain
		}
	}
	return x
}

// watchLabel offers what is selected in l, a paragraph after skip letters of
// the message, with its formatting.
func (b *builder) watchLabel(l *gtk.Label, skip int) {
	if b.opt.Excerpt == nil || b.still {
		return
	}
	ref, opt := weakref.New(l), b.opt
	excerpt := func() (x Excerpt) {
		ref.Do(func(l *gtk.Label) {
			from, to, _ := l.SelectionBounds()
			text := []rune(l.Text())
			to = min(to, len(text))
			from = min(from, to)
			x = opt.excerptOf(skip+letterCount(string(text[:from])), string(text[from:to]))
		})
		return x
	}
	l.ConnectCopyClipboard(func() {
		ref.Do(func(l *gtk.Label) {
			if HasSelection(l) {
				coreglib.BaseObject(l).StopEmission("copy-clipboard")
				l.Clipboard().SetContent(excerpt().Content())
			}
		})
	})
	WatchSelection(l, func() (ok bool) {
		ref.Do(func(l *gtk.Label) { ok = HasSelection(l) })
		return ok
	}, excerpt)
}

func letterCount(s string) int { return len([]rune(Letters(s))) }
