package imageprep

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// chatBudget is the chat's budget on a server with the default limit.
const chatBudget = 131072 - 512

// sent decodes a prepared image: its MIME type and data.
func sent(t *testing.T, r Result) (string, []byte) {
	t.Helper()
	mime, b64, ok := strings.Cut(strings.TrimPrefix(r.URI, "data:"), ";base64,")
	if !ok || !strings.HasPrefix(r.URI, "data:") {
		t.Fatalf("not a data: URI: %.40q", r.URI)
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	return mime, data
}

func decodedSize(t *testing.T, data []byte) (int, int) {
	t.Helper()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("sent image does not decode: %v", err)
	}
	return cfg.Width, cfg.Height
}

func TestSmallPNGSentAsItIsWithoutMetadata(t *testing.T) {
	plain := encodePNGBytes(t, picture(300, 200, false, true))
	data := withPNGChunks(plain, pngChunk("tEXt", []byte("GPS\x0052.5,13.4")))
	r, err := Prepare(data, chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	mime, out := sent(t, r)
	if mime != "image/png" || !bytes.Equal(out, plain) {
		t.Fatalf("got %s of %d bytes, want the PNG itself without the text chunk (%d bytes)", mime, len(out), len(plain))
	}
	if r.Scaled() || r.Converted != "" || r.FirstFrame || Note(r) != "" {
		t.Fatalf("nothing changed but %+v, note %q", r, Note(r))
	}
}

func TestLargePNGStaysPNGAtMostMaxSize(t *testing.T) {
	data := encodePNGBytes(t, picture(2400, 1600, false, true))
	r, err := Prepare(data, 4<<20)
	if err != nil {
		t.Fatal(err)
	}
	mime, out := sent(t, r)
	w, h := decodedSize(t, out)
	if mime != "image/png" || w != 1500 || h != 1000 || r.W != 1500 || r.H != 1000 || r.FromW != 2400 || r.FromH != 1600 {
		t.Fatalf("got %s %d×%d (result %d×%d from %d×%d), want PNG 1500×1000 from 2400×1600", mime, w, h, r.W, r.H, r.FromW, r.FromH)
	}
	if note := Note(r); !strings.Contains(note, "2400\u202f×\u202f1600 → 1500\u202f×\u202f1000") || r.Converted != "" {
		t.Fatalf("note %q, converted %q", note, r.Converted)
	}
}

func TestTransparentPNGShrinksButStaysPNG(t *testing.T) {
	data := encodePNGBytes(t, picture(1200, 800, true, true))
	r, err := Prepare(data, chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	mime, out := sent(t, r)
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil || mime != "image/png" {
		t.Fatalf("got %s (%v), want a PNG", mime, err)
	}
	if _, _, _, a := img.At(img.Bounds().Dx()-1, 0).RGBA(); a == 0xffff {
		t.Fatal("the transparent half became opaque")
	}
	if !r.Scaled() || len(r.URI) > chatBudget {
		t.Fatalf("%d×%d, %d bytes", r.W, r.H, len(r.URI))
	}
}

func TestOpaquePNGBecomesJPEGOnlyWhenHalfSizeDoesNotFit(t *testing.T) {
	// Noise: even at half the side lengths far above the limit.
	r, err := Prepare(encodePNGBytes(t, picture(1000, 800, true, false)), chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	if mime, _ := sent(t, r); mime != "image/jpeg" || r.Converted != "" {
		t.Fatalf("got %s, converted %q; want a JPEG without a format note", mime, r.Converted)
	}
	// A smooth picture fits as a PNG at a smaller size: it stays a PNG.
	smooth := encodePNGBytes(t, picture(1600, 1000, false, false))
	r, err = Prepare(smooth, len(smooth)/8)
	if err != nil {
		t.Fatal(err)
	}
	if mime, _ := sent(t, r); mime != "image/png" || !r.Scaled() {
		t.Fatalf("got %s at %d×%d, want a smaller PNG", mime, r.W, r.H)
	}
}

func TestJPEGSentWithoutExif(t *testing.T) {
	plain := encodeJPEGBytes(t, picture(640, 480, false, false), 90)
	data := withJPEGSegments(plain, exifSegment(binary.BigEndian, 1), jpegSegment(0xFE, []byte("camera")))
	r, err := Prepare(data, chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	if mime, out := sent(t, r); mime != "image/jpeg" || !bytes.Equal(out, plain) {
		t.Fatalf("got %s of %d bytes, want the JPEG itself without Exif and comment (%d bytes)", mime, len(out), len(plain))
	}
	if Note(r) != "" {
		t.Fatalf("note %q", Note(r))
	}
}

func TestTurnedJPEGIsSentUpright(t *testing.T) {
	// Stored 400×200 with orientation 6 (turn a quarter clockwise): shown 200×400.
	img := picture(400, 200, false, false)
	for y := range 20 { // a red stripe on the stored top edge
		for x := range 400 {
			img.Set(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	data := withJPEGSegments(encodeJPEGBytes(t, img, 95), exifSegment(binary.LittleEndian, 6))
	r, err := Prepare(data, chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	mime, out := sent(t, r)
	if mime != "image/jpeg" || jpegOrientation(out) != 1 {
		t.Fatalf("got %s, orientation %d", mime, jpegOrientation(out))
	}
	got, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := got.Bounds(); b.Dx() != 200 || b.Dy() != 400 || r.Scaled() {
		t.Fatalf("sent %d×%d (result %d×%d from %d×%d), want 200×400 unscaled", b.Dx(), b.Dy(), r.W, r.H, r.FromW, r.FromH)
	}
	// Turned clockwise, the stored top edge is on the right.
	if rr, g, _, _ := got.At(195, 200).RGBA(); rr>>8 < 200 || g>>8 > 80 {
		t.Fatalf("right edge not red (%d, %d): the image was not turned", rr>>8, g>>8)
	}
}

func TestJPEGTooLargeKeepsItsSizeWhenLowerQualityFits(t *testing.T) {
	data := encodeJPEGBytes(t, picture(1200, 800, false, false), 100)
	r, err := Prepare(data, uriLen("image/jpeg", data)*8/10)
	if err != nil {
		t.Fatal(err)
	}
	if mime, out := sent(t, r); mime != "image/jpeg" || bytes.Equal(out, data) || r.Scaled() || Note(r) != "" {
		t.Fatalf("got %s %d×%d, note %q; want a smaller JPEG of the same size without a note", mime, r.W, r.H, Note(r))
	}
}

func TestAnimatedGIFThatFitsIsSentUnchanged(t *testing.T) {
	data := gifBytes(t, 120, 80, 4, false)
	r, err := Prepare(data, chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	if mime, out := sent(t, r); mime != "image/gif" || !bytes.Equal(out, data) || Note(r) != "" {
		t.Fatalf("got %s of %d bytes, note %q", mime, len(out), Note(r))
	}
}

func TestAnimatedGIFTooLargeSendsItsFirstFrame(t *testing.T) {
	data := gifBytes(t, 400, 300, 6, true)
	r, err := Prepare(data, len(data)/3)
	if err != nil {
		t.Fatal(err)
	}
	mime, out := sent(t, r)
	if mime == "image/gif" || !r.FirstFrame {
		t.Fatalf("got %s, first frame %v", mime, r.FirstFrame)
	}
	if _, err := gif.Decode(bytes.NewReader(out)); err == nil {
		t.Fatal("sent data is still a GIF")
	}
	if !strings.Contains(Note(r), "first frame") {
		t.Fatalf("note %q", Note(r))
	}
}

func TestOtherFormatWithoutTransparencyBecomesJPEG(t *testing.T) {
	r, err := Prepare(bmpBytes(picture(320, 240, false, false)), chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	mime, out := sent(t, r)
	if w, h := decodedSize(t, out); mime != "image/jpeg" || w != 320 || h != 240 {
		t.Fatalf("got %s %d×%d", mime, w, h)
	}
	if r.Converted != "BMP" || r.To != "JPEG" || Note(r) != "Inserted as JPEG - not every Mumble client shows BMP" {
		t.Fatalf("converted %q to %q, note %q", r.Converted, r.To, Note(r))
	}
}

const svg = `<?xml version="1.0"?>
<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><rect x="0" y="0" width="100" height="100" fill="#3584e4"/></svg>`

func TestSVGIsDrawnAsPNGWithTransparency(t *testing.T) {
	acceptAll(t)
	r, err := Prepare([]byte(svg), chatBudget)
	if err != nil {
		t.Fatal(err)
	}
	mime, out := sent(t, r)
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil || mime != "image/png" {
		t.Fatalf("got %s (%v)", mime, err)
	}
	if b := img.Bounds(); b.Dx() != 200 || b.Dy() != 100 {
		t.Fatalf("drawn at %d×%d, want 200×100", b.Dx(), b.Dy())
	}
	if _, _, _, a := img.At(150, 50).RGBA(); a != 0 {
		t.Fatal("the empty half is not transparent")
	}
	if r.Converted != "SVG" || r.To != "PNG" {
		t.Fatalf("converted %q to %q", r.Converted, r.To)
	}
}

func TestBrokenSVGSaysSaveAsPNG(t *testing.T) {
	acceptAll(t)
	_, err := Prepare([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect`), chatBudget)
	var notImage *NotImageError
	if !errors.As(err, &notImage) || !notImage.SVG {
		t.Fatalf("got %v, want an unreadable SVG", err)
	}
	if ErrorText(err, "") != "This SVG image can’t be read - save it as PNG first" {
		t.Fatalf("text %q", ErrorText(err, ""))
	}
}

func TestHugeImagesAreRefusedBeforeDecoding(t *testing.T) {
	// Only the header says 10000×6000; there is no image data to decode.
	head := encodePNGBytes(t, picture(1, 1, false, false))[:33]
	binary.BigEndian.PutUint32(head[16:], 10000)
	binary.BigEndian.PutUint32(head[20:], 6000)
	ihdr := head[12:29]
	binary.BigEndian.PutUint32(head[29:], crc32.ChecksumIEEE(ihdr))
	bmp := bmpBytes(picture(2, 2, false, false))
	binary.LittleEndian.PutUint32(bmp[18:], 8000)
	binary.LittleEndian.PutUint32(bmp[22:], uint32(0x100000000-8000)) // -8000: stored top-down
	oldBMP := append([]byte("BM"), make([]byte, 24)...)               // BITMAPCOREHEADER, 16-bit sides
	oldBMP[14] = 12
	binary.LittleEndian.PutUint16(oldBMP[18:], 60000)
	binary.LittleEndian.PutUint16(oldBMP[20:], 1000)
	for _, c := range []struct {
		name, size string
		data       []byte
	}{{"PNG", "10000\u202f×\u202f6000", head}, {"BMP", "8000\u202f×\u202f8000", bmp}, {"old BMP", "60000\u202f×\u202f1000", oldBMP}} {
		_, err := Prepare(c.data, chatBudget)
		if _, decodeErr := Decode(c.data); fmt.Sprint(decodeErr) != fmt.Sprint(err) {
			t.Errorf("%s: Decode says %v, Prepare %v", c.name, decodeErr, err)
		}
		var tooMany *TooManyPixelsError
		if !errors.As(err, &tooMany) {
			t.Errorf("%s: got %v, want TooManyPixelsError", c.name, err)
			continue
		}
		want := "The image is too large (" + c.size + " pixels). Scale it down first, to 1600\u202f×\u202f1000 pixels max."
		if got := ErrorText(err, ""); got != want {
			t.Errorf("%s: text %q, want %q", c.name, got, want)
		}
	}
}

func TestImpossibleBudgetFails(t *testing.T) {
	for name, data := range map[string][]byte{
		"PNG with transparency": encodePNGBytes(t, picture(300, 200, true, true)),
		"JPEG":                  encodeJPEGBytes(t, picture(300, 200, true, false), 90),
	} {
		if _, err := Prepare(data, 200); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: got %v, want ErrTooLarge", name, err)
		}
	}
}

func TestNotAnImage(t *testing.T) {
	_, err := Prepare([]byte("just some text, not an image"), chatBudget)
	var notImage *NotImageError
	if !errors.As(err, &notImage) || notImage.SVG {
		t.Fatalf("got %v", err)
	}
	if got := ErrorText(err, ""); got != "The file may be damaged. Open the image in an image editor and save it as PNG." {
		t.Fatalf("text %q", got)
	}
}

// TestScreenshotFitsChatLimits: a screenshot-sized picture fits the default
// limit and a small one.
func TestScreenshotFitsChatLimits(t *testing.T) {
	data := encodePNGBytes(t, picture(1920, 1080, true, false))
	for _, budget := range []int{chatBudget, 40000 - 512} {
		r, err := Prepare(data, budget)
		if err != nil {
			t.Fatalf("budget %d: %v", budget, err)
		}
		if len(r.URI) > budget {
			t.Fatalf("budget %d: %d bytes", budget, len(r.URI))
		}
		t.Logf("budget %d → %d bytes, %d×%d", budget, len(r.URI), r.W, r.H)
	}
}

// A thumbnail is the image's middle square at the size asked for, also of
// a narrow strip and of an image smaller than that.
func TestThumbnailIsTheMiddleSquare(t *testing.T) {
	red, green := color.NRGBA{R: 255, A: 255}, color.NRGBA{G: 255, A: 255}
	for _, size := range [][2]int{{300, 100}, {100, 300}, {100, 100}, {1500, 3}, {6, 2}} {
		w, h := size[0], size[1]
		s := min(w, h)
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				c := red
				if x >= (w-s)/2 && x < (w-s)/2+s && y >= (h-s)/2 && y < (h-s)/2+s {
					c = green
				}
				img.SetNRGBA(x, y, c)
			}
		}
		pix, err := Thumbnail(encodePNGBytes(t, img), 48)
		if err != nil {
			t.Fatalf("%d×%d: %v", w, h, err)
		}
		if pix.Width() != 48 || pix.Height() != 48 {
			t.Errorf("%d×%d: the thumbnail is %d×%d, want 48×48", w, h, pix.Width(), pix.Height())
		}
		px, stride, n := pix.ReadPixelBytes().Data(), pix.Rowstride(), pix.NChannels()
		for _, at := range [][2]int{{0, 0}, {47, 0}, {24, 24}, {0, 47}, {47, 47}} {
			if p := px[at[1]*stride+at[0]*n:]; p[0] > 8 || p[1] < 247 {
				t.Errorf("%d×%d: pixel %v is %v, want the green middle", w, h, at, p[:3])
			}
		}
	}
	if _, err := Thumbnail([]byte("no picture"), 48); err == nil {
		t.Error("a thumbnail of data that is no image")
	}
}

// acceptAll lets the test open every format, as in the Flatpak.
func acceptAll(t *testing.T) {
	t.Helper()
	orig := accepted
	accepted = func(string) bool { return true }
	t.Cleanup(func() { accepted = orig })
}

const unsupportedText = "Murmel can’t send this format. Open the image in an image editor and save it as PNG."

const xpm = `/* XPM */
static char * x_xpm[] = {"2 2 1 1", ". c #FF0000", "..", ".."};
`

// A format that is not opened here is refused before any decoder sees it,
// also one GdkPixbuf would decode (the SVG, the XPM).
func TestOtherFormatsAreRefused(t *testing.T) {
	for name, data := range map[string]string{
		"SVG": svg, "XPM": xpm, "WMF": "\xd7\xcd\xc6\x9a....", "TIFF": "II*\x00....", "HEIF": "\x00\x00\x00\x20ftypheic", "PNM": "P3 1 1 255 1 2 3",
	} {
		_, err := Prepare([]byte(data), chatBudget)
		_, decodeErr := Decode([]byte(data))
		for _, err := range []error{err, decodeErr} {
			var unsupported *UnsupportedError
			if !errors.As(err, &unsupported) || unsupported.Format != name {
				t.Errorf("%s: got %v, want UnsupportedError", name, err)
			}
			if got := ErrorText(err, "holiday.png"); got != unsupportedText {
				t.Errorf("%s: text %q, want %q", name, got, unsupportedText)
			}
		}
	}
}

// Content that tells no format: the file's name decides whether it is a
// damaged image or one in a format not opened here (TGA has no mark).
func TestUnknownContentIsToldByTheName(t *testing.T) {
	for _, data := range []string{"\x01 not a picture", "just some text"} {
		_, err := Prepare([]byte(data), chatBudget)
		for name, want := range map[string]string{"": UnreadableText(), "a.png": UnreadableText(), "a.jpg": UnreadableText(), "a.tga": unsupportedText, "a.wmf": unsupportedText} {
			if got := ErrorText(err, name); got != want {
				t.Errorf("%q named %q: %q, want %q", data, name, got, want)
			}
		}
	}
}

// Where other decoders are sandboxed, their size is checked once decoded.
func TestSandboxedFormatWithTooManyPixels(t *testing.T) {
	acceptAll(t)
	_, err := Decode([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="8000" height="7000"/>`))
	var tooMany *TooManyPixelsError
	if !errors.As(err, &tooMany) || tooMany.W != 8000 || tooMany.H != 7000 {
		t.Fatalf("got %v, want 8000×7000 refused", err)
	}
}

// Decode turns a JPEG as its stored orientation says.
func TestDecodeTurnsJPEG(t *testing.T) {
	pix, err := Decode(withJPEGSegments(encodeJPEGBytes(t, picture(40, 20, false, false), 90), exifSegment(binary.BigEndian, 6)))
	if err != nil {
		t.Fatal(err)
	}
	if pix.Width() != 20 || pix.Height() != 40 {
		t.Errorf("decoded as %d×%d, want 20×40", pix.Width(), pix.Height())
	}
}

// Where a format's decoder is needed to tell anything, a failure is no
// proof of a damaged file: it may be a missing codec (HEVC for HEIF). The
// text then asks for a PNG instead.
func TestUndecodableSandboxedFormatIsNotCalledDamaged(t *testing.T) {
	acceptAll(t)
	for name, data := range map[string]string{
		"HEIF": "\x00\x00\x00\x18ftypheic\x00\x00\x00\x00heicmif1", "AVIF": "\x00\x00\x00\x18ftypavif\x00\x00\x00\x00avifmif1", "TIFF": "II*\x00\x08\x00\x00\x00",
	} {
		_, err := Prepare([]byte(data), chatBudget)
		var unsupported *UnsupportedError
		if !errors.As(err, &unsupported) || unsupported.Format != name || unsupported.Err == nil {
			t.Errorf("%s: got %v, want UnsupportedError with the decoder's", name, err)
		}
		if got := ErrorText(err, "a.heic"); got != unsupportedText {
			t.Errorf("%s: text %q, want %q", name, got, unsupportedText)
		}
	}
	broken := encodePNGBytes(t, picture(1700, 20, false, false)) // wider than sent: must be decoded
	_, err := Prepare(broken[:len(broken)/2], chatBudget)
	_, decodeErr := Decode(broken[:len(broken)/2])
	for _, err := range []error{err, decodeErr} {
		if ErrorText(err, "a.png") != UnreadableText() {
			t.Errorf("half a PNG: %v, text %q", err, ErrorText(err, "a.png"))
		}
	}
}
