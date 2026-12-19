package chat

import (
	"context"
	"encoding/base64"
	"strings"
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

// toggleText is the text of one of the description's buttons and its icon.
func toggleText(b *gtk.Button) (text, icon string) {
	box := gtk.BaseWidget(b.Child())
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
		waitUntil(t, c.setting+" banner", func() bool { return info.heroImage.root.Height() == c.want })
		onMain(func() {
			if info.mode != infoHero || !v.channel.header.HasCSSClass("hero-header") || !info.heroImage.scrim.Visible() {
				t.Errorf("%s: mode %d, header styled %v, scrim %v; want the banner behind the header", c.setting, info.mode,
					v.channel.header.HasCSSClass("hero-header"), info.heroImage.scrim.Visible())
			}
			// The button's place (with its margin) ends at the banner's bottom.
			b, ok := info.heroOnImage.ComputeBounds(info.heroImage.root)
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
	waitUntil(t, "the capped banner", func() bool { return info.heroImage.root.Height() == 110 })
	onMain(func() { win.SetSizeRequest(600, 800) })
	waitUntil(t, "the banner after the window grew", func() bool { return info.heroImage.root.Height() == bannerTall })
}

// The button names the description with an arrow down and tells screen
// readers whether its page is open.
func TestGTKBannerButton(t *testing.T) {
	needGTK(t)
	v, _ := bannerChat(t, 600, 800, settings.NewMemory())
	info := v.channel.info
	for _, open := range []bool{false, true, false} {
		onMain(func() {
			text, icon := toggleText(info.heroToggle)
			if text != "Channel Description" || icon != "pan-down-symbolic" || info.open != open {
				t.Errorf("open %v: %q with %q (page open %v)", open, text, icon, info.open)
			}
			// The value is checked over AT-SPI in the probe: GTK has no
			// getter for it.
			if !gtk.TestAccessibleHasState(info.heroToggle, gtk.AccessibleStateExpanded) ||
				!gtk.TestAccessibleHasState(info.closeButton, gtk.AccessibleStateExpanded) {
				t.Error("a button does not tell whether the description is open")
			}
			if open {
				info.closeButton.Emit("clicked")
			} else {
				info.heroToggle.Emit("clicked")
			}
		})
		settleFrames()
	}
}

// With the banner off there is no banner: the header is a normal one and
// only the button shows below it; on the page the image is part of the
// description, without the dark scrim.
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
		if info.heroRoot.IsDrawable() || info.clip.IsDrawable() || !info.toggle.IsDrawable() {
			t.Errorf("image shown %v, text shown %v, button shown %v; want only the button", info.heroRoot.IsDrawable(), info.clip.IsDrawable(), info.toggle.IsDrawable())
		}
		if text, _ := toggleText(info.toggle); text != "Channel Description" {
			t.Errorf("button %q", text)
		}
		info.toggle.Emit("clicked")
	})
	// On the page the image is part of the description, without the
	// banner's look.
	waitUntil(t, "the page with the image", func() bool {
		// The image (960×640) whole at the page's width, without its margins.
		want := min(heroExpandedMaxPx, (info.page.Width()-2*pageImageMargin)*2/3)
		return info.open && info.pageOff.IsDrawable() && info.pagePic.Height() == want && want > bannerTall && info.pageText.IsDrawable()
	})
	onMain(func() {
		if info.pageHero.root.Visible() || info.pageSpacer.Visible() || v.channel.header.HasCSSClass("hero-header") {
			t.Error("on the page with the banner off, the header has the banner's look")
		}
	})
	// Switching the banner on shows it at once (the page stays open);
	// closed, the banner has its height.
	onMain(func() { st.SetBannerHeight("medium") })
	waitUntil(t, "the banner", func() bool {
		return info.mode == infoHero && v.channel.header.HasCSSClass("hero-header") && info.pageHero.root.IsDrawable() && !info.pageOff.Visible()
	})
	onMain(func() { info.closeButton.Emit("clicked") })
	waitUntil(t, "the collapsed banner", func() bool { return info.heroImage.root.Height() == bannerMedium })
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
		if !info.toggle.IsDrawable() || info.heroRoot.IsDrawable() {
			t.Errorf("button shown %v, image shown %v; want only the button", info.toggle.IsDrawable(), info.heroRoot.IsDrawable())
		}
	})
}

// descriptionBottom is how far the collapsed description reaches from the
// window's top edge: to the bottom of its button, or of its text.
func descriptionBottom(win *gtk.Window, info *channelInfo) int {
	b, ok := info.root.ComputeBounds(win)
	if !ok {
		return -1
	}
	return int(b.Y() + b.Height() + 0.5)
}

// Text, and images too small for a banner, take the same height as a
// banner: from the window's top edge to the button's bottom as the setting
// asks, at once when it changes. Off, only the button is left.
func TestGTKDescriptionFollowsTheSetting(t *testing.T) {
	needGTK(t)
	small := `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 300, 260)) + `"/>`
	for name, html := range map[string]string{"text": longRules, "small image, then text": small + longRules, "text, then image": "<p>Hello</p>" + small + longRules} {
		st := settings.NewMemory()
		v, _, win, _ := infoChat(t, 600, 800, st, html)
		info := v.channel.info
		for _, c := range []struct {
			setting string
			want    int
		}{{"medium", bannerMedium}, {"small", bannerSmall}, {"tall", bannerTall}} {
			onMain(func() { st.SetBannerHeight(c.setting) })
			waitUntil(t, name+", "+c.setting, func() bool { return info.toggle.IsDrawable() && descriptionBottom(win, info) == c.want })
			onMain(func() {
				if info.mode != infoNormal || !info.clip.IsDrawable() || !info.fade.IsDrawable() {
					t.Errorf("%s, %s: mode %d, text %v, fading out %v", name, c.setting, info.mode, info.clip.IsDrawable(), info.fade.IsDrawable())
				}
			})
		}
		onMain(func() { st.SetBannerHeight("off") })
		waitUntil(t, name+", off", func() bool { return !info.clip.IsDrawable() && info.toggle.IsDrawable() })
		settleFrames()
		onMain(func() {
			if got, most := descriptionBottom(win, info), info.top()+toggleHeight(info.toggle); got != most {
				t.Errorf("%s, off: %d px high, want only header and button, %d px", name, got, most)
			}
			info.toggle.Emit("clicked")
		})
		waitUntil(t, name+": the page", func() bool { return info.open && info.page.IsDrawable() })
	}
}

// Text shorter than the height makes the description shorter: it shows
// whole, without the button; off, the button is there for it as well.
func TestGTKShortDescription(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		html    string
		setting string
	}{
		{"<p>Hello</p>", "tall"}, {"<p>Hello</p>", "small"},
		// Two lines fit into the small height once the button is gone.
		{"one<br/>two", "small"},
		{"1<br/>2<br/>3<br/>4<br/>5<br/>6", "medium"},
	} {
		st := settings.NewMemory()
		st.SetBannerHeight(c.setting)
		v, _, win, _ := infoChat(t, 600, 800, st, c.html)
		info := v.channel.info
		waitUntil(t, c.html, func() bool { return info.clip.IsDrawable() && !info.toggle.IsDrawable() })
		settleFrames()
		onMain(func() {
			lines := strings.Count(c.html, "<br/>") + 1
			want := info.top() + lines*lineHeight()
			if h, _ := v.channel.header.ComputeBounds(win); info.top() != int(h.Y()+h.Height()+0.5)+textPadding {
				t.Errorf("the text begins at %d px, the header ends at %v", info.top(), h.Y()+h.Height())
			}
			if got := descriptionBottom(win, info); got < want-lines || got > want+lines || got > bannerHeight(c.setting) {
				t.Errorf("%s, %s: %d px high, want %d lines, %d px", c.html, c.setting, got, lines, want)
			}
			if info.fade.IsDrawable() {
				t.Errorf("%s, %s: text that shows whole fades out", c.html, c.setting)
			}
			st.SetBannerHeight("off")
		})
		waitUntil(t, c.html+", off", func() bool { return !info.clip.IsDrawable() && info.toggle.IsDrawable() })
	}
}

// Text takes at most a third of the window, too.
func TestGTKDescriptionAtMostAThirdOfTheWindow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetBannerHeight("tall")
	v, _, win, _ := infoChat(t, 600, 420, st, longRules)
	info := v.channel.info
	waitUntil(t, "the capped text", func() bool { return descriptionBottom(win, info) == 140 && info.toggle.IsDrawable() })
	onMain(func() { win.SetSizeRequest(600, 800) })
	waitUntil(t, "the text after the window grew", func() bool { return descriptionBottom(win, info) == bannerTall })

	// The lowest window still shows some text.
	v, _, low, _ := infoChat(t, 600, 100, st, longRules)
	info = v.channel.info
	waitUntil(t, "the text in the lowest window", func() bool {
		return low.Height() > 0 && descriptionBottom(low, info) == low.Height()/3 && info.clip.IsDrawable() && info.toggle.IsDrawable()
	})
}

// lineHeight is the height of one line of text.
func lineHeight() int {
	_, nat, _, _ := gtk.NewLabel("X").Measure(gtk.OrientationVertical, -1)
	return nat
}
