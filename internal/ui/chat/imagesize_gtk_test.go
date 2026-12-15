package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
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
// and sent, in a narrow and a wide window, in both looks (at most 360 px
// wide in the classic look, 240 px in a bubble).
func TestGTKChatImageKeepsItsSize(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookClassic, lookBubbles} {
		maxW := chatImageMaxWidth
		if l == lookBubbles {
			maxW = bubbleImageMaxWidth
		}
		for _, width := range []int{360, 600} {
			for _, own := range []bool{false, true} {
				t.Run(fmt.Sprintf("look%d/%dpx/own=%v", l, width, own), func(t *testing.T) {
					v, b := chatWindowSized(t, width)
					onMain(func() { v.setLook(l) })
					html := `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 480, 320)) + `"/>`
					if own {
						onMain(func() {
							v.channel.appendOwn(rowStyle{kind: rowMessage, sender: "me", at: time.Now(),
								blocks: richtext.Parse(html), session: 1, own: true})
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
					// than the list) and, in the classic look, the sender's
					// avatar. Every later step must show the same size.
					firstW, _, _ := imageSize(v.channel)
					room := listW
					if l == lookClassic {
						room -= classicAvatarPx + 8
					}
					if wide := room >= maxW+24; wide && firstW != maxW ||
						!wide && (firstW > room || firstW < room-24) {
						t.Fatalf("first shown: image %d px wide in a %d px list (%d px beside the avatar)", firstW, listW, room)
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
}

// wholeImage reports how the first image under root is shown: the width
// it takes (button with padding), whether its picture fills the button and
// keeps the image's aspect ratio (3:2), and the picture's size.
func wholeImage(root gtk.Widgetter) (width int, whole bool, picW, picH int) {
	f := findWidget(root, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-image-button") })
	if f == nil {
		return 0, false, 0, 0
	}
	if b, ok := gtk.BaseWidget(f).ComputeBounds(f); ok {
		width = int(b.Width() + 0.5)
	}
	p := findWidget(f, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-image") })
	picW, picH = gtk.BaseWidget(p).Width(), gtk.BaseWidget(p).Height()
	whole = picW > 0 && picW == gtk.BaseWidget(f).Width() && picH >= picW*2/3-1 && picH <= picW*2/3+1
	return width, whole, picW, picH
}

// An image in a long channel description is shown whole, collapsed and
// on the description's page (which then scrolls), and after scrolling it.
func TestGTKDescriptionImageKeepsItsSize(t *testing.T) {
	needGTK(t)
	v, b := chatWindowSized(t, 600)
	long := strings.Repeat("<p>A line of the channel rules that is long enough to wrap in the window.</p>", 12)
	html := long + `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 600, 400)) + `"/>` + long
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 4, Name: "Quiet", Description: html}, Changed: bus.ChannelChangeDescription})
	info := v.channel.info
	waitUntil(t, "the description", func() bool { return info.content != nil && info.toggle.Visible() })
	settleFrames()
	check := func(when string, root func() gtk.Widgetter) {
		t.Helper()
		var width, avail, w, h int
		var whole bool
		onMain(func() {
			width, whole, w, h = wholeImage(root())
			avail = gtk.BaseWidget(root()).Width()
		})
		// At most infoImageMaxWidth, else the description's width.
		if !whole || width != min(infoImageMaxWidth, avail) && (width > avail || width < avail-24) {
			t.Errorf("%s: image %d px wide (description %d px), picture %d×%d; want the whole image at full width", when, width, avail, w, h)
		}
	}
	check("collapsed", func() gtk.Widgetter { return info.content })
	onMain(func() { info.toggle.Emit("clicked") })
	waitUntil(t, "the page", func() bool { return info.open && info.pageText.IsDrawable() })
	settleFrames()
	page := func() gtk.Widgetter { return info.pageText.FirstChild() }
	check("on the page", page)
	onMain(func() {
		adj := info.pageScroll.VAdjustment()
		adj.SetValue(adj.Upper())
	})
	settleFrames()
	check("scrolled to the end", page)
}
