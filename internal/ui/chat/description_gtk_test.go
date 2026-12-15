package chat

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
)

// A description the server sends only as a hash is asked for once while
// it is on its way; a description saved later arrives as a new hash and
// is asked for again, so it shows instead of vanishing.
func TestGTKSavedDescriptionIsFetchedAgain(t *testing.T) {
	needGTK(t)
	v, b := chatWindowSized(t, 600)
	var requests atomic.Int32
	t.Cleanup(bus.Subscribe(b, func(ev bus.ChannelDescriptionRequested) {
		if ev.ChannelID == 4 {
			requests.Add(1)
		}
	}))
	pending := func() {
		b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 4, Name: "Rules", DescriptionPending: true},
			Changed: bus.ChannelChangeDescription})
	}
	arrive := func(html string) {
		b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 4, Name: "Rules", Description: html},
			Changed: bus.ChannelChangeDescription})
	}
	shows := func(text string) func() bool {
		return func() bool { return strings.Contains(v.channel.info.html, text) && v.channel.info.root.Visible() }
	}

	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 4, Name: "Quiet", DescriptionPending: true},
		Changed: bus.ChannelChangeDescription})
	waitUntil(t, "the first request", func() bool { return requests.Load() == 1 })
	// Still on its way when the channel changes otherwise: the view sees it
	// pending once more (the title shows the change) and asks no second time.
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 4, Name: "Rules", DescriptionPending: true},
		Changed: bus.ChannelChangeName})
	waitUntil(t, "the renamed channel", func() bool { return v.channel.heading.Title() == "#Rules" })
	time.Sleep(200 * time.Millisecond) // a second request would have reached the subscriber
	if n := requests.Load(); n != 1 {
		t.Errorf("requests while the description was on its way = %d, want 1", n)
	}
	arrive("<p>First rules</p>")
	waitUntil(t, "the first description", shows("First rules"))

	pending() // saved again: the server announces the new text by its hash
	waitUntil(t, "the request for the saved description", func() bool { return requests.Load() == 2 })
	arrive("<p>Second rules</p>")
	waitUntil(t, "the saved description", shows("Second rules"))
	if n := requests.Load(); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}
