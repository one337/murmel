package richtext

import "testing"

// Only an address for a browser is opened in one.
func TestMissingImagePage(t *testing.T) {
	for src, want := range map[string]string{
		"https://example.org/a.png":   "https://example.org/a.png",
		" HTTP://example.org/a.png\n": "HTTP://example.org/a.png",
		"file:///etc/passwd":          "",
		"mumble://example.org/":       "",
		"mailto:a@example.org":        "",
		"steam://run/1":               "",
		"javascript:alert(1)":         "",
		"//example.org/a.png":         "",
		"a.png":                       "",
		"https:a.png":                 "",
		"data:image/webp;base64,AAAA": "",
	} {
		if got := Missing(src, nil).page(); got != want {
			t.Errorf("%q opens %q, want %q", src, got, want)
		}
	}
}

// A look-alike letter shows in the host, as in the tooltips of links.
func TestMissingImageHost(t *testing.T) {
	if _, detail := Missing("https://ex\u0430mple.org/a.png", nil).Text(); detail != "Image on the web · xn--exmple-4nf.org" {
		t.Errorf("detail %q", detail)
	}
}

// The link around an image on the web stays.
func TestParseLinkedImageOnTheWeb(t *testing.T) {
	got := Parse(`<a href="https://example.org/page"><img src="https://example.org/a.png"/></a>`)
	if len(got) != 2 || got[0].Missing == nil || got[1].Markup != `<a href="https://example.org/page">[image]</a>` {
		t.Errorf("%+v", got)
	}
}
