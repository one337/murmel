package imageformat

import (
	"slices"
	"testing"
)

const installed = `[Application]
name=io.github.one337.murmel
runtime=runtime/org.gnome.Platform/x86_64/51

[Instance]
instance-id=123
arch=x86_64

[Context]
shared=network;
`

// Only an installed Flatpak on the GNOME runtime, with nothing that turns
// the sandbox off or adds decoders, is sure to decode in a sandbox.
func TestDecodersSandboxed(t *testing.T) {
	for _, c := range []struct {
		name, info string
		env        map[string]string
		want       bool
	}{
		{"installed Flatpak", installed, nil, true},
		{"no Flatpak", "", nil, false},
		{"sandbox turned off", installed, map[string]string{"GLYCIN_DISABLE_SANDBOX": "i-know-the-risks"}, false},
		{"sandbox variable set to anything", installed, map[string]string{"GLYCIN_DISABLE_SANDBOX": "0"}, false},
		{"other decoders", installed, map[string]string{"GDK_PIXBUF_MODULE_FILE": "/x/loaders.cache"}, false},
		{"build directory", "[Application]\nruntime=runtime/org.gnome.Platform/x86_64/51\n[Instance]\nbuild=true\n", nil, false},
		{"other runtime", "[Application]\nruntime=runtime/org.kde.Platform/x86_64/6.9\n", nil, false},
		{"runtime named elsewhere", "[Application]\nname=x\n[Context]\nruntime=runtime/org.gnome.Platform/x86_64/51\n", nil, false},
	} {
		if got := decodersSandboxed(c.info, func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

var samples = map[string]string{
	"PNG": "\x89PNG\r\n\x1a\n....", "JPEG": "\xff\xd8\xff\xe0", "GIF": "GIF89a", "WebP": "RIFF\x00\x00\x00\x00WEBPVP8 ", "BMP": "BM....",
	"TIFF": "II*\x00....", "JPEG XL": "\xff\x0a..", "QOI": "qoif", "ICO": "\x00\x00\x01\x00\x01\x00", "AVIF": "\x00\x00\x00\x20ftypavif", "HEIF": "\x00\x00\x00\x20ftypheic",
	"SVG": `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`,
	"WMF": "\xd7\xcd\xc6\x9a....", "XPM": "/* XPM */", "DDS": "DDS ", "EXR": "\x76\x2f\x31\x01", "PNM": "P6\n2 2\n255\n",
}

// Formats are told by their content; five are opened everywhere, seven
// only with sandboxed decoders, others never.
func TestFormats(t *testing.T) {
	always := []string{"PNG", "JPEG", "GIF", "WebP", "BMP"}
	sandbox := []string{"TIFF", "AVIF", "HEIF", "JPEG XL", "QOI", "ICO", "SVG"}
	for want, data := range samples {
		if got := Name([]byte(data)); got != want {
			t.Errorf("%q is named %q, want %q", data, got, want)
		}
		if got, w := accepted(want, false), slices.Contains(always, want); got != w {
			t.Errorf("%s without a sandbox: %v, want %v", want, got, w)
		}
		if got, w := accepted(want, true), slices.Contains(always, want) || slices.Contains(sandbox, want); got != w {
			t.Errorf("%s with a sandbox: %v, want %v", want, got, w)
		}
	}
	// One byte is enough for GdkPixbuf's WMF decoder; it names nothing here.
	for _, data := range []string{"", "\x01", "\x01 not a picture", "P7\n", "just text"} {
		if got := Name([]byte(data)); got != "" || accepted(got, true) {
			t.Errorf("%q is named %q", data, got)
		}
	}
}

func TestMIMETypes(t *testing.T) {
	plain, all := mimeTypes(false), mimeTypes(true)
	if want := []string{"image/png", "image/gif", "image/webp", "image/jpeg", "image/bmp", "image/x-bmp", "image/x-MS-bmp"}; !slices.Equal(plain, want) {
		t.Errorf("without a sandbox: %q, want %q", plain, want)
	}
	if !slices.Equal(all[:len(plain)], plain) || !slices.Contains(all, "image/svg+xml") || !slices.Contains(all, "image/heic") || slices.Contains(all, "image/wmf") {
		t.Errorf("with a sandbox: %q", all)
	}
}
