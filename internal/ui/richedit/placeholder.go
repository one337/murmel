package richedit

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif" // sizes of placeholders
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	_ "golang.org/x/image/webp"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richtext"
)

// newPlaceholder stands in the editor for an image Murmel cannot show. It
// says why and what the image is; the image itself stays in the document
// unchanged. The frame is width wide (the width of images in the editor,
// see Editor.fitPlaceholders) and as high as the image would be shown, or
// richtext.StandInHeight if its size is not known; its text may make it
// higher.
func newPlaceholder(l Line, width int) (*gtk.Box, int) {
	title, detail := richtext.Missing(attr(l, "src"), l.Image).Text()
	// TRANSLATORS: Detail line of the stand-in for an image in the channel
	// description editor; %s says what it is, e.g. "WebP · 1.2 MB". "kept"
	// means: saved unchanged.
	box := richtext.NewStandIn(title, fmt.Sprintf(i18n.Tr("%s · kept"), detail))
	h := richtext.StandInHeight
	if iw, ih, ok := imageSize(l); ok {
		h = ih
		if iw > width {
			h = max(1, ih*width/iw)
		}
	}
	box.SetSizeRequest(width, h)
	// TRANSLATORS: Tooltip of the stand-in for an image in the channel
	// description editor; %s is "Murmel cannot show this image format." or
	// "Murmel does not load images from the web."
	box.SetTooltipText(fmt.Sprintf(i18n.Tr("%s It stays unchanged when you save. Delete or Backspace removes it."), title))
	return box, h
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
