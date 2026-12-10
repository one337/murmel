package chat

import (
	"encoding/base64"
	"fmt"
	"math"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/richtext"
)

// bubbleBox is a bubble's box and its text's box in the row's coordinates.
type bubbleBox struct {
	name         string
	bubble, text [2]float64 // top, bottom
	image        bool
}

func (b bubbleBox) height() float64 { return b.bubble[1] - b.bubble[0] }
func (b bubbleBox) top() float64    { return b.text[0] - b.bubble[0] }
func (b bubbleBox) bottom() float64 { return b.bubble[1] - b.text[1] }

// measureBubbles lays out every bubble row of c and returns its boxes.
func measureBubbles(t *testing.T, where string, c *conversation) []bubbleBox {
	t.Helper()
	var out []bubbleBox
	waitUntil(t, "the bubbles laid out in "+where, func() bool {
		out = out[:0]
		for i, r := range c.hist.items {
			bub := withClass(r.row, "bubble")
			if bub == nil || len(r.texts) == 0 {
				continue
			}
			bb, ok1 := gtk.BaseWidget(bub).ComputeBounds(r.row)
			tb, ok2 := r.texts[0].ComputeBounds(r.row)
			if !ok1 || !ok2 || bb.Height() == 0 || tb.Height() == 0 {
				return false
			}
			out = append(out, bubbleBox{
				name:   fmt.Sprintf("%s row %d (own %v)", where, i, r.st.own),
				bubble: [2]float64{float64(bb.Y()), float64(bb.Y() + bb.Height())},
				text:   [2]float64{float64(tb.Y()), float64(tb.Y() + tb.Height())},
				image:  gtk.BaseWidget(bub).HasCSSClass("image-bubble"),
			})
		}
		return len(out) == len(c.hist.items)
	})
	return out
}

// Every one-line bubble has the same height and the same space above and
// below its text (±1 px): the first, middle and last of a run, one's own
// and other people's, in the channel chat and in a private conversation;
// only the corners differ. Image bubbles have one height too, and their
// caption the same space above it as text in a text bubble.
func TestGTKChatBubblesAreAlike(t *testing.T) {
	needGTK(t)
	display := gdk.DisplayGetDefault()
	sheet := gtk.NewCSSProvider()
	onMain(func() {
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	})
	t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, sheet) }) })
	v, b := chatWindowIn(t, lookBubbles)
	img := `Map<br/><img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 40, 30)) + `"/>`
	for _, m := range []string{"one", "two", "three", img} {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: m})
		b.Emit(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: m})
	}
	waitUntil(t, "the messages", func() bool { return len(v.channel.hist.items) == 4 && len(v.dms) == 1 })
	var dm *conversation
	onMain(func() {
		for _, c := range v.dms {
			dm = c
		}
		for _, c := range []*conversation{v.channel, dm} {
			for _, m := range []string{"mine one", "mine two", "mine three"} {
				c.appendOwn(rowStyle{kind: rowMessage, sender: "me", content: m, own: true, session: 1})
			}
			c.appendOwn(rowStyle{kind: rowMessage, sender: "me", content: "Map", own: true, session: 1,
				blocks: richtext.Parse(img)})
		}
	})
	boxes := measureBubbles(t, "channel", v.channel)
	onMain(func() { v.OpenConversation(7) })
	waitUntil(t, "the private conversation", func() bool { return v.visible() == dm })
	boxes = append(boxes, measureBubbles(t, "private", dm)...)

	var textRef, imageRef *bubbleBox
	for i := range boxes {
		bx := &boxes[i]
		ref := &textRef
		if bx.image {
			ref = &imageRef
		}
		if *ref == nil {
			*ref = bx
		}
		if d := math.Abs(bx.height() - (*ref).height()); d > 1 {
			t.Errorf("%s: %.0f px high, %s %.0f px", bx.name, bx.height(), (*ref).name, (*ref).height())
		}
		if d := math.Abs(bx.top() - textRef.top()); d > 1 {
			t.Errorf("%s: text %.0f px below the top, %s %.0f px", bx.name, bx.top(), textRef.name, textRef.top())
		}
		if !bx.image {
			if d := math.Abs(bx.top() - bx.bottom()); d > 1 {
				t.Errorf("%s: text %.0f px below the top, %.0f px above the bottom", bx.name, bx.top(), bx.bottom())
			}
		}
	}
	if textRef == nil || imageRef == nil {
		t.Fatalf("measured text bubbles %v, image bubbles %v", textRef != nil, imageRef != nil)
	}
}
