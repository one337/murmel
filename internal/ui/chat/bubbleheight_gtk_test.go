package chat

import (
	"encoding/base64"
	"fmt"
	"math"
	"strings"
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
	image, own   bool
	// pos is the bubble's place in its run: first, middle or last (by the
	// tighter corners towards its neighbours).
	pos string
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
			w := gtk.BaseWidget(bub)
			pos := "single"
			switch up, down := w.HasCSSClass("cont-up"), w.HasCSSClass("cont-down"); {
			case !up && down:
				pos = "first"
			case up && down:
				pos = "middle"
			case up && !down:
				pos = "last"
			}
			out = append(out, bubbleBox{
				name:   fmt.Sprintf("%s row %d (own %v, %s)", where, i, r.st.own, pos),
				bubble: [2]float64{float64(bb.Y()), float64(bb.Y() + bb.Height())},
				text:   [2]float64{float64(tb.Y()), float64(tb.Y() + tb.Height())},
				image:  w.HasCSSClass("image-bubble"),
				own:    r.st.own,
				pos:    pos,
			})
		}
		return len(out) == len(c.hist.items)
	})
	return out
}

// Every one-line bubble has the same height and the same space above and
// below its text (±1 px): the first, middle and last of a run, one's own
// and other people's, in the channel chat and in a private conversation
// (each of these 12 cases is measured); only the corners differ. Image bubbles have one height too, and their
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
	// In each conversation: three from anna, three of one's own, then an
	// image from each (runs of three: first, middle, last).
	var dm *conversation
	others := func(m string, n int) {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: m})
		b.Emit(bus.TextMessage{Sender: 7, UserSessions: []uint32{1}, Message: m})
		waitUntil(t, "anna's message", func() bool {
			for _, c := range v.dms {
				dm = c
			}
			return len(v.channel.hist.items) == n && dm != nil && len(dm.hist.items) == n
		})
	}
	mine := func(m string, blocks []richtext.Block) {
		onMain(func() {
			for _, c := range []*conversation{v.channel, dm} {
				c.appendOwn(rowStyle{kind: rowMessage, sender: "me", content: m, own: true, session: 1, blocks: blocks})
			}
		})
	}
	for i, m := range []string{"one", "two", "three"} {
		others(m, i+1)
	}
	for _, m := range []string{"mine one", "mine two", "mine three"} {
		mine(m, nil)
	}
	others(img, 7)
	mine("Map", richtext.Parse(img))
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
	// Every case was measured: both conversations, both sides, all places.
	seen := map[string]bool{}
	for _, bx := range boxes {
		if !bx.image {
			seen[strings.SplitN(bx.name, " ", 2)[0]+fmt.Sprintf(" own=%v %s", bx.own, bx.pos)] = true
		}
	}
	for _, where := range []string{"channel", "private"} {
		for _, own := range []bool{false, true} {
			for _, pos := range []string{"first", "middle", "last"} {
				if k := fmt.Sprintf("%s own=%v %s", where, own, pos); !seen[k] {
					t.Errorf("no one-line bubble measured for %s", k)
				}
			}
		}
	}
}
