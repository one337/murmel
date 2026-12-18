// Package imageprep prepares an image the user attaches to a message or
// inserts into a description: in a format every Mumble client shows (PNG,
// JPEG, GIF), at most MaxWidth×MaxHeight pixels, without metadata and
// within the server's limit. It changes as little as it can: an image
// that already fits is sent as it is, only without its metadata; a PNG
// stays a PNG, and only an image without transparency becomes a JPEG.
package imageprep

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"golang.org/x/image/webp"

	"github.com/one337/murmel/internal/ui/richtext"
)

// The largest image sent, as in the official client.
const (
	MaxWidth  = 1600
	MaxHeight = 1000
)

// maxPixels bounds the images decoded at all (a 50-megapixel image takes
// about 200 MB in memory).
const maxPixels = 50_000_000

// ErrTooLarge: the image cannot be made small enough for the limit.
var ErrTooLarge = errors.New("the image cannot be made small enough for this server")

// TooManyPixelsError: the W×H image is too large to be decoded.
type TooManyPixelsError struct{ W, H int }

func (e *TooManyPixelsError) Error() string {
	return fmt.Sprintf("the image has too many pixels: %d×%d", e.W, e.H)
}

// NotImageError is data that cannot be decoded as an image; its text is
// the decoder's. SVG: the data is an SVG drawing.
type NotImageError struct {
	Err error
	SVG bool
}

func (e *NotImageError) Error() string { return e.Err.Error() }
func (e *NotImageError) Unwrap() error { return e.Err }

// Result is a prepared image and what was changed to send it.
type Result struct {
	// URI is the image as a data: URI, Data the same image file.
	URI  string
	Data []byte
	// FromW×FromH is the original size, W×H the size sent.
	FromW, FromH, W, H int
	// Converted names the original format ("WebP", "SVG", …) when the
	// image was converted because not every client shows that format;
	// To is then the format sent ("PNG" or "JPEG").
	Converted, To string
	// FirstFrame: the animation did not fit; only its first frame is sent.
	FirstFrame bool
}

// Scaled reports whether the image was made smaller.
func (r Result) Scaled() bool { return r.W != r.FromW || r.H != r.FromH }

// Prepare returns the image file data as a data: URI of at most budget
// bytes (see the package comment).
func Prepare(data []byte, budget int) (Result, error) {
	switch {
	case bytes.HasPrefix(data, pngSignature):
		return preparePNG(data, budget)
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return prepareJPEG(data, budget)
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return prepareGIF(data, budget)
	}
	return prepareOther(data, budget)
}

func preparePNG(data []byte, budget int) (Result, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, &NotImageError{Err: err}
	}
	if err := checkPixels(cfg.Width, cfg.Height); err != nil {
		return Result{}, err
	}
	r := Result{FromW: cfg.Width, FromH: cfg.Height, W: cfg.Width, H: cfg.Height}
	if within(cfg.Width, cfg.Height) {
		if stripped, ok := stripPNG(data); ok && uriLen("image/png", stripped) <= budget {
			r.URI, r.Data = uri("image/png", stripped), stripped
			return r, nil
		}
	}
	pix, err := decode(data)
	if err != nil {
		return Result{}, err
	}
	return encodePNG(pix, r, budget)
}

func prepareJPEG(data []byte, budget int) (Result, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, &NotImageError{Err: err}
	}
	if err := checkPixels(cfg.Width, cfg.Height); err != nil {
		return Result{}, err
	}
	orientation := jpegOrientation(data)
	w, h := cfg.Width, cfg.Height
	if orientation >= 5 { // turned by a quarter: the stored sides swap
		w, h = h, w
	}
	r := Result{FromW: w, FromH: h, W: w, H: h}
	if orientation == 1 && within(w, h) {
		if stripped, ok := stripJPEG(data); ok && uriLen("image/jpeg", stripped) <= budget {
			r.URI, r.Data = uri("image/jpeg", stripped), stripped
			return r, nil
		}
	}
	pix, err := decode(data)
	if err != nil {
		return Result{}, err
	}
	return encodeJPEG(pix, r, budget)
}

func prepareGIF(data []byte, budget int) (Result, error) {
	cfg, err := gif.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, &NotImageError{Err: err}
	}
	if err := checkPixels(cfg.Width, cfg.Height); err != nil {
		return Result{}, err
	}
	r := Result{FromW: cfg.Width, FromH: cfg.Height, W: cfg.Width, H: cfg.Height}
	if within(cfg.Width, cfg.Height) && uriLen("image/gif", data) <= budget {
		r.URI, r.Data = uri("image/gif", data), data
		return r, nil
	}
	// Too large: the first image, as a PNG (GIF transparency stays).
	pix, err := decode(data)
	if err != nil {
		return Result{}, err
	}
	r.FirstFrame = gifFrames(data) > 1
	return encodePNG(pix, r, budget)
}

// prepareOther converts a format that not every client shows: with
// transparency to PNG, without to JPEG.
func prepareOther(data []byte, budget int) (Result, error) {
	name := formatName(data)
	if cfg, ok := headerConfig(data); ok {
		if err := checkPixels(cfg.Width, cfg.Height); err != nil {
			return Result{}, err
		}
	}
	var pix *gdkpixbuf.Pixbuf
	var err error
	if name != "" {
		pix, err = decode(data)
	} else {
		pix, name, err = decodeNamed(data)
	}
	if err != nil {
		var notImage *NotImageError
		if errors.As(err, &notImage) {
			notImage.SVG = name == "SVG"
		}
		return Result{}, err
	}
	if err := checkPixels(pix.Width(), pix.Height()); err != nil {
		return Result{}, err
	}
	if name == "" {
		name = "?"
	}
	r := Result{FromW: pix.Width(), FromH: pix.Height(), Converted: name}
	if pix.HasAlpha() {
		return encodePNG(pix, r, budget)
	}
	return encodeJPEG(pix, r, budget)
}

// scales are the steps (of the side lengths) tried until an image fits.
var scales = []float64{1, 0.85, 0.7, 0.6, 0.5, 0.4, 0.3, 0.2, 0.1}

// pngScales are the steps a PNG without transparency tries before it
// becomes a JPEG: down to half the side lengths (a quarter of the area).
const pngScales = 5

// encodePNG encodes pix as a PNG, scaled down until it fits; an image
// without transparency that does not fit at half its size becomes a JPEG.
func encodePNG(pix *gdkpixbuf.Pixbuf, r Result, budget int) (Result, error) {
	w0, h0 := richtext.Fit(pix.Width(), pix.Height(), MaxWidth, MaxHeight)
	alpha := pix.HasAlpha()
	for i, s := range scales {
		if !alpha && i == pngScales {
			break
		}
		w, h := scaled(w0, h0, s)
		data, err := scaleTo(pix, w, h).SaveToBufferv("png", nil, nil)
		if err != nil {
			return Result{}, err
		}
		if uriLen("image/png", data) <= budget {
			r.W, r.H = w, h
			r.URI, r.Data = uri("image/png", data), data
			if r.Converted != "" {
				r.To = "PNG"
			}
			return r, nil
		}
	}
	if alpha {
		return Result{}, ErrTooLarge
	}
	return encodeJPEG(pix, r, budget)
}

// jpegQualities are tried at each size, best first.
var jpegQualities = []int{90, 85, 70, 55, 40}

// encodeJPEG encodes pix as a JPEG (transparent areas become white),
// lowering the quality and then the size until it fits.
func encodeJPEG(pix *gdkpixbuf.Pixbuf, r Result, budget int) (Result, error) {
	w0, h0 := richtext.Fit(pix.Width(), pix.Height(), MaxWidth, MaxHeight)
	for _, s := range scales {
		w, h := scaled(w0, h0, s)
		img := flatten(pix, w, h)
		for _, q := range jpegQualities {
			data, err := img.SaveToBufferv("jpeg", []string{"quality"}, []string{strconv.Itoa(q)})
			if err != nil {
				return Result{}, err
			}
			if uriLen("image/jpeg", data) <= budget {
				r.W, r.H = w, h
				r.URI, r.Data = uri("image/jpeg", data), data
				if r.Converted != "" {
					r.To = "JPEG"
				}
				return r, nil
			}
		}
	}
	return Result{}, ErrTooLarge
}

func scaled(w, h int, s float64) (int, int) {
	return max(1, int(float64(w)*s+0.5)), max(1, int(float64(h)*s+0.5))
}

// scaleTo is pix at w×h (pix itself at its own size).
func scaleTo(pix *gdkpixbuf.Pixbuf, w, h int) *gdkpixbuf.Pixbuf {
	if w == pix.Width() && h == pix.Height() {
		return pix
	}
	return pix.ScaleSimple(w, h, gdkpixbuf.InterpHyper)
}

// flatten scales pix to w×h onto an opaque white background.
func flatten(pix *gdkpixbuf.Pixbuf, w, h int) *gdkpixbuf.Pixbuf {
	dst := gdkpixbuf.NewPixbuf(gdkpixbuf.ColorspaceRGB, false, 8, w, h)
	dst.Fill(0xffffffff)
	sx := float64(w) / float64(pix.Width())
	sy := float64(h) / float64(pix.Height())
	pix.Composite(dst, 0, 0, w, h, 0, 0, sx, sy, gdkpixbuf.InterpHyper, 255)
	return dst
}

// decode decodes image file data with GdkPixbuf, turned as its stored
// orientation says.
func decode(data []byte) (*gdkpixbuf.Pixbuf, error) {
	pix, err := gdkpixbuf.NewPixbufFromStream(context.Background(), gio.NewMemoryInputStreamFromBytes(glib.NewBytes(data)))
	if err != nil {
		return nil, &NotImageError{Err: err}
	}
	return pix.ApplyEmbeddedOrientation(), nil
}

// decodeNamed is decode for a format Murmel does not name itself: the name
// is the one of GdkPixbuf's loader.
func decodeNamed(data []byte) (*gdkpixbuf.Pixbuf, string, error) {
	loader := gdkpixbuf.NewPixbufLoader()
	if err := loader.Write(data); err != nil {
		_ = loader.Close()
		return nil, "", &NotImageError{Err: err}
	}
	if err := loader.Close(); err != nil {
		return nil, "", &NotImageError{Err: err}
	}
	pix := loader.Pixbuf()
	if pix == nil {
		return nil, "", &NotImageError{Err: errors.New("no image")}
	}
	name := ""
	if f := loader.Format(); f != nil {
		name = strings.ToUpper(f.Name())
	}
	return pix.ApplyEmbeddedOrientation(), name, nil
}

// Thumbnail is a side×side preview of image file data: its middle square,
// scaled to that size.
func Thumbnail(data []byte, side int) (*gdkpixbuf.Pixbuf, error) {
	pix, err := decode(data)
	if err != nil {
		return nil, err
	}
	w, h := pix.Width(), pix.Height()
	s := min(w, h)
	return pix.NewSubpixbuf((w-s)/2, (h-s)/2, s, s).ScaleSimple(side, side, gdkpixbuf.InterpHyper), nil
}

func within(w, h int) bool { return w <= MaxWidth && h <= MaxHeight }

func checkPixels(w, h int) error {
	if w <= 0 || h <= 0 {
		return &NotImageError{Err: errors.New("the image has no size")}
	}
	if int64(w)*int64(h) > maxPixels {
		return &TooManyPixelsError{W: w, H: h}
	}
	return nil
}

// headerConfig reads the size from the header of a WebP or BMP image, so
// that a huge one is refused before it is decoded; other formats are
// checked once decoded.
func headerConfig(data []byte) (image.Config, bool) {
	switch formatName(data) {
	case "WebP":
		cfg, err := webp.DecodeConfig(bytes.NewReader(data))
		return cfg, err == nil
	case "BMP":
		// BITMAPINFOHEADER and later: width and height (negative: stored
		// top-down) as 32-bit numbers at bytes 18 and 22.
		if len(data) < 26 || binary.LittleEndian.Uint32(data[14:]) < 40 {
			return image.Config{}, false
		}
		w, h := side(data[18:]), side(data[22:])
		return image.Config{Width: int(min(w, maxPixels+1)), Height: int(min(h, maxPixels+1))}, true
	}
	return image.Config{}, false
}

// side is the length of a BMP side stored as a signed 32-bit number
// (little-endian), without its sign.
func side(b []byte) int64 {
	n := int64(binary.LittleEndian.Uint32(b))
	if n >= 1<<31 {
		n = 1<<32 - n
	}
	return n
}

// formatName names the format of image data for the user ("" if unknown).
func formatName(data []byte) string {
	switch {
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "WebP"
	case bytes.HasPrefix(data, []byte("BM")):
		return "BMP"
	case bytes.HasPrefix(data, []byte("II*\x00")), bytes.HasPrefix(data, []byte("MM\x00*")):
		return "TIFF"
	case bytes.HasPrefix(data, []byte("\xff\x0a")), bytes.HasPrefix(data, []byte("\x00\x00\x00\x0cJXL \r\n\x87\n")):
		return "JPEG XL"
	case bytes.HasPrefix(data, []byte("qoif")):
		return "QOI"
	case bytes.HasPrefix(data, []byte("\x00\x00\x01\x00")):
		return "ICO"
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		switch string(data[8:12]) {
		case "avif", "avis":
			return "AVIF"
		case "heic", "heix", "heim", "heis", "hevc", "mif1", "msf1":
			return "HEIF"
		}
	case isSVG(data):
		return "SVG"
	}
	return ""
}

// isSVG reports whether data looks like an SVG drawing (possibly after an
// XML declaration and comments).
func isSVG(data []byte) bool {
	head := data[:min(len(data), 4096)]
	if len(head) >= 2 && head[0] == 0x1f && head[1] == 0x8b { // gzip: .svgz
		return false
	}
	s := strings.TrimSpace(strings.TrimPrefix(string(head), "\ufeff"))
	return (strings.HasPrefix(s, "<?xml") || strings.HasPrefix(s, "<svg") || strings.HasPrefix(s, "<!")) &&
		strings.Contains(s, "<svg")
}

func uri(mime string, data []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func uriLen(mime string, data []byte) int {
	return len("data:") + len(mime) + len(";base64,") + base64.StdEncoding.EncodedLen(len(data))
}
