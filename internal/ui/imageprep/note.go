package imageprep

import (
	"errors"
	"fmt"
	"strings"

	"github.com/one337/murmel/internal/i18n"
)

// Note says what was changed to send the image, one line per change; ""
// when it is sent as it was (apart from its metadata and, for a JPEG,
// a lower quality).
func Note(r Result) string {
	var lines []string
	if r.Converted != "" {
		// TRANSLATORS: Shown below an attached or inserted image that was converted. The first %s is the format sent (PNG or JPEG), the second the image's own format (WebP, SVG, …).
		lines = append(lines, fmt.Sprintf(i18n.Tr("Inserted as %s – not every Mumble client shows %s"), r.To, r.Converted))
	}
	if r.Scaled() {
		// TRANSLATORS: Shown below an attached or inserted image that was made smaller: the original width × height → the size sent, in pixels.
		lines = append(lines, fmt.Sprintf(i18n.Tr("Image scaled down: %d\u202f×\u202f%d → %d\u202f×\u202f%d"), r.FromW, r.FromH, r.W, r.H))
	}
	if r.FirstFrame {
		// TRANSLATORS: Shown below an attached or inserted animated image that was too large for the server.
		lines = append(lines, i18n.Tr("Animation too large for the server – only its first frame"))
	}
	return strings.Join(lines, "\n")
}

// ErrorText is a short text for the user about an image that cannot be
// prepared; "" for errors without a text of their own here (the caller
// has its own for those).
func ErrorText(err error) string {
	var notImage *NotImageError
	switch {
	case errors.Is(err, ErrTooManyPixels):
		// TRANSLATORS: Shown when an attached or inserted image is too large to be prepared (more than 50 megapixels).
		return i18n.Tr("This image has too many pixels")
	case errors.As(err, &notImage) && notImage.SVG:
		// TRANSLATORS: Shown when an SVG drawing cannot be converted for sending.
		return i18n.Tr("This SVG image can’t be read – save it as PNG first")
	}
	return ""
}
