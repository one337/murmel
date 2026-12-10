package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/richtext"
)

// pngData is a w×h PNG in one colour.
func pngData(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{10, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// chatWindowSized is chatWindow in a window width px wide.
func chatWindowSized(t *testing.T, width int) (*View, *bus.Bus) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var v *View
	var win *gtk.Window
	onMain(func() {
		v = NewView(ctx, b, nil)
		win = gtk.NewWindow()
		win.SetDefaultSize(width, 400)
		win.SetChild(v.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(bus.Connected{SelfSession: 1,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 4, Name: "Quiet"}},
		Users:    []bus.UserInfo{{Session: 1, Name: "me", Channel: 4}, {Session: 7, Name: "anna", Channel: 4}},
	})
	waitUntil(t, "the connection", func() bool { return v.bus.State().SelfSession == 1 })
	waitUntil(t, "the window at its width", func() bool { return win.Width() == width })
	return v, b
}

// imageSize is the width of the first image's button in c (the space the
// image takes in the row) and the size of its picture.
func imageSize(c *conversation) (btnW, picW, picH int) {
	onMain(func() {
		f := findWidget(c.list, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-image-button") })
		if f == nil {
			return
		}
		if b, ok := gtk.BaseWidget(f).ComputeBounds(f); ok {
			btnW = int(b.Width() + 0.5) // with padding and border
		}
		p := findWidget(f, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-image") })
		picW, picH = gtk.BaseWidget(p).Width(), gtk.BaseWidget(p).Height()
	})
	return btnW, picW, picH
}

// An image keeps its size while more lines come in below it, when it
// scrolls out of sight and when it is scrolled back into view: received
// and sent, in a narrow and a wide window.
func TestGTKChatImageKeepsItsSize(t *testing.T) {
	needGTK(t)
	for _, width := range []int{360, 600} {
		for _, own := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dpx/own=%v", width, own), func(t *testing.T) {
				v, b := chatWindowSized(t, width)
				html := `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 480, 320)) + `"/>`
				if own {
					onMain(func() {
						v.channel.appendOwn(rowStyle{kind: rowMessage, sender: "me", at: time.Now(),
							blocks: richtext.Parse(html)})
					})
				} else {
					b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: html})
				}
				var listW int
				waitUntil(t, "the image on screen", func() bool {
					f := findWidget(v.channel.list, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-image") })
					listW = gtk.BaseWidget(v.channel.list).Width()
					return f != nil && gtk.BaseWidget(f).Width() > 0
				})
				settleFrames()
				// The image takes at most 360 px; where the list is narrower,
				// the space left beside the row's margins (up to 24 px less
				// than the list). Every later step must show the same size.
				firstW, _, _ := imageSize(v.channel)
				if wide := listW >= chatImageMaxWidth+24; wide && firstW != chatImageMaxWidth ||
					!wide && (firstW > listW || firstW < listW-24) {
					t.Fatalf("first shown: image %d px wide in a %d px list", firstW, listW)
				}
				check := func(when string) {
					t.Helper()
					// The picture in the button keeps the image's aspect
					// ratio (3:2).
					btnW, w, h := imageSize(v.channel)
					if btnW != firstW || w == 0 || h < w*2/3-1 || h > w*2/3+1 {
						t.Errorf("%s: image %d px wide, picture %d×%d; want %d px, picture 3:2", when, btnW, w, h, firstW)
					}
				}
				check("first shown")
				for i := range 3 {
					onMain(func() { v.channel.append(logRow(i)) })
				}
				settleFrames()
				check("after three more lines")
				fill(v.channel)
				adj := v.channel.scroll.VAdjustment()
				waitUntil(t, "the image out of sight", func() bool {
					f := findWidget(v.channel.list, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-image") })
					b, ok := gtk.BaseWidget(f).ComputeBounds(v.channel.scroll)
					return ok && b.Y()+b.Height() < 0
				})
				check("scrolled out of sight")
				onMain(func() { v.channel.pin = false; adj.SetValue(0) })
				settleFrames()
				check("scrolled back")
			})
		}
	}
}
