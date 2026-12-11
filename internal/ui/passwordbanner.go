package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// passwordBanners are the banners saying that saved passwords are still in
// the unencrypted file although a keyring could hold them, one under every
// header: the start page's, each conversation's and, in a narrow window
// where it is a page of its own, the sidebar's. They show while
// bus.UnencryptedPasswordsLeft says so. Main loop only.
type passwordBanners struct {
	left    bool
	sidebar *adw.Banner
	start   *adw.Banner
	// others are the banners handed out by NewPasswordBanner; they go
	// with their headers.
	others []weakref.Ref[*adw.Banner]
}

func newPasswordBanners() *passwordBanners {
	return &passwordBanners{sidebar: newPasswordBanner(), start: newPasswordBanner()}
}

// newPasswordBanner builds one banner; its button opens the preferences
// where the passwords are moved to the keyring.
func newPasswordBanner() *adw.Banner {
	b := adw.NewBanner(i18n.Tr("Some saved passwords are not encrypted"))
	b.SetUseMarkup(false)
	b.SetButtonLabel(i18n.Tr("Preferences"))
	b.SetActionName("app.preferences-page")
	b.SetActionTargetValue(glib.NewVariantString(PrefsMovePasswords))
	reveal(b, false)
	return b
}

// reveal shows or hides b. A banner that is not revealed is hidden as
// well: libadwaita only folds it away and still reports it to screen
// readers as visible.
func reveal(b *adw.Banner, on bool) {
	b.SetRevealed(on)
	b.SetVisible(on)
}

// add hands out a banner that follows the state.
func (p *passwordBanners) add() *adw.Banner {
	b := newPasswordBanner()
	reveal(b, p.left)
	p.others = append(p.others, weakref.New(b))
	return b
}

// show applies left, and whether the sidebar is a page of its own.
func (p *passwordBanners) show(left, narrow bool) {
	p.left = left
	reveal(p.sidebar, left && narrow)
	reveal(p.start, left)
	kept := p.others[:0]
	for _, r := range p.others {
		if b, ok := r.Get(); ok {
			reveal(b, left)
			kept = append(kept, r)
		}
	}
	clear(p.others[len(kept):])
	p.others = kept
}

// NewPasswordBanner returns a banner for a header outside the window's own
// pages (each conversation has one). It shows, like the window's, while
// saved passwords are still unencrypted next to a keyring. Main loop only.
func (w *Window) NewPasswordBanner() gtk.Widgetter { return w.passwordBanners.add() }
