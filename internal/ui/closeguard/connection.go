package closeguard

import (
	"context"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Subject is the user or channel a question is about.
type Subject interface{ Known(st bus.State) bool }

// Texts tell the user why a question closed: the connection it was asked in
// Ended, or the user or channel it is about is Gone.
type Texts struct{ Ended, Gone string }

// CloseWithout closes d, a short question about subject, as soon as there is
// nothing left to answer, and tells the user. Closed this way, d gives its
// close response, so nothing is sent.
func CloseWithout(d *adw.AlertDialog, b *bus.Bus, subject Subject, texts Texts) {
	conn := b.State().Conn
	ref := weakref.New(d)
	over := false
	ctx, cancel := context.WithCancel(context.Background())
	// Answered, d closes only a moment later: what the answer brings about,
	// such as the user's leaving, must not count.
	d.ConnectResponse(func(string) { over = true })
	d.ConnectClosed(cancel)
	check := func() {
		st := b.State()
		if over || subject.Known(st) {
			return
		}
		over = true
		text := texts.Gone
		if st.Connection != bus.StateConnected || st.Conn != conn {
			text = texts.Ended
		}
		b.Emit(bus.NotSent{Text: text})
		// Not from inside the handler: closing ends its subscription.
		glib.IdleAdd(func() { ref.Do(func(d *adw.AlertDialog) { d.ForceClose() }) })
	}
	bus.SubscribeCtx(ctx, b, func(bus.Disconnected) { check() })
	bus.SubscribeCtx(ctx, b, func(bus.UserRemoved) { check() })
	bus.SubscribeCtx(ctx, b, func(bus.ChannelRemoved) { check() })
}
