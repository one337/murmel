package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/clock"
	"github.com/one337/murmel/internal/ui/richtext"
)

func findWidget(w gtk.Widgetter, match func(gtk.Widgetter) bool) gtk.Widgetter {
	if match(w) {
		return w
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if f := findWidget(c, match); f != nil {
			return f
		}
	}
	return nil
}

func labelsOf(w gtk.Widgetter) string {
	var b strings.Builder
	findWidget(w, func(w gtk.Widgetter) bool {
		if l, ok := coreglib.BaseObject(w).Cast().(*gtk.Label); ok {
			b.WriteString(l.Text() + "\n")
		}
		return false
	})
	return b.String()
}

// TestGTKChatImageOpensWithSenderAndTime: an image in a chat message
// opens over the window with the sender and the time of the message.
func TestGTKChatImageOpensWithSenderAndTime(t *testing.T) {
	needGTK(t)
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := range 40 {
		for y := range 30 {
			img.Set(x, y, color.RGBA{10, 200, 90, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var v *View
	var win *gtk.Window
	var host *gtk.Overlay
	onMain(func() {
		v = NewView(ctx, b, nil)
		host = gtk.NewOverlay()
		host.AddCSSClass(richtext.LightboxHost)
		host.SetChild(v.Root())
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 500)
		win.SetChild(host)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	b.Emit(bus.Connected{SelfSession: 1,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 4, Name: "Quiet"}},
		Users:    []bus.UserInfo{{Session: 1, Name: "me", Channel: 4}, {Session: 7, Name: "anna", Channel: 4}},
	})
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4},
		Message: `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(buf.Bytes()) + `"/>`})
	var btn *gtk.Button
	waitUntil(t, "the image", func() bool {
		f := findWidget(v.channel.list, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-image-button") })
		if f != nil {
			btn = coreglib.BaseObject(f).Cast().(*gtk.Button)
		}
		return btn != nil
	})
	var at string
	onMain(func() {
		at = clock.Time(v.channel.hist.items[len(v.channel.hist.items)-1].st.at)
		btn.Emit("clicked")
	})
	waitUntil(t, "the full-size image", func() bool {
		return findWidget(host, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("lightbox") }) != nil
	})
	onMain(func() {
		lb := findWidget(host, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("lightbox") })
		if got := labelsOf(lb); !strings.Contains(got, "anna\n"+at+"\n") {
			t.Errorf("full-size image shows %q, want the sender and the time %q", got, "anna\n"+at+"\n")
		}
	})
}
