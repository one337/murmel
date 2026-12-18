// Package imageformat says which image formats Murmel opens, recognised by
// the file's content: those whose size it can check before anything is
// decoded, and in a Flatpak also formats that GdkPixbuf decodes in a
// sandboxed process of its own.
package imageformat

import (
	"bytes"
	"os"
	"strings"
	"sync"
)

// Format is an image format.
type Format struct {
	// Name is the format's name for the user.
	Name string
	// MIME are its MIME types, the usual one first.
	MIME []string
	// sandbox: only where its decoder runs sandboxed.
	sandbox bool
}

// formats are the formats Murmel opens, the ones that keep most first.
var formats = []Format{
	{Name: "PNG", MIME: []string{"image/png"}},
	{Name: "GIF", MIME: []string{"image/gif"}},
	{Name: "WebP", MIME: []string{"image/webp"}},
	{Name: "JPEG", MIME: []string{"image/jpeg"}},
	{Name: "BMP", MIME: []string{"image/bmp", "image/x-bmp", "image/x-MS-bmp"}},
	{Name: "SVG", MIME: []string{"image/svg+xml"}, sandbox: true},
	{Name: "JPEG XL", MIME: []string{"image/jxl"}, sandbox: true},
	{Name: "AVIF", MIME: []string{"image/avif"}, sandbox: true},
	{Name: "HEIF", MIME: []string{"image/heif", "image/heic"}, sandbox: true},
	{Name: "TIFF", MIME: []string{"image/tiff"}, sandbox: true},
	{Name: "QOI", MIME: []string{"image/qoi", "image/x-qoi"}, sandbox: true},
	{Name: "ICO", MIME: []string{"image/vnd.microsoft.icon", "image/x-icon"}, sandbox: true},
}

// sandboxed reports whether GdkPixbuf's decoders run in a sandbox here.
var sandboxed = sync.OnceValue(func() bool {
	info, err := os.ReadFile("/.flatpak-info")
	return err == nil && decodersSandboxed(string(info), os.Getenv)
})

// decodersSandboxed reports whether GdkPixbuf is sure to decode images in
// a sandbox, from the content of /.flatpak-info and the environment.
//
// In an installed Flatpak on the GNOME runtime it does so through glycin,
// which starts its decoders with flatpak-spawn --sandbox and fails if that
// does not work. Elsewhere glycin goes on without a sandbox where the
// system does not allow one, and only prints a warning, so nothing can be
// relied on there; the same when a variable turns the sandbox off or adds
// other decoders, and in a build directory (flatpak-builder --run).
func decodersSandboxed(flatpakInfo string, getenv func(string) string) bool {
	if getenv("GLYCIN_DISABLE_SANDBOX") != "" || getenv("GDK_PIXBUF_MODULE_FILE") != "" {
		return false
	}
	section, gnome := "", false
	for line := range strings.Lines(flatpakInfo) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		switch {
		case section == "[Application]" && key == "runtime":
			gnome = strings.HasPrefix(value, "runtime/org.gnome.Platform/")
		case section == "[Instance]" && key == "build":
			return false
		}
	}
	return gnome
}

// MIMETypes are the MIME types of the formats Murmel opens here, in the
// order in which it prefers them.
func MIMETypes() []string { return mimeTypes(sandboxed()) }

func mimeTypes(sandboxed bool) []string {
	var out []string
	for _, f := range formats {
		if !f.sandbox || sandboxed {
			out = append(out, f.MIME...)
		}
	}
	return out
}

// Accepted reports whether Murmel opens the format of this name (from
// Name) here.
func Accepted(name string) bool { return accepted(name, sandboxed()) }

func accepted(name string, sandboxed bool) bool {
	for _, f := range formats {
		if f.Name == name {
			return !f.sandbox || sandboxed
		}
	}
	return false
}

// Name is the format of image data for the user, also of formats Murmel
// does not open; "" if unknown.
func Name(data []byte) string {
	switch {
	case has(data, "\x89PNG\r\n\x1a\n"):
		return "PNG"
	case has(data, "\xff\xd8\xff"):
		return "JPEG"
	case has(data, "GIF87a", "GIF89a"):
		return "GIF"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "WebP"
	case has(data, "BM"):
		return "BMP"
	case has(data, "II*\x00", "MM\x00*"):
		return "TIFF"
	case has(data, "\xff\x0a", "\x00\x00\x00\x0cJXL \r\n\x87\n"):
		return "JPEG XL"
	case has(data, "qoif"):
		return "QOI"
	case has(data, "\x00\x00\x01\x00"):
		return "ICO"
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		switch string(data[8:12]) {
		case "avif", "avis":
			return "AVIF"
		case "heic", "heix", "heim", "heis", "hevc", "mif1", "msf1":
			return "HEIF"
		}
	case has(data, "\xd7\xcd\xc6\x9a", "\x01\x00\x09\x00", "\x02\x00\x09\x00"):
		return "WMF"
	case has(data, "/* XPM */"):
		return "XPM"
	case has(data, "DDS "):
		return "DDS"
	case has(data, "\x76\x2f\x31\x01"):
		return "EXR"
	case len(data) >= 3 && data[0] == 'P' && data[1] >= '1' && data[1] <= '6' && bytes.IndexByte([]byte(" \t\r\n"), data[2]) >= 0:
		return "PNM"
	case isSVG(data):
		return "SVG"
	}
	return ""
}

func has(data []byte, starts ...string) bool {
	for _, s := range starts {
		if bytes.HasPrefix(data, []byte(s)) {
			return true
		}
	}
	return false
}

// isSVG reports whether data looks like an SVG drawing (possibly after an
// XML declaration and comments).
func isSVG(data []byte) bool {
	head := data[:min(len(data), 4096)]
	s := strings.TrimSpace(strings.TrimPrefix(string(head), "\ufeff"))
	return (strings.HasPrefix(s, "<?xml") || strings.HasPrefix(s, "<svg") || strings.HasPrefix(s, "<!")) &&
		strings.Contains(s, "<svg")
}
