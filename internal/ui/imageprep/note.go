package imageprep

import (
	"errors"
	"fmt"
	"strings"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/gfileio"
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

// ErrorText tells the user why an image cannot be read or prepared and what to do;
// "" for errors without a text of their own here (the caller has its own
// for those).
func ErrorText(err error) string {
	var notImage *NotImageError
	var tooMany *TooManyPixelsError
	switch {
	case errors.Is(err, gfileio.ErrTooLarge):
		// TRANSLATORS: Shown below “Image not attached” or “Image not inserted”: the file is larger than the %d megabytes read at all.
		return fmt.Sprintf(i18n.Tr("The file is too large (over %d MB). Save the image smaller or as JPEG."), gfileio.MaxImageBytes>>20)
	case errors.As(err, &tooMany):
		// TRANSLATORS: Shown below “Image not attached” or “Image not inserted”: the image's width × height, then the largest size that is needed, in pixels.
		return fmt.Sprintf(i18n.Tr("The image is too large (%d\u202f×\u202f%d pixels). Scale it down first, to %d\u202f×\u202f%d pixels max."),
			tooMany.W, tooMany.H, MaxWidth, MaxHeight)
	case errors.As(err, &notImage) && notImage.SVG:
		// TRANSLATORS: Shown when an SVG drawing cannot be converted for sending.
		return i18n.Tr("This SVG image can’t be read – save it as PNG first")
	case errors.As(err, &notImage):
		return UnreadableText()
	}
	return ""
}

// UnreadableText is for an image that cannot be decoded.
func UnreadableText() string {
	// TRANSLATORS: Shown below “Image not attached” or “Image not inserted” when an image cannot be decoded.
	return i18n.Tr("The file may be damaged. Open the image in an image editor and save it as PNG.")
}
