package chat

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// Every value of the banner-height setting has its height; unknown ones
// count as medium.
func TestBannerHeight(t *testing.T) {
	for v, want := range map[string]int{"off": 0, "small": bannerSmall, "medium": bannerMedium, "tall": bannerTall, "": bannerMedium, "huge": bannerMedium} {
		if got := bannerHeight(v); got != want {
			t.Errorf("%q: %d px, want %d", v, got, want)
		}
	}
	if bannerSmall >= bannerMedium || bannerMedium >= bannerTall {
		t.Error("the heights are not in order")
	}
}

// bannerChat shows the channel chat in a width×height window, following the
// settings st, with a description that starts with a wide image (a banner)
// and has text below it.
func bannerChat(t *testing.T, width, height int, st settings.Settings) (*View, *gtk.Window) {
	t.Helper()
	return bannerChatWith(t, width, height, st, "<p>Be kind.</p>")
}

// bannerChatWith is bannerChat with text after the image ("": none).
func bannerChatWith(t *testing.T, width, height int, st settings.Settings, text string) (*View, *gtk.Window) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var v *View
	var win *gtk.Window
	var sheet *gtk.CSSProvider
	onMain(func() {
		sheet = gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		v = NewView(ctx, b, nil)
		v.UseSettings(ctx, st)
		win = gtk.NewWindow()
		// A size request: Xvfb's 640×480 screen would limit a default size.
		win.SetSizeRequest(width, height)
		win.SetChild(v.Root())
		win.Present()
	})
	t.Cleanup(func() {
		onMain(func() {
			win.Destroy()
			gtk.StyleContextRemoveProviderForDisplay(gdk.DisplayGetDefault(), sheet)
		})
	})
	html := `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 960, 640)) + `"/>` + text
	b.Emit(bus.Connected{SelfSession: 1,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 4, Name: "Quiet", Description: html}},
		Users:    []bus.UserInfo{{Session: 1, Name: "me", Channel: 4}},
	})
	waitUntil(t, "the banner", func() bool { return v.channel.info.mode == infoHero || v.channel.info.mode == infoHeroOff })
	return v, win
}

// toggleText is the text of the description's button and its icon.
func toggleText(i *channelInfo) (text, icon string) {
	box := gtk.BaseWidget(i.heroToggle.Child())
	for c := box.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		switch w := c.(type) {
		case *gtk.Label:
			text = w.Text()
		case *gtk.Image:
			icon = w.IconName()
		}
	}
	return text, icon
}

// Collapsed, the banner is as high as the setting asks, the button at its
// bottom; the setting applies at once.
func TestGTKBannerFollowsTheSetting(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	v, _ := bannerChat(t, 600, 800, st)
	info := v.channel.info
	for _, c := range []struct {
		setting string
		want    int
	}{{"medium", bannerMedium}, {"small", bannerSmall}, {"tall", bannerTall}, {"medium", bannerMedium}} {
		onMain(func() { st.SetBannerHeight(c.setting) })
		waitUntil(t, c.setting+" banner", func() bool { return info.heroImage.Height() == c.want })
		onMain(func() {
			if info.mode != infoHero || !v.channel.header.HasCSSClass("hero-header") || !info.heroScrim.Visible() {
				t.Errorf("%s: mode %d, header styled %v, scrim %v; want the banner behind the header", c.setting, info.mode,
					v.channel.header.HasCSSClass("hero-header"), info.heroScrim.Visible())
			}
			// The button's place (with its margin) ends at the banner's bottom.
			b, ok := info.heroOnImage.ComputeBounds(info.heroImage)
			if !ok || int(b.Y()+b.Height()+0.5) != c.want || !info.heroToggle.IsAncestor(info.heroOnImage) {
				t.Errorf("%s: button's place ends at %v, want at the banner's bottom %d", c.setting, b.Y()+b.Height(), c.want)
			}
		})
	}
}

// A banner is never taller than a third of the window.
func TestGTKBannerAtMostAThirdOfTheWindow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetBannerHeight("tall")
	v, win := bannerChat(t, 600, 330, st)
	info := v.channel.info
	waitUntil(t, "the capped banner", func() bool { return info.heroImage.Height() == 110 })
	onMain(func() { win.SetSizeRequest(600, 800) })
	waitUntil(t, "the banner after the window grew", func() bool { return info.heroImage.Height() == bannerTall })
}

// The button names the description in both states, with an arrow down or
// up, and tells screen readers whether it is expanded.
func TestGTKBannerButton(t *testing.T) {
	needGTK(t)
	v, _ := bannerChat(t, 600, 800, settings.NewMemory())
	info := v.channel.info
	for _, expanded := range []bool{false, true, false} {
		onMain(func() {
			text, icon := toggleText(info)
			wantIcon := "pan-down-symbolic"
			if expanded {
				wantIcon = "pan-up-symbolic"
			}
			if text != "Channel Description" || icon != wantIcon || info.expanded != expanded {
				t.Errorf("expanded %v: %q with %q (state %v)", expanded, text, icon, info.expanded)
			}
			if !gtk.TestAccessibleHasState(info.heroToggle, gtk.AccessibleStateExpanded) {
				t.Error("the button does not tell whether it is expanded")
			}
			info.heroToggle.Emit("clicked")
		})
		settleFrames()
	}
}

// With the banner off there is no banner: the header is a normal one and
// only the button shows below it; expanded, the image and the text show
// below the header, without the dark scrim.
func TestGTKBannerOff(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetBannerHeight("off")
	v, _ := bannerChat(t, 600, 800, st)
	info := v.channel.info
	settleFrames()
	onMain(func() {
		if info.mode != infoHeroOff || v.channel.header.HasCSSClass("hero-header") {
			t.Errorf("mode %d, header styled %v; want no banner", info.mode, v.channel.header.HasCSSClass("hero-header"))
		}
		if info.heroImage.Visible() || !info.heroToggle.Visible() || !info.toggleBelow {
			t.Errorf("image shown %v, button shown %v below %v; want only the button", info.heroImage.Visible(), info.heroToggle.Visible(), info.toggleBelow)
		}
		if text, _ := toggleText(info); text != "Channel Description" {
			t.Errorf("button %q", text)
		}
		info.heroToggle.Emit("clicked")
	})
	waitUntil(t, "the expanded description", func() bool {
		return info.heroImage.Visible() && info.heroImage.Height() > bannerTall && info.heroText.Visible()
	})
	onMain(func() {
		if info.heroScrim.Visible() || v.channel.header.HasCSSClass("hero-header") {
			t.Error("expanded with the banner off, the header has the banner's look")
		}
	})
	// Switching the banner on shows it at once (still expanded); collapsed
	// it has its height.
	onMain(func() { st.SetBannerHeight("medium") })
	waitUntil(t, "the banner", func() bool {
		return info.mode == infoHero && v.channel.header.HasCSSClass("hero-header") && info.heroScrim.Visible()
	})
	onMain(func() { info.heroToggle.Emit("clicked") })
	waitUntil(t, "the collapsed banner", func() bool { return info.heroImage.Height() == bannerMedium })
}

// With the banner off, a description that is only an image still has its
// button: it is the only way to see it.
func TestGTKBannerOffImageOnly(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetBannerHeight("off")
	v, _ := bannerChatWith(t, 600, 800, st, "")
	info := v.channel.info
	settleFrames()
	onMain(func() {
		if !info.heroToggle.Visible() || info.heroImage.Visible() {
			t.Errorf("button shown %v, image shown %v; want only the button", info.heroToggle.Visible(), info.heroImage.Visible())
		}
	})
}
