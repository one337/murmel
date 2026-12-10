package avatars

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/one337/murmel/internal/bus"
)

// pngAvatar is a small PNG (not square: adw.Avatar crops).
func pngAvatar(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 24))
	for x := range 40 {
		for y := range 24 {
			img.Set(x, y, color.RGBA{R: uint8(x * 6), G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecode(t *testing.T) {
	if decode(pngAvatar(t)) == nil {
		t.Error("PNG avatar not decoded")
	}
	// Raw pixels of pre-1.2 clients, garbage and empty data fall back to
	// the initials.
	for name, data := range map[string][]byte{
		"empty":   nil,
		"garbage": []byte("definitely not an image"),
		"raw":     make([]byte, 600*60*4/16),
	} {
		if decode(data) != nil {
			t.Errorf("%s: decoded, want fallback", name)
		}
	}
}

// An avatar is decoded once per image: asking again for the same data gives
// the same texture, new data a new one, and no data none.
func TestForDecodesEachImageOnce(t *testing.T) {
	c := &Cache{b: bus.New(nil)}
	u := bus.UserInfo{Session: 7, Name: "anna", Texture: pngAvatar(t)}
	first := c.For(u)
	if first == nil {
		t.Fatal("avatar not decoded")
	}
	if again := c.For(u); glib.BaseObject(again).Native() != glib.BaseObject(first).Native() {
		t.Error("the same image was decoded again")
	}
	u.Texture = pngAvatar(t)
	if changed := c.For(u); changed == nil || glib.BaseObject(changed).Native() == glib.BaseObject(first).Native() {
		t.Error("a new image did not give a new texture")
	}
	u.Texture = nil
	if c.For(u) != nil {
		t.Error("without an image there is still a texture")
	}
	if _, ok := c.decoded[7]; ok {
		t.Error("the decoded avatar is kept after the image was removed")
	}
}
