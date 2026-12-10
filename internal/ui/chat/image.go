package chat

import (
	"encoding/base64"
	"errors"
	"strconv"

	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"

	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/richtext"
)

// defaultImageMessageLength is murmur's default limit for messages that
// carry an image (bytes), used until the server announces its own.
const defaultImageMessageLength = 131072

// imageMarkupOverhead is room left in the image limit for the <img> tag
// and accompanying text.
const imageMarkupOverhead = 512

var errImageTooLarge = errors.New("the image cannot be made small enough for this server")

// notImageError is data that cannot be read as an image; its text is the
// decoder's.
type notImageError struct{ err error }

func (e *notImageError) Error() string { return e.err.Error() }
func (e *notImageError) Unwrap() error { return e.err }

// encodeImage decodes image file data and returns it as a JPEG data: URI that
// fits limit bytes (the server's image message length): it scales the
// image down and lowers the quality step by step until it fits.
// Transparent areas become white (JPEG has no alpha).
func encodeImage(data []byte, limit int) (string, error) {
	src, err := gfileio.Pixbuf(data)
	if err != nil {
		return "", &notImageError{err}
	}
	budget := limit - imageMarkupOverhead
	for _, side := range []int{800, 640, 480, 360, 240, 160} {
		w, h := richtext.Fit(src.Width(), src.Height(), side, side)
		scaled := flatten(src, w, h)
		for _, q := range []int{85, 70, 55, 40} {
			data, err := scaled.SaveToBufferv("jpeg", []string{"quality"}, []string{strconv.Itoa(q)})
			if err != nil {
				return "", err
			}
			uri := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
			if len(uri) <= budget {
				return uri, nil
			}
		}
	}
	return "", errImageTooLarge
}

// flatten scales src to w×h onto an opaque white background.
func flatten(src *gdkpixbuf.Pixbuf, w, h int) *gdkpixbuf.Pixbuf {
	dst := gdkpixbuf.NewPixbuf(gdkpixbuf.ColorspaceRGB, false, 8, w, h)
	dst.Fill(0xffffffff)
	sx := float64(w) / float64(src.Width())
	sy := float64(h) / float64(src.Height())
	src.Composite(dst, 0, 0, w, h, 0, 0, sx, sy, gdkpixbuf.InterpBilinear, 255)
	return dst
}

// EncodeImage scales and compresses image file data into a JPEG data: URI
// that, with some markup around it, fits limit bytes (channel descriptions
// use it too).
func EncodeImage(data []byte, limit int) (string, error) { return encodeImage(data, limit) }
