package chat

import (
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Every conversation carries a banner under its header: the ones open
// when the banner is set up and those opened later.
func TestGTKBannerUnderEveryHeader(t *testing.T) {
	needGTK(t)
	for _, openFirst := range []bool{true, false} {
		v, _ := chatWindow(t)
		var made []*gtk.Label
		newBanner := func() gtk.Widgetter {
			l := gtk.NewLabel("banner")
			made = append(made, l)
			return l
		}
		onMain(func() {
			if openFirst {
				v.OpenConversation(7)
				v.UseBanner(newBanner)
			} else {
				v.UseBanner(newBanner)
				v.OpenConversation(7)
			}
		})
		waitUntil(t, "the private conversation", func() bool { return len(v.dms) == 1 })
		onMain(func() {
			if len(made) != 2 {
				t.Errorf("open first %v: %d banners for 2 conversations", openFirst, len(made))
				return
			}
			for _, c := range v.all() {
				first := c.banners.FirstChild()
				if first == nil || gtk.BaseWidget(first).Parent() == nil ||
					gtk.BaseWidget(first).NextSibling() != nil {
					t.Errorf("open first %v: %s has no single banner", openFirst, c.page.Tag())
				}
				next := gtk.BaseWidget(c.header).NextSibling()
				if next == nil || coreglib.BaseObject(next).Native() != coreglib.BaseObject(c.banners).Native() ||
					!gtk.BaseWidget(c.banners).IsAncestor(c.page) {
					t.Errorf("open first %v: %s banners are not right under the header", openFirst, c.page.Tag())
				}
			}
		})
	}
}
