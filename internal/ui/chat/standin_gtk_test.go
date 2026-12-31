package chat

import (
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/atspitest"
)

// Screen readers get the reason, the kind of image and, with the button, the whole
// address of an image that is not shown; asked over AT-SPI.
func TestGTKStandInIsReadOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKStandInIsReadOverATSPI") {
		return
	}
	const addr = "https://pictures.example.org/a/b.png?c=d"
	v, b, _ := chatWindowWith(t)
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{0}, Message: `<img src="` + addr + `"/>`})
	waitUntil(t, "the message", func() bool { return len(v.channel.hist.items) == 1 })
	root := atspitest.Root(t)
	for name, want := range map[string]struct{ role, description string }{
		"Murmel does not load images from the web.": {"group", "Image on the web · pictures.example.org"},
		"Open in Browser": {"button", addr},
	} {
		var got []string
		found := false
		for _, n := range root.Find("", name) {
			got = append(got, n.Role()+": "+n.Description())
			found = found || n.Role() == want.role && n.Description() == want.description
		}
		if !found {
			t.Errorf("%q is read as %q, want %s: %s", name, got, want.role, want.description)
		}
	}
}
