package richedit

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif" // sizes of placeholders
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strconv"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	_ "golang.org/x/image/webp"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richtext"
)

// placeholderHeight is the height of a placeholder whose image size is
// not known.
const placeholderHeight = 120

// newPlaceholder stands in the editor for an image Murmel cannot show. It
// says why and what the image is; the image itself stays in the document
// unchanged. The frame is width wide (the width of images in the editor,
// see Editor.fitPlaceholders) and as high as the image would be shown, or
// placeholderHeight if its size is not known; its text may make it higher.
func newPlaceholder(l Line, width int) (*gtk.Box, int) {
	title, detail := placeholderText(l)
	// The role can only be given when the box is created.
	b := gtk.NewBuilderFromString(`<interface><object class="GtkBox" id="p">
<property name="accessible-role">img</property></object></interface>`)
	box := b.GetObject("p").Cast().(*gtk.Box)
	box.SetOrientation(gtk.OrientationVertical)
	box.SetSpacing(6)
	box.AddCSSClass("image-placeholder")
	h := placeholderHeight
	if iw, ih, ok := imageSize(l); ok {
		h = ih
		if iw > width {
			h = max(1, ih*width/iw)
		}
	}
	box.SetSizeRequest(width, h)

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

	// TRANSLATORS: Tooltip of the stand-in for an image in the channel
	// description editor; %s is "Murmel cannot show this image format." or
	// "Murmel does not load images from the web."
	box.SetTooltipText(fmt.Sprintf(i18n.Tr("%s It stays unchanged when you save. Delete or Backspace removes it."), title))
	box.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(title), *coreglib.NewValue(detail)})
	return box, h
}

// placeholderText is the placeholder's title (why the image is not shown)
// and its detail line (what it is).
func placeholderText(l Line) (title, detail string) {
	src := strings.TrimSpace(attr(l, "src"))
	if len(src) < 5 || !strings.EqualFold(src[:5], "data:") {
		host := src
		if u, err := url.Parse(src); err == nil && u.Host != "" {
			host = u.Host
		}
		// TRANSLATORS: Detail line of the stand-in for an image on the web in
		// the channel description editor; %s is the image's host, e.g.
		// example.org. "kept" means: saved unchanged.
		return i18n.Tr("Murmel does not load images from the web."), fmt.Sprintf(i18n.Tr("Image on the web · %s · kept"), host)
	}
	if w, h, ok := imageSize(Line{Image: l.Image}); ok && richtext.ImageExtension(l.Image) != "" &&
		(w > richtext.MaxImageSide || h > richtext.MaxImageSide) {
		// TRANSLATORS: Detail line of the stand-in for an image too large to
		// show in the channel description editor: its width and height in
		// pixels and its size (e.g. 1.2 MB). "kept" means: saved unchanged.
		return i18n.Tr("Murmel does not show images this large."), fmt.Sprintf(i18n.Tr("%d × %d px · %s · kept"), w, h, glib.FormatSize(uint64(len(l.Image))))
	}
	meta, payload, _ := strings.Cut(src[5:], ",")
	mime, _, _ := strings.Cut(meta, ";")
	format := formatName(mime)
	size := len(l.Image)
	if size == 0 {
		size = len(payload) * 3 / 4
	}
	// TRANSLATORS: Detail line of the stand-in for an image Murmel cannot
	// show in the channel description editor: the image format (e.g. WebP)
	// and its size (e.g. 1.2 MB). "kept" means: saved unchanged.
	return i18n.Tr("Murmel cannot show this image format."), fmt.Sprintf(i18n.Tr("%s · %s · kept"), format, glib.FormatSize(uint64(size)))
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

// imageSize is the image's size in pixels: its width and height
// attributes, or else what its file says.
func imageSize(l Line) (w, h int, ok bool) {
	aw, errW := strconv.Atoi(strings.TrimSpace(attr(l, "width")))
	ah, errH := strconv.Atoi(strings.TrimSpace(attr(l, "height")))
	if errW == nil && errH == nil && aw > 0 && ah > 0 {
		return aw, ah, true
	}
	if len(l.Image) == 0 {
		return 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(l.Image))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

func attr(l Line, name string) string {
	for _, a := range l.Attrs {
		if strings.EqualFold(a.Name, name) {
			return a.Value
		}
	}
	return ""
}
