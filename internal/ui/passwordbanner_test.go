package ui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/atspitest"
)

// The banners follow whether passwords are left unencrypted: the start
// page's and every handed-out one always, the sidebar's only while the
// window is narrow. A banner handed out later starts in the current state.
func TestGTKPasswordBannersFollowTheState(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	w := app.window
	var other *adw.Banner
	onMain(func() { other = w.NewPasswordBanner().(*adw.Banner) })
	shown := func(want [3]bool, what string) {
		t.Helper()
		waitMain(t, what, func() bool {
			return [3]bool{w.passwordBanners.start.Revealed(), w.passwordBanners.sidebar.Revealed(),
				other.Revealed()} == want
		})
	}
	onMain(func() {
		if w.passwordBanners.start.Revealed() || w.passwordBanners.sidebar.Revealed() || other.Revealed() {
			t.Error("a banner shows before anything was reported")
		}
		if !w.passwordBanners.start.IsAncestor(w.stack) ||
			!w.passwordBanners.sidebar.IsAncestor(w.sidebarPage) {
			t.Error("the banners are not on the start page and the sidebar")
		}
	})
	b.Emit(bus.UnencryptedPasswordsLeft{Left: true})
	shown([3]bool{true, false, true}, "the banners of a wide window")
	onMain(func() { w.setCollapsed(true) })
	shown([3]bool{true, true, true}, "the sidebar's banner in a narrow window")
	onMain(func() {
		if later := w.NewPasswordBanner().(*adw.Banner); !later.Revealed() {
			t.Error("a banner handed out later does not show")
		}
	})
	b.Emit(bus.UnencryptedPasswordsLeft{Left: false})
	shown([3]bool{false, false, false}, "no banner once the passwords are moved")
	onMain(func() { w.setCollapsed(false) })
	b.Emit(bus.UnencryptedPasswordsLeft{Left: true})
	shown([3]bool{true, false, true}, "the banners of a wide window again")
}

// The banner names the problem and its button opens the preferences at
// the row that moves the passwords to the keyring.
func TestGTKPasswordBannerButton(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	var pages []string
	onMain(func() { app.OnPreferences(func(page string) { pages = append(pages, page) }) })
	b.Emit(bus.UnencryptedPasswordsLeft{Left: true})
	start := app.window.passwordBanners.start
	waitMain(t, "the banner", start.Revealed)
	onMain(func() {
		if !hasLabel(start, "Some saved passwords are not encrypted") {
			t.Error("the banner does not name the problem")
		}
		button := findButton(start, "Preferences")
		if button == nil {
			t.Error("no Preferences button in the banner")
			return
		}
		coreglib.BaseObject(button).Emit("clicked")
	})
	if len(pages) != 1 || pages[0] != PrefsMovePasswords {
		t.Errorf("opened %q", pages)
	}
}

// findButton returns the button below w labelled label, or nil.
func findButton(w gtk.Widgetter, label string) *gtk.Button {
	if b, ok := w.(*gtk.Button); ok && b.Label() == label {
		return b
	}
	for child := gtk.BaseWidget(w).FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if b := findButton(child, label); b != nil {
			return b
		}
	}
	return nil
}

// Screen readers find a banner only while it shows: a banner that is not
// shown is not on screen for them either. Asked over AT-SPI itself.
func TestGTKPasswordBannerOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKPasswordBannerOverATSPI") {
		return
	}
	_, b := testApp(t)
	root := atspitest.Root(t)
	const text = "Some saved passwords are not encrypted"
	showing := func() (n int) {
		for _, o := range root.Find("", text) {
			if o.Showing() {
				n++
			}
		}
		return n
	}
	settle := func(what string, ok func(n int) bool) {
		t.Helper()
		n := -1
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if n = showing(); ok(n) {
				return
			}
		}
		t.Fatalf("%s: %d objects named like the banner show", what, n)
	}
	time.Sleep(time.Second) // the window is up and announced
	settle("before anything was reported", func(n int) bool { return n == 0 })
	b.Emit(bus.UnencryptedPasswordsLeft{Left: true})
	settle("passwords left unencrypted", func(n int) bool { return n > 0 })
	b.Emit(bus.UnencryptedPasswordsLeft{Left: false})
	settle("the passwords moved", func(n int) bool { return n == 0 })
}
