package richtext

import (
	"regexp"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Options tunes how blocks become widgets.
type Options struct {
	// MaxImageWidth and MaxImageHeight bound displayed images (px); larger
	// images scale down, keeping their aspect ratio.
	MaxImageWidth, MaxImageHeight int
	// Selectable makes text selectable (the channel description).
	Selectable bool
	// MaxWidthChars bounds how wide text lines grow (in characters; 0 =
	// as wide as the space).
	MaxWidthChars int
	// CopyTable makes the HTML that copying a table puts on the clipboard
	// from that of the message; nil: there is no entry for it in the menus.
	CopyTable func(html string) string
	// Excerpt makes the formatted and the plain text of a selection in the
	// message from its text and how many letters (Letters) stand before it;
	// rich is "" if it cannot tell. nil: only plain text is copied.
	Excerpt func(skip int, text string) (rich, plain string)
	// From and At name the message's sender and time for its images'
	// full-size view; empty where unknown.
	From string
	At   time.Time
}

// Build renders blocks into a vertical box.
func Build(blocks []Block, opt Options) *gtk.Box {
	box, _, _ := BuildText(blocks, opt)
	return box
}

// Selectable is text that can be selected in one go: a paragraph, or those of
// a list.
type Selectable interface{ SetSelectable(on bool) }

// HasSelection reports whether some of s is selected.
func HasSelection(s Selectable) bool {
	switch s := s.(type) {
	case *gtk.Label:
		_, _, ok := s.SelectionBounds()
		return ok
	case *listText:
		return s.view.Buffer().HasSelection()
	}
	return false
}

// BuildText is Build that also returns the text paragraphs, and what of them
// can be selected in one go, both in order.
func BuildText(blocks []Block, opt Options) (*gtk.Box, []*gtk.Label, []Selectable) {
	b := &builder{opt: opt}
	// A link that runs over paragraphs is looked up in all of them.
	eachBlock(blocks, func(block Block) { b.links = append(b.links, block.Links...) })
	box := gtk.NewBox(gtk.OrientationVertical, 4)
	b.add(box, blocks)
	return box, b.paragraphs, b.selectable
}

// builder builds the widgets of one message.
type builder struct {
	opt        Options
	links      []Link
	images     int
	paragraphs []*gtk.Label
	selectable []Selectable
	inCell     bool // of a table
	still      bool // see ShowTable
	letters    int  // in the paragraphs so far
}

// ruleWidth is how wide a separator line is at least (px), so that it shows
// beside a short text, too.
const ruleWidth = 120

// add appends the widgets of blocks to box.
func (b *builder) add(box *gtk.Box, blocks []Block) {
	var backdrop *Backdrop
	var list *listText // that of the items before, if nothing else came since
	for _, block := range blocks {
		if block.List == nil || !block.text() || b.still {
			list = nil
		}
		add := box.Append
		if block.List != nil {
			add = func(content gtk.Widgetter) { box.Append(item(block, content)) }
		}
		if block.Table != nil {
			add(b.table(block.Table))
			continue
		}
		if block.Rule {
			line := gtk.NewSeparator(gtk.OrientationHorizontal)
			line.AddCSSClass("rich-rule")
			if !b.inCell {
				line.SetSizeRequest(ruleWidth, -1)
			}
			add(line)
			continue
		}
		if block.Image != nil {
			b.images++
			var pic gtk.Widgetter
			if b.images <= maxImagesPerMessage {
				pic = picture(block.Image, b.opt)
			}
			if pic == nil {
				pic = imageNotShown()
			}
			add(pic)
			continue
		}
		p := paragraph(block.Markup, b.opt, block.Links, b.links)
		if colored(block.Markup) {
			if backdrop == nil {
				backdrop = NewBackdrop()
				defer box.Append(backdrop.Box)
			}
			recolor(p, block.Markup, backdrop)
		}
		b.paragraphs = append(b.paragraphs, p)
		before := b.letters
		b.letters += letterCount(p.Text())
		if block.List == nil || b.still {
			b.watchLabel(p, before)
			b.selectable = append(b.selectable, p)
			add(p)
			continue
		}
		if list == nil {
			var root *gtk.Overlay
			list, root = newListText(b.links)
			list.opt, list.before = b.opt, before
			list.SetSelectable(b.opt.Selectable)
			b.selectable = append(b.selectable, list)
			box.Append(root)
		}
		p.SetSelectable(false) // the list does it
		list.add(item(block, p), p, block)
	}
}

// NewViewport returns a viewport for rich text in a scrolled window: it
// gives its child the natural height. GTK's default, the minimum, would
// shrink every image (they may shrink, to never be wider than the space)
// once the content is taller than the view.
func NewViewport() *gtk.Viewport {
	v := gtk.NewViewport(nil, nil)
	v.SetVScrollPolicy(gtk.ScrollNatural)
	return v
}

// paragraph is a wrapping label. Markup the parser produced is valid by
// construction; should Pango still reject it, the text is shown plain.
// A click on one of its links goes through openLink, never through GTK's
// own handler; own are its links in order, all those of the whole message.
func paragraph(markup string, opt Options, own, all []Link) *gtk.Label {
	l := gtk.NewLabel("")
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	l.SetXAlign(0)
	l.SetSelectable(opt.Selectable)
	if opt.MaxWidthChars > 0 {
		l.SetMaxWidthChars(opt.MaxWidthChars)
	}
	// Pango's parser does not know <a> (GtkLabel handles links itself),
	// so links are taken out for the check only.
	if _, _, _, err := pango.ParseMarkup(linkTags.ReplaceAllString(markup, ""), 0); err != nil {
		l.SetText(PlainText(markup))
	} else {
		l.SetMarkup(markup)
	}
	// The handlers belong to l: holding l strongly would keep it alive
	// (see internal/ui/weakref).
	ref := weakref.New(l)
	l.ConnectActivateLink(func(uri string) bool {
		ref.Do(func(l *gtk.Label) { openLink(l, uri, all) })
		return true
	})
	if len(own) > 0 {
		// The tooltip of the link under the pointer (or, from the keyboard,
		// at the text cursor) is its target, as plain text. A link title
		// would do the same, but GTK passes a title on to screen readers
		// as markup.
		ranges := linkRanges(markup)
		l.SetHasTooltip(true)
		l.ConnectQueryTooltip(func(x, y int, keyboard bool, tooltip *gtk.Tooltip) bool {
			uri := ""
			ref.Do(func(l *gtk.Label) {
				if keyboard {
					uri = l.CurrentURI()
				} else {
					uri = linkAt(l, ranges, own, x, y)
				}
			})
			if uri == "" {
				return false
			}
			tooltip.SetText(shownTarget(uri))
			return true
		})
	}
	return l
}

// imageNotShown stands in for an image that is refused or cannot be loaded.
func imageNotShown() gtk.Widgetter {
	l := gtk.NewLabel(i18n.Tr("Image not shown"))
	l.SetXAlign(0)
	l.AddCSSClass("dimmed")
	return l
}

// picture shows an embedded image scaled into the bounds and never wider
// than the space it gets; it is a button that opens the image at full
// size. nil when the data is refused (see CheckImage) or is not a loadable
// image.
func picture(data []byte, opt Options) gtk.Widgetter {
	if !CheckImage(data, MaxImageSide) {
		return nil
	}
	tex, err := gdk.NewTextureFromBytes(glib.NewBytes(data))
	if err != nil || tex == nil {
		return nil
	}
	w, _ := Fit(tex.Width(), tex.Height(), opt.MaxImageWidth, opt.MaxImageHeight)
	pic := gtk.NewPictureForPaintable(tex)
	pic.SetContentFit(gtk.ContentFitContain)
	pic.SetCanShrink(true)
	pic.AddCSSClass("rich-image")
	btn := gtk.NewButton()
	btn.SetChild(pic)
	btn.AddCSSClass("rich-image-button")
	btn.SetCursorFromName("zoom-in")
	// TRANSLATORS: Screen reader name and tooltip of an image in the chat.
	btn.SetTooltipText(i18n.Tr("Open Image"))
	btn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Open Image"))})
	img := shownImage{tex: tex, data: data, from: opt.From, at: opt.At}
	btn.ConnectClicked(func() { openLightbox(btn, img) })
	// The clamp keeps the image at most w wide (its height follows) and
	// lets it shrink with the space.
	clamp := adw.NewClamp()
	clamp.SetMaximumSize(w)
	clamp.SetTighteningThreshold(w)
	clamp.SetHAlign(gtk.AlignStart)
	clamp.SetChild(btn)
	return clamp
}

// Fit scales w×h down into maxW×maxH (0 = unbounded), keeping the aspect
// ratio and never enlarging. The scale is an exact fraction, so a side that
// just fits is not cut short by rounding.
func Fit(w, h, maxW, maxH int) (int, int) {
	if w <= 0 || h <= 0 {
		return w, h
	}
	num, den := 1, 1
	if maxW > 0 && w > maxW {
		num, den = maxW, w
	}
	if maxH > 0 && h*num > maxH*den {
		num, den = maxH, h
	}
	return max(1, w*num/den), max(1, h*num/den)
}

// showFull opens the image in a dialog at up to the window size.
func showFull(parent gtk.Widgetter, tex *gdk.Texture) {
	pic := gtk.NewPictureForPaintable(tex)
	pic.SetContentFit(gtk.ContentFitContain)
	pic.SetCanShrink(true)
	hdr := adw.NewHeaderBar()
	tv := adw.NewToolbarView()
	tv.AddTopBar(hdr)
	tv.SetContent(pic)
	d := adw.NewDialog()
	d.SetTitle("")
	w, h := Fit(tex.Width(), tex.Height(), 1200, 900)
	d.SetContentWidth(max(w, 200))
	d.SetContentHeight(max(h+46, 150))
	d.SetChild(tv)
	d.Present(parent)
}

// linkTags matches <a …> and </a>.
var linkTags = regexp.MustCompile(`</?a\b[^>]*>`)
