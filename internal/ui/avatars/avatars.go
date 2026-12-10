// Package avatars decodes users' uploaded avatars once for every place
// that shows them (channel tree, chat) and asks the server for those it
// announced only by their hash.
package avatars

import (
	"context"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/richtext"
)

// maxAvatarBytes bounds the avatar images decoded (servers limit uploads
// far below this).
const maxAvatarBytes = 4 << 20

// entry is a decoded avatar and the data it came from.
type entry struct {
	data *byte // identity of the decoded bytes (re-decode only on change)
	size int
	tex  gdk.Paintabler // nil: not decodable, the initials are shown
}

// Cache holds the decoded avatars by session and remembers which ones were
// asked for. Both are dropped for a user who leaves and for everyone on
// disconnect. Use on the main loop.
type Cache struct {
	b         *bus.Bus
	decoded   map[uint32]entry
	requested map[uint32]bool
}

// New returns a cache that follows b until ctx ends.
func New(ctx context.Context, b *bus.Bus) *Cache {
	c := &Cache{b: b}
	bus.SubscribeCtx(ctx, b, func(bus.Disconnected) {
		c.decoded, c.requested = nil, nil
	})
	bus.SubscribeCtx(ctx, b, func(ev bus.UserRemoved) {
		delete(c.decoded, ev.Session)
		delete(c.requested, ev.Session)
	})
	return c
}

// Apply shows u's uploaded avatar in a (adw.Avatar crops it to a square
// and rounds it like the initials it replaces), fetching it first if the
// server announced only its hash. Without one, or if it cannot be decoded,
// a keeps the initials.
func (c *Cache) Apply(a *adw.Avatar, u bus.UserInfo) {
	if u.TexturePending && !c.requested[u.Session] {
		if c.requested == nil {
			c.requested = map[uint32]bool{}
		}
		c.requested[u.Session] = true
		c.b.Emit(bus.UserTextureRequested{Session: u.Session})
	}
	tex := c.For(u)
	if tex == nil {
		a.SetCustomImage(nil)
		return
	}
	a.SetCustomImage(tex)
}

// For returns the decoded avatar for u (nil: none), decoding only when its
// image changed.
func (c *Cache) For(u bus.UserInfo) gdk.Paintabler {
	if len(u.Texture) == 0 {
		delete(c.decoded, u.Session)
		return nil
	}
	if e, ok := c.decoded[u.Session]; ok && e.data == &u.Texture[0] && e.size == len(u.Texture) {
		return e.tex
	}
	e := entry{data: &u.Texture[0], size: len(u.Texture), tex: decode(u.Texture)}
	if c.decoded == nil {
		c.decoded = map[uint32]entry{}
	}
	c.decoded[u.Session] = e
	return e.tex
}

// decode decodes an uploaded avatar (PNG, JPEG, GIF or WebP); nil if it is
// refused by richtext.CheckImage or GTK cannot load it (e.g. the raw
// pixels of pre-1.2 clients).
func decode(data []byte) gdk.Paintabler {
	if len(data) == 0 || len(data) > maxAvatarBytes || !richtext.CheckImage(data, richtext.MaxAvatarSide) {
		return nil
	}
	tex, err := gdk.NewTextureFromBytes(glib.NewBytes(data))
	if err != nil || tex == nil {
		return nil
	}
	return tex
}
