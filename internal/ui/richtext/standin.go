package richtext

import (
	"bytes"
	"fmt"
	"image"
	"net/url"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
)

const (
	// standInWidth is how wide the stand-in for an image is, where there is
	// the space.
	standInWidth = 320
	// StandInHeight is how high it is at least.
	StandInHeight = 120
	// standInEdge is its border and padding (.image-placeholder).
	standInEdge = 14
	// maxStandIns bounds the stand-ins in one message.
	maxStandIns = 50
)

// MissingImage is an image that Murmel does not show.
type MissingImage struct {
	src           string // the address of one on the web, "" for an embedded one
	format        string
	size          int // of its file
	width, height int // of one that is too large, else 0
	surplus       bool
}

// Missing describes the image from src, whose file is data if that could be
// read.
func Missing(src string, data []byte) MissingImage {
	src = strings.TrimSpace(src)
	if len(src) < 5 || !strings.EqualFold(src[:5], "data:") {
		return MissingImage{src: src}
	}
	meta, payload, _ := strings.Cut(src[5:], ",")
	mime, _, _ := strings.Cut(meta, ";")
	m := MissingImage{format: formatName(mime), size: len(data)}
	if len(data) == 0 {
		m.size = len(payload) * 3 / 4
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && ImageExtension(data) != "" &&
		(cfg.Width > MaxImageSide || cfg.Height > MaxImageSide) {
		m.width, m.height = cfg.Width, cfg.Height
	}
	return m
}

// Text says why the image is not shown and what it is.
func (m MissingImage) Text() (title, detail string) {
	size := glib.FormatSize(uint64(m.size)) //nolint:gosec // a length
	switch {
	case m.format == "":
		host := m.src
		if u, err := url.Parse(shownTarget(m.src)); err == nil && u.Host != "" {
			host = u.Host
		}
		// TRANSLATORS: Detail line of the stand-in for an image on the web;
		// %s is the image's host, e.g. example.org.
		detail = fmt.Sprintf(i18n.Tr("Image on the web · %s"), host)
		return i18n.Tr("Murmel does not load images from the web."), detail
	case m.width > 0:
		// TRANSLATORS: Detail line of the stand-in for an image too large to
		// show: its width and height in pixels and its size (e.g. 1.2 MB).
		detail = fmt.Sprintf(i18n.Tr("%d × %d px · %s"), m.width, m.height, size)
		return i18n.Tr("Murmel does not show images this large."), detail
	case m.surplus:
		// TRANSLATORS: Stand-in for an image in a message or description with
		// many; %d is a number above one.
		return fmt.Sprintf(i18n.Tr("Murmel shows only the first %d images."), maxImagesPerMessage), m.format + " · " + size
	}
	return i18n.Tr("Murmel cannot show this image format."), m.format + " · " + size
}

// page is the address to open in the browser, "" if it is none for it.
func (m MissingImage) page() string {
	if u, err := url.Parse(m.src); err == nil && u.Host != "" &&
		(strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
		return m.src
	}
	return ""
}

// NewStandIn is a frame that says title and detail in place of an image.
func NewStandIn(title, detail string) *gtk.Box { return newStandIn("img", title, detail) }

func newStandIn(role, title, detail string) *gtk.Box {
	// The role can only be given when the box is created.
	b := gtk.NewBuilderFromString(`<interface><object class="GtkBox" id="p">
<property name="accessible-role">` + role + `</property></object></interface>`)
	box := b.GetObject("p").Cast().(*gtk.Box)
	box.SetOrientation(gtk.OrientationVertical)
	box.SetSpacing(6)
	box.AddCSSClass("image-placeholder")

	icon := gtk.NewImageFromIconName("image-missing-symbolic")
	icon.SetPixelSize(32)
	icon.AddCSSClass("dimmed")
	icon.SetVExpand(true)
	icon.SetVAlign(gtk.AlignEnd)
	box.Append(icon)
	why := gtk.NewLabel(title)
	why.SetWrap(true)
	why.SetWrapMode(pango.WrapWordChar)
	why.SetJustify(gtk.JustifyCenter)
	box.Append(why)
	what := gtk.NewLabel(detail)
	what.SetWrap(true)
	what.SetWrapMode(pango.WrapWordChar)
	what.SetJustify(gtk.JustifyCenter)
	what.AddCSSClass("caption")
	what.AddCSSClass("dimmed")
	what.SetVExpand(true)
	what.SetVAlign(gtk.AlignStart)
	box.Append(what)
	box.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(title), *coreglib.NewValue(detail)})
	return box
}

// standIn stands in for an image that is not shown. One on the web can be opened in
// the browser: Murmel asks nothing of its host, which would tell it who
// reads the message.
func (b *builder) standIn(m MissingImage) gtk.Widgetter {
	if b.standIns++; b.standIns > maxStandIns {
		l := gtk.NewLabel(i18n.Tr("Image not shown"))
		l.SetXAlign(0)
		l.AddCSSClass("dimmed")
		return l
	}
	title, detail := m.Text()
	page, role := m.page(), "img"
	if b.still {
		page = ""
	}
	if page != "" {
		role = "group" // screen readers skip what is in an image
	}
	box := newStandIn(role, title, detail)
	box.SetSizeRequest(-1, StandInHeight)
	// It would like to have the width of all stand-ins but can be narrower:
	// neither a size request nor its texts can say that.
	wide := gtk.NewPictureForPaintable(gdk.NewPaintableEmpty(standInWidth-2*standInEdge, 1))
	wide.SetCanShrink(true)
	wide.SetCanTarget(false)
	box.Prepend(wide)
	if page != "" {
		box.LastChild().(*gtk.Label).SetVExpand(false)
		// TRANSLATORS: Button on the stand-in for an image on the web.
		open := gtk.NewButtonWithLabel(i18n.Tr("Open in Browser"))
		open.SetHAlign(gtk.AlignCenter)
		open.SetVExpand(true)
		open.SetVAlign(gtk.AlignStart)
		open.SetTooltipText(shownTarget(page)) // also its description for screen readers
		open.ConnectClicked(func() { openLink(open, page, nil) })
		box.Append(open)
	}
	clamp := adw.NewClamp()
	clamp.SetMaximumSize(standInWidth)
	clamp.SetTighteningThreshold(standInWidth)
	clamp.SetHAlign(gtk.AlignStart)
	clamp.SetVExpand(false) // else it takes the height left over around the text
	clamp.SetChild(box)
	return clamp
}

// formatName is a short name of an image MIME type, e.g. "WebP".
func formatName(mime string) string {
	sub := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.ToLower(mime), "image/")))
	switch sub {
	case "png", "gif", "bmp", "avif", "heic", "heif", "jxl", "tiff":
		return strings.ToUpper(sub)
	case "jpeg", "jpg", "pjpeg":
		return "JPEG"
	case "webp":
		return "WebP"
	case "svg+xml", "svg":
		return "SVG"
	case "x-icon", "vnd.microsoft.icon":
		return "ICO"
	case "":
		return "?"
	}
	return strings.ToUpper(sub)
}
