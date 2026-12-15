package chat

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richtext"
)

const (
	// infoCollapsedLines is how much of the description shows collapsed
	// (images are cut at the same height).
	infoCollapsedLines = 4
	// infoExpandedMaxPx caps the expanded description; longer ones scroll.
	infoExpandedMaxPx = 360
	// Displayed image bounds inside the description.
	infoImageMaxWidth  = 480
	infoImageMaxHeight = 320
	// heroMinWidth: a description starting with an image at least this
	// wide shows it as a banner (smaller ones would blur when stretched).
	heroMinWidth = 480
	// heroExpandedMaxPx caps the expanded banner (taller images are
	// cropped) so the chat stays usable.
	heroExpandedMaxPx = 480
)

// infoMode is how the description is shown.
type infoMode int

const (
	infoNone   infoMode = iota // no description
	infoNormal                 // text under the header
	infoHero                   // banner image behind the header
	// infoHeroOff: a description with a banner image while the banner is
	// off (banner-height setting): collapsed only its button under the
	// header, expanded the image and the rest below the header.
	infoHeroOff
)

// Banner heights collapsed (banner-height setting), from the window's top
// edge to the bottom of the description's button; a banner is never
// taller than its image nor than a third of the window.
const (
	bannerSmall  = 104
	bannerMedium = 174
	bannerTall   = 214
)

// bannerHeight maps the banner-height setting to the collapsed height
// (0: off). Unknown values count as medium.
func bannerHeight(setting string) int {
	switch setting {
	case "off":
		return 0
	case "small":
		return bannerSmall
	case "tall":
		return bannerTall
	}
	return bannerMedium
}

// channelInfo shows the channel description above the channel chat:
// collapsed to a few lines with the rest fading out, expandable with a
// button. Hidden while the channel has no description.
type channelInfo struct {
	root   *gtk.Box
	scroll *gtk.ScrolledWindow
	view   *gtk.Viewport // in scroll, holds content
	fade   *gtk.Box
	toggle *gtk.Button

	html     string
	content  *gtk.Box
	expanded bool
	// onMode reports how the description is shown, so the page can
	// restyle its header (banner mode runs the content under it).
	onMode func(infoMode)
	// headerHeight is the page header's height (banner sizing).
	headerHeight func() int
	mode         infoMode

	// Banner mode: the first image across the full width, starting at the
	// window's top edge, the rest of the description below it.
	heroRoot   *gtk.Box
	heroPic    *gtk.Picture
	heroSizer  *gtk.Box // sets the banner height; the picture covers it
	heroTex    *gdk.Texture
	heroText   *gtk.Box
	heroToggle *gtk.Button
	// heroImage holds the picture with its scrim and fade; heroScrim
	// darkens it behind the header.
	heroImage *gtk.Overlay
	heroScrim *gtk.Box
	// banner is the collapsed banner height (bannerHeight; 0 = off).
	banner int
	// The toggle sits on the image's faded bottom (heroOnImage), or below
	// the text when an expanded banner has more description.
	heroOnImage *gtk.Box
	heroBelow   *gtk.Box
	toggleBelow bool
	// bottomFade continues the area's colour into the chat: an overlay at
	// the top of the chat (the toolbar puts a gap between top bars and
	// content, which would otherwise show as a stripe).
	bottomFade *gtk.Box
	// lastWidth is the width the overflow was last measured for.
	lastWidth int
}

func newChannelInfo() *channelInfo {
	i := &channelInfo{banner: bannerMedium}
	i.view = richtext.NewViewport()
	i.scroll = gtk.NewScrolledWindow()
	i.scroll.SetChild(i.view)
	i.scroll.SetPropagateNaturalHeight(true)
	i.scroll.AddCSSClass("channel-info-text")

	i.fade = gtk.NewBox(gtk.OrientationVertical, 0)
	i.fade.AddCSSClass("channel-info-fade")
	i.fade.SetVAlign(gtk.AlignEnd)
	i.fade.SetCanTarget(false)

	overlay := gtk.NewOverlay()
	overlay.SetChild(i.scroll)
	overlay.AddOverlay(i.fade)

	i.toggle = gtk.NewButton()
	i.toggle.AddCSSClass("flat")
	i.toggle.AddCSSClass("channel-info-toggle")
	i.toggle.SetHAlign(gtk.AlignCenter)
	i.toggle.ConnectClicked(func() {
		i.expanded = !i.expanded
		i.layout()
	})

	// A click on the collapsed text expands it as well.
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(int, float64, float64) {
		if !i.expanded && i.toggle.Visible() {
			i.expanded = true
			i.layout()
		}
	})
	i.scroll.AddController(click)

	// The colour of the area fades into the chat below it.
	i.bottomFade = gtk.NewBox(gtk.OrientationVertical, 0)
	i.bottomFade.AddCSSClass("channel-info-bottom")
	i.bottomFade.SetVAlign(gtk.AlignStart)
	i.bottomFade.SetCanTarget(false)
	i.bottomFade.SetVisible(false)

	inner := gtk.NewBox(gtk.OrientationVertical, 0)
	inner.AddCSSClass("channel-info")
	inner.Append(overlay)
	inner.Append(i.toggle)

	i.root = gtk.NewBox(gtk.OrientationVertical, 0)
	i.root.Append(inner)
	i.root.SetVisible(false)

	// Banner: picture with a dark scrim behind the header for legibility.
	i.heroPic = gtk.NewPicture()
	i.heroPic.SetContentFit(gtk.ContentFitCover)
	i.heroPic.SetCanShrink(true)
	i.heroPic.SetHExpand(true)
	i.heroScrim = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroScrim.AddCSSClass("channel-hero-scrim")
	i.heroScrim.SetVAlign(gtk.AlignStart)
	i.heroScrim.SetCanTarget(false)
	// The picture is an overlay child: the overlay takes its height from
	// the sizer alone, and the picture covers (and is cropped to) that.
	i.heroSizer = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroImage = gtk.NewOverlay()
	heroImage := i.heroImage
	heroImage.SetChild(i.heroSizer)
	// The picture stops short of the bottom, where the fade is opaque:
	// with fractional scaling its last pixel row would otherwise peek out
	// below the fade as a thin line.
	i.heroPic.SetMarginBottom(heroPicInset)
	heroImage.AddOverlay(i.heroPic)
	heroImage.AddOverlay(i.heroScrim)
	heroImage.SetOverflow(gtk.OverflowHidden)
	// The image's bottom, behind the toggle, fades into the chat colour.
	heroFade := gtk.NewBox(gtk.OrientationVertical, 0)
	heroFade.AddCSSClass("channel-hero-fade")
	heroFade.SetVAlign(gtk.AlignEnd)
	heroFade.SetCanTarget(false)
	heroImage.AddOverlay(heroFade)
	i.heroOnImage = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroOnImage.SetVAlign(gtk.AlignEnd)
	i.heroOnImage.SetHAlign(gtk.AlignCenter)
	heroImage.AddOverlay(i.heroOnImage)
	i.heroText = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroText.AddCSSClass("channel-hero-text")
	i.heroToggle = gtk.NewButton()
	i.heroToggle.AddCSSClass("flat")
	i.heroToggle.AddCSSClass("channel-info-toggle")
	i.heroToggle.SetHAlign(gtk.AlignCenter)
	i.heroToggle.ConnectClicked(func() {
		i.expanded = !i.expanded
		i.layout()
	})
	heroClick := gtk.NewGestureClick()
	heroClick.ConnectReleased(func(int, float64, float64) {
		if !i.expanded && i.heroToggle.Visible() {
			i.expanded = true
			i.layout()
		}
	})
	i.heroPic.AddController(heroClick)
	i.heroBelow = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroBelow.AddCSSClass("channel-hero-text")
	i.heroOnImage.Append(i.heroToggle)
	i.heroRoot = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroRoot.Append(heroImage)
	i.heroRoot.Append(i.heroText)
	i.heroRoot.Append(i.heroBelow)
	i.heroRoot.SetVisible(false)

	// Re-check the overflow when the width changes (text rewraps).
	i.root.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if w := i.scroll.Width(); w != i.lastWidth && w > 0 {
			i.lastWidth = w
			i.layout()
		}
		return true
	})
	i.heroRoot.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		// Width, header and window height (the banner's cap) in one number.
		if w := i.heroRoot.Width() + 1000*i.header() + 1000000*i.windowHeight(); w != i.lastWidth && i.heroRoot.Width() > 0 {
			i.lastWidth = w
			i.layout()
		}
		return true
	})
	return i
}

func (i *channelInfo) header() int {
	if i.headerHeight != nil {
		if h := i.headerHeight(); h > 0 {
			return h
		}
	}
	return 47
}

// set shows a description (Mumble HTML; "" hides the area).
func (i *channelInfo) set(html string) {
	if html == i.html {
		return
	}
	i.html = html
	i.expanded = false
	i.apply()
}

// apply shows i.html in the mode it calls for.
func (i *channelInfo) apply() {
	blocks := richtext.Parse(i.html)
	i.mode = infoNone
	i.heroTex = nil
	if len(blocks) > 0 {
		i.mode = infoNormal
		if blocks[0].Image != nil && richtext.CheckImage(blocks[0].Image, richtext.MaxImageSide) {
			if tex, err := gdk.NewTextureFromBytes(glib.NewBytes(blocks[0].Image)); err == nil && tex.Width() >= heroMinWidth {
				i.mode = infoHero
				if i.banner == 0 {
					i.mode = infoHeroOff
				}
				i.heroTex = tex
				blocks = blocks[1:]
			}
		}
	}
	i.root.SetVisible(i.mode == infoNormal)
	i.heroRoot.SetVisible(i.mode == infoHero || i.mode == infoHeroOff)
	i.heroScrim.SetVisible(i.mode == infoHero)
	i.bottomFade.SetVisible(i.mode == infoNormal)
	if i.onMode != nil {
		i.onMode(i.mode)
	}
	opts := richtext.Options{MaxImageWidth: infoImageMaxWidth, MaxImageHeight: infoImageMaxHeight, Selectable: true}
	switch i.mode {
	case infoNone:
		i.view.SetChild(nil)
		i.content = nil
		return
	case infoHero, infoHeroOff:
		i.heroPic.SetPaintable(i.heroTex)
		for c := i.heroText.FirstChild(); c != nil; c = i.heroText.FirstChild() {
			i.heroText.Remove(c)
		}
		if len(blocks) > 0 {
			i.heroText.Append(richtext.Build(blocks, opts))
		}
		i.content = nil
	default:
		i.content = richtext.Build(blocks, opts)
		i.view.SetChild(i.content)
	}
	i.lastWidth = 0
	i.layout()
}

// heroPicInset is how far the banner picture ends above its faded bottom.
const heroPicInset = 8

// lineSample is two lines of text, measured (never shown) for the height
// of the collapsed description.
const lineSample = "X\nX"

// collapsedHeight is the height of infoCollapsedLines lines of text.
func (i *channelInfo) collapsedHeight() int {
	l := gtk.NewLabel(lineSample)
	_, nat, _, _ := l.Measure(gtk.OrientationVertical, -1)
	return nat * infoCollapsedLines / 2 // lineSample has two lines
}

// layout applies the collapsed/expanded state: collapsed clips the text
// to two lines and fades it out; the toggle appears only when the text is
// longer than that.
func (i *channelInfo) layout() {
	if i.mode == infoHero || i.mode == infoHeroOff {
		i.layoutHero()
		return
	}
	if i.content == nil {
		return
	}
	limit := i.collapsedHeight()
	width := i.scroll.Width()
	if width <= 0 {
		width = 400
	}
	_, natural, _, _ := i.content.Measure(gtk.OrientationVertical, width)
	overflow := natural > limit
	i.toggle.SetVisible(overflow)
	if !overflow {
		i.expanded = false
	}
	if i.expanded {
		i.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
		i.scroll.SetMaxContentHeight(infoExpandedMaxPx)
		i.scroll.SetMinContentHeight(-1)
		i.fade.SetVisible(false)
		i.toggle.SetChild(toggleLabel(i18n.Tr("Show less"), "pan-up-symbolic"))
	} else {
		// External: no scrollbar, the content is clipped at the height.
		i.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyExternal)
		i.scroll.SetMaxContentHeight(limit)
		i.scroll.SetMinContentHeight(min(limit, natural))
		i.scroll.VAdjustment().SetValue(0)
		i.fade.SetVisible(overflow)
		i.toggle.SetChild(toggleLabel(i18n.Tr("Show more"), "pan-down-symbolic"))
	}
}

func toggleLabel(text, icon string) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 4)
	l := gtk.NewLabel(text)
	l.AddCSSClass("caption")
	b.Append(l)
	b.Append(gtk.NewImageFromIconName(icon))
	return b
}

// layoutHero sizes the banner. Collapsed it reaches from the window's top
// edge to the bottom of the description's button, as high as the
// banner-height setting asks (never taller than the image nor than a third
// of the window); with the banner off only the button shows, under the
// header. Expanded it shows the whole image, the rest of the description
// below it.
func (i *channelInfo) layoutHero() {
	if i.heroTex == nil {
		return
	}
	width := i.heroRoot.Width()
	if width <= 0 {
		width = 600
	}
	full := min(heroExpandedMaxPx, width*i.heroTex.Height()/max(1, i.heroTex.Width()))
	hasText := i.heroText.FirstChild() != nil
	off := i.mode == infoHeroOff
	// The button shows when there is more than the collapsed banner: always
	// with the banner off (height 0), where it is the only way to the
	// description.
	more := hasText || full+toggleHeight(i.heroToggle) > i.banner
	i.heroToggle.SetVisible(more)
	if !more {
		i.expanded = false
	}
	_, toggleH, _, _ := i.heroToggle.Measure(gtk.OrientationVertical, -1)
	below := (i.expanded && hasText) || (off && !i.expanded)
	i.placeHeroToggle(below)
	i.heroBelow.SetVisible(below)
	i.heroImage.SetVisible(!off || i.expanded)
	if i.expanded {
		i.heroSizer.SetSizeRequest(-1, full+toggleH)
		i.heroText.SetVisible(hasText)
	} else {
		height := min(i.banner, full+toggleH)
		if h := i.windowHeight(); h > 0 {
			height = min(height, h/3)
		}
		i.heroSizer.SetSizeRequest(-1, max(height, toggleH))
		i.heroText.SetVisible(false)
	}
	i.heroToggle.SetChild(toggleLabel(i18n.Tr("Channel Description"), expandIcon(i.expanded)))
	// The expanded state is "boolean or undefined": GTK reads it as int.
	expanded := int32(0)
	if i.expanded {
		expanded = 1
	}
	i.heroToggle.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateExpanded},
		[]coreglib.Value{*coreglib.NewValue(expanded)})
}

func toggleHeight(b *gtk.Button) int {
	_, h, _, _ := b.Measure(gtk.OrientationVertical, -1)
	return h
}

func expandIcon(expanded bool) string {
	if expanded {
		return "pan-up-symbolic"
	}
	return "pan-down-symbolic"
}

// windowHeight is the height of the window the description is in (0
// while it is not in one).
func (i *channelInfo) windowHeight() int {
	if root := i.heroRoot.Root(); root != nil {
		return gtk.BaseWidget(root).Height()
	}
	return 0
}

// setBanner follows the banner-height setting.
func (i *channelInfo) setBanner(setting string) {
	h := bannerHeight(setting)
	if h == i.banner {
		return
	}
	i.banner = h
	i.apply()
}

// placeHeroToggle moves the banner's toggle below the text (or back
// onto the image).
func (i *channelInfo) placeHeroToggle(below bool) {
	if below == i.toggleBelow {
		return
	}
	if i.toggleBelow {
		i.heroBelow.Remove(i.heroToggle)
		i.heroOnImage.Append(i.heroToggle)
	} else {
		i.heroOnImage.Remove(i.heroToggle)
		i.heroBelow.Append(i.heroToggle)
	}
	i.toggleBelow = below
}
