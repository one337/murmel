package chat

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// edges returns where the content of r (without its margins) starts and
// ends in c's visible area (main loop only).
func (c *conversation) edges(r *chatRow) (top, bottom float64) {
	content := r.row.Child()
	if c.look == lookClassic {
		content = gtk.BaseWidget(content).FirstChild()
	}
	b, ok := gtk.BaseWidget(content).ComputeBounds(c.scroll)
	if !ok {
		return math.NaN(), math.NaN()
	}
	return float64(b.Y()), float64(b.Y() + b.Height())
}

// Below the newest message there is as much space as between two groups of
// messages, in both looks, in the channel and in private, narrow and wide;
// the view at its end shows all of it, also after Jump to latest.
func TestGTKSpaceBelowTheNewestMessage(t *testing.T) {
	needGTK(t)
	var sheet *gtk.CSSProvider
	onMain(func() {
		sheet = gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	})
	t.Cleanup(func() {
		onMain(func() { gtk.StyleContextRemoveProviderForDisplay(gdk.DisplayGetDefault(), sheet) })
	})
	for _, look := range []string{"bubbles", "classic"} {
		for _, private := range []bool{false, true} {
			for _, width := range []int{360, 760} {
				t.Run(fmt.Sprintf("%s private=%v %d px", look, private, width), func(t *testing.T) {
					v, b, _, _ := lockWindow(t, width, perms(textAllowed), perms(textAllowed))
					st := settings.NewMemory()
					st.SetChatMessages(look)
					ctx, cancel := context.WithCancel(context.Background())
					t.Cleanup(cancel)
					c := v.channel
					onMain(func() {
						v.UseSettings(ctx, st)
						if private {
							v.OpenConversation(7)
							c = v.visible()
						}
					})
					for i := range 15 {
						m := bus.TextMessage{Sender: 7, Message: fmt.Sprintf("message %d", i)}
						if private {
							m.UserSessions = []uint32{1}
						} else {
							m.ChannelIDs = []uint32{4}
						}
						b.Emit(m)
					}
					waitUntil(t, "the messages", func() bool { return len(c.hist.items) >= 15 })
					n := len(c.hist.items)
					onMain(func() {
						c.composer.buffer.SetText("mine")
						c.composer.Submit()
					})
					waitUntil(t, "one's own message", func() bool { return len(c.hist.items) == n+1 })
					check := func(when string) {
						t.Helper()
						waitShown(t, c, when)
						onMain(func() {
							_, before := c.edges(c.hist.items[n-1])
							top, bottom := c.edges(c.hist.items[n])
							between, below := top-before, float64(c.scroll.Height())-bottom
							if math.Abs(between-below) > 0.5 || between < 5 {
								t.Errorf("%s: %v px below the newest message, %v px between two groups", when, below, between)
							}
							if adj := c.scroll.VAdjustment(); adj.Upper()-adj.PageSize()-adj.Value() > 0.5 || adj.Upper() <= adj.PageSize() {
								t.Errorf("%s: not at the end (%v + %v of %v)", when, adj.Value(), adj.PageSize(), adj.Upper())
							}
						})
					}
					check("a new message")
					onMain(func() { c.scroll.VAdjustment().SetValue(0) })
					waitFrames(t, c.scroll, 2)
					onMain(func() { c.jump.Child().(*gtk.Button).Emit("clicked") })
					check("Jump to latest")
				})
			}
		}
	}
}
