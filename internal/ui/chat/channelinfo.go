package chat

import (
	"fmt"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richedit"
	"github.com/one337/murmel/internal/ui/richtext"
)

const (
	// Displayed image bounds inside the description.
	infoImageMaxWidth  = 480
	infoImageMaxHeight = 320
	// heroMinWidth: a description starting with an image at least this
	// wide shows it as a banner (smaller ones would blur when stretched).
	heroMinWidth = 480
	// heroExpandedMaxPx caps the banner on the description's page (taller
	// images are cropped).
	heroExpandedMaxPx = 480
	// pageImageMargin is the space around the image on the description's
	// page with the banner off.
	pageImageMargin = 12
)

// infoMode is how the description is shown.
type infoMode int

const (
	infoNone   infoMode = iota // no description
	infoNormal                 // text under the header
	infoHero                   // banner image behind the header
	// infoHeroOff: a description with a banner image while the banner is
	// off (banner-height setting): above the chat only its button under
	// the header, on the page the image as part of the description.
	infoHeroOff
)

// Heights of the collapsed description (banner-height setting), from the
// window's top edge to the bottom of the description's button, the same
// for a banner, text and smaller images; it is never taller than what it
// shows nor than a third of the window.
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

// channelInfo shows the channel description: above the channel chat
// collapsed (its beginning fading out, or the banner image), with a button
// that opens the whole description on its own page over the messages
// (the conversation switches to it, see openInfo). Hidden while the
// channel has no description.
type channelInfo struct {
	root   *gtk.Box
	scroll *gtk.ScrolledWindow
	view   *gtk.Viewport // in scroll, holds content
	fade   *gtk.Box
	clip   *gtk.Overlay // scroll with fade
	toggle *gtk.Button

	html    string
	content *gtk.Box
	// open: the description's page is shown.
	open bool
	// onOpen shows the page (a click on a button or on the collapsed
	// description).
	onOpen func()
	// byKey: the button was activated with the keyboard, its click follows.
	byKey bool
	// onMode reports how the description is shown, so the page can
	// restyle its header (banner mode runs the content under it).
	onMode func(infoMode)
	// headerHeight is the header's height, read every frame; headerBottom
	// is where the header ends, from the window's top edge.
	headerHeight, headerBottom func() int
	mode                       infoMode

	// Banner mode: the first image across the full width, starting at the
	// window's top edge, with the description's button on its bottom.
	heroRoot *gtk.Box
	heroTex  *gdk.Texture
	// hasText: the description has more than its banner image.
	hasText    bool
	heroToggle *gtk.Button
	// heroImage holds the picture with its scrim and fade.
	heroImage *heroImage
	// banner is the collapsed height (bannerHeight; 0 = off: only the
	// button).
	banner int
	// The banner's button sits on the image's faded bottom.
	heroOnImage *gtk.Box
	// bottomFade continues the area's colour into the chat: an overlay at
	// the top of the chat (the toolbar puts a gap between top bars and
	// content, which would otherwise show as a stripe).
	bottomFade *gtk.Box
	// lastWidth is what the collapsed description was last laid out for
	// (see measure).
	lastWidth int

	// The page: one scroll area with the image and the text, the button
	// that closes it below. With the banner on, the image starts at the
	// window's top edge over pageSpacer and shrinks to the banner's
	// height while the text scrolls under it.
	page       *gtk.Box
	pageScroll *gtk.ScrolledWindow
	pageSpacer *gtk.Box
	pageHero   *heroImage
	// Banner off: the image as part of the description, whole, as high as
	// pageOffSizer asks.
	pageOff      *gtk.Overlay
	pageOffSizer *gtk.Box
	pagePic      *gtk.Picture
	pageText     *gtk.Box
	closeButton  *gtk.Button
	// news tells about messages that came while the page is open; a click
	// on it shows them (onNews).
	news       *gtk.Revealer
	newsButton *gtk.Button
	newsCount  int
	onNews     func()
	pageWidth  int
}

// heroImage is a banner picture cropped to the height of its sizer, with
// a dark scrim at the top (behind the header) and its bottom faded into
// the chat colour.
type heroImage struct {
	root  *gtk.Overlay
	sizer *gtk.Box
	pic   *gtk.Picture
	scrim *gtk.Box
}

func newHeroImage() *heroImage {
	h := &heroImage{}
	h.pic = gtk.NewPicture()
	h.pic.SetContentFit(gtk.ContentFitCover)
	h.pic.SetCanShrink(true)
	h.pic.SetHExpand(true)
	h.scrim = gtk.NewBox(gtk.OrientationVertical, 0)
	h.scrim.AddCSSClass("channel-hero-scrim")
	h.scrim.SetVAlign(gtk.AlignStart)
	h.scrim.SetCanTarget(false)
	// The picture is an overlay child: the overlay takes its height from
	// the sizer alone, and the picture covers (and is cropped to) that.
	h.sizer = gtk.NewBox(gtk.OrientationVertical, 0)
	h.root = gtk.NewOverlay()
	h.root.SetChild(h.sizer)
	// The picture stops short of the bottom, where the fade is opaque:
	// with fractional scaling its last pixel row would otherwise peek out
	// below the fade as a thin line.
	h.pic.SetMarginBottom(heroPicInset)
	h.root.AddOverlay(h.pic)
	h.root.AddOverlay(h.scrim)
	h.root.SetOverflow(gtk.OverflowHidden)
	fade := gtk.NewBox(gtk.OrientationVertical, 0)
	fade.AddCSSClass("channel-hero-fade")
	fade.SetVAlign(gtk.AlignEnd)
	fade.SetCanTarget(false)
	h.root.AddOverlay(fade)
	return h
}

func newChannelInfo() *channelInfo {
	i := &channelInfo{banner: bannerMedium}
	i.view = richtext.NewViewport()
	i.scroll = gtk.NewScrolledWindow()
	i.scroll.SetChild(i.view)
	i.scroll.SetPropagateNaturalHeight(true)
	i.scroll.AddCSSClass("channel-info-text")
	// No scrollbar: the content is clipped at the collapsed height.
	i.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyExternal)

	i.fade = gtk.NewBox(gtk.OrientationVertical, 0)
	i.fade.AddCSSClass("channel-info-fade")
	i.fade.SetVAlign(gtk.AlignEnd)
	i.fade.SetCanTarget(false)

	i.clip = gtk.NewOverlay()
	i.clip.SetChild(i.scroll)
	i.clip.AddOverlay(i.fade)

	i.toggle = gtk.NewButton()
	i.toggle.AddCSSClass("flat")
	i.toggle.AddCSSClass("channel-info-toggle")
	i.toggle.SetHAlign(gtk.AlignCenter)
	i.toggle.SetChild(toggleLabel(i18n.Tr("Channel Description"), "pan-down-symbolic"))
	i.toggle.ConnectActivate(i.keyActivated)
	i.toggle.ConnectClicked(i.requestOpen)

	// A click on the collapsed text opens the description as well.
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(int, float64, float64) {
		if i.toggle.Visible() {
			i.requestOpen()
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
	inner.Append(i.clip)
	inner.Append(i.toggle)

	i.root = gtk.NewBox(gtk.OrientationVertical, 0)
	i.root.Append(inner)
	i.root.SetVisible(false)

	// Banner: picture with a dark scrim behind the header for legibility.
	i.heroImage = newHeroImage()
	i.heroOnImage = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroOnImage.SetVAlign(gtk.AlignEnd)
	i.heroOnImage.SetHAlign(gtk.AlignCenter)
	i.heroImage.root.AddOverlay(i.heroOnImage)
	i.heroToggle = gtk.NewButton()
	i.heroToggle.AddCSSClass("flat")
	i.heroToggle.AddCSSClass("channel-info-toggle")
	i.heroToggle.SetHAlign(gtk.AlignCenter)
	i.heroToggle.SetChild(toggleLabel(i18n.Tr("Channel Description"), "pan-down-symbolic"))
	i.heroToggle.ConnectActivate(i.keyActivated)
	i.heroToggle.ConnectClicked(i.requestOpen)
	heroClick := gtk.NewGestureClick()
	heroClick.ConnectReleased(func(int, float64, float64) {
		if i.heroToggle.Visible() {
			i.requestOpen()
		}
	})
	i.heroImage.pic.AddController(heroClick)
	i.heroOnImage.Append(i.heroToggle)
	i.heroRoot = gtk.NewBox(gtk.OrientationVertical, 0)
	i.heroRoot.Append(i.heroImage.root)
	i.heroRoot.SetVisible(false)

	i.buildPage()
	setExpanded(i.toggle, false)
	setExpanded(i.heroToggle, false)

	// Lay out again when the width (text rewraps), the header or the
	// window's height (the cap) changes.
	for _, root := range []*gtk.Box{i.root, i.heroRoot} {
		root.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			if root.Width() == 0 {
				return true
			}
			if m := i.measure(root.Width()); m != i.lastWidth {
				i.lastWidth = m
				i.layout()
			}
			return true
		})
	}
	i.page.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if w := i.page.Width() + 1000000*i.windowHeight(); w != i.pageWidth && i.page.Width() > 0 {
			i.pageWidth = w
			i.layoutPage()
		}
		return true
	})
	return i
}

// buildPage builds the description's page (see channelInfo).
func (i *channelInfo) buildPage() {
	i.pageSpacer = gtk.NewBox(gtk.OrientationVertical, 0)
	i.pagePic = gtk.NewPicture()
	i.pagePic.SetContentFit(gtk.ContentFitContain)
	i.pagePic.SetCanShrink(true)
	// The picture is an overlay child, as in heroImage: its own natural
	// height (the image's at full width) would make it taller.
	i.pageOffSizer = gtk.NewBox(gtk.OrientationVertical, 0)
	i.pageOff = gtk.NewOverlay()
	i.pageOff.SetChild(i.pageOffSizer)
	i.pageOff.AddOverlay(i.pagePic)
	i.pageOff.SetMarginStart(pageImageMargin)
	i.pageOff.SetMarginEnd(pageImageMargin)
	i.pageOff.SetMarginTop(pageImageMargin)
	i.pageText = gtk.NewBox(gtk.OrientationVertical, 0)
	i.pageText.AddCSSClass("channel-page-text")
	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.Append(i.pageSpacer)
	body.Append(i.pageOff)
	body.Append(i.pageText)
	view := richtext.NewViewport()
	view.SetChild(body)
	i.pageScroll = gtk.NewScrolledWindow()
	i.pageScroll.SetChild(view)
	i.pageScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	i.pageScroll.SetVExpand(true)
	i.pageScroll.AddCSSClass("chat-scroll")
	i.pageScroll.VAdjustment().ConnectValueChanged(i.shrinkPageHero)

	i.pageHero = newHeroImage()
	i.pageHero.root.SetVAlign(gtk.AlignStart)
	i.pageHero.root.SetCanTarget(false)

	i.newsButton = gtk.NewButton()
	i.newsButton.AddCSSClass("suggested-action")
	i.newsButton.AddCSSClass("pill")
	i.newsButton.ConnectClicked(func() {
		if i.onNews != nil {
			i.onNews()
		}
	})
	i.news = gtk.NewRevealer()
	i.news.SetChild(i.newsButton)
	i.news.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	i.news.SetHAlign(gtk.AlignCenter)
	i.news.SetVAlign(gtk.AlignEnd)
	i.news.SetMarginBottom(12)

	overlay := gtk.NewOverlay()
	overlay.SetChild(i.pageScroll)
	overlay.AddOverlay(i.pageHero.root)
	overlay.AddOverlay(i.news)
	overlay.SetVExpand(true)

	i.closeButton = gtk.NewButton()
	i.closeButton.AddCSSClass("flat")
	i.closeButton.AddCSSClass("channel-info-toggle")
	i.closeButton.SetHAlign(gtk.AlignCenter)
	i.closeButton.SetChild(toggleLabel(i18n.Tr("Channel Description"), "pan-up-symbolic"))
	setExpanded(i.closeButton, true)
	bar := gtk.NewBox(gtk.OrientationVertical, 0)
	bar.AddCSSClass("channel-info")
	bar.AddCSSClass("channel-page-bar")
	bar.Append(i.closeButton)

	i.page = gtk.NewBox(gtk.OrientationVertical, 0)
	i.page.Append(overlay)
	i.page.Append(bar)

	// The first click or key on the page shows the text cursor.
	click := gtk.NewGestureClick()
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(int, float64, float64) { i.showCaret(true) })
	i.page.AddController(click)
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(uint, uint, gdk.ModifierType) bool {
		i.showCaret(true)
		return false
	})
	i.page.AddController(keys)
}

// showCaret shows or hides the text cursor in the page's text; the
// keyboard focus stays where it is.
func (i *channelInfo) showCaret(show bool) {
	if show {
		i.pageText.RemoveCSSClass("caret-hidden")
	} else {
		i.pageText.AddCSSClass("caret-hidden")
	}
}

// measure puts all the collapsed description's size depends on into one
// number.
func (i *channelInfo) measure(width int) int {
	header := 0
	if i.headerHeight != nil {
		header = i.headerHeight()
	}
	return width + 10000*header + 10000000*i.windowHeight()
}

// keyActivated notes that a button was activated with the keyboard: GTK
// emits clicked after it, for the pointer clicked alone.
func (i *channelInfo) keyActivated() { i.byKey = true }

// requestOpen opens the page. The focus goes to its text; opened with the
// pointer, the text cursor stays hidden until the page is used.
func (i *channelInfo) requestOpen() {
	byKey := i.byKey
	i.byKey = false
	if i.onOpen != nil && !i.open {
		i.showCaret(byKey)
		i.onOpen()
	}
}

// top is where the collapsed text begins, from the window's top edge.
func (i *channelInfo) top() int {
	if i.headerBottom != nil {
		if h := i.headerBottom(); h > 0 {
			return h + textPadding
		}
	}
	return 47 + textPadding
}

// set shows a description (Mumble HTML; "" hides the area).
func (i *channelInfo) set(html string) {
	if html == i.html {
		return
	}
	i.html = html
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
	i.hasText = len(blocks) > 0
	i.showCollapsed()
	i.heroImage.scrim.SetVisible(i.mode == infoHero)
	i.bottomFade.SetVisible(i.mode == infoNormal || i.mode == infoHeroOff)
	if i.onMode != nil {
		i.onMode(i.mode)
	}
	for c := i.pageText.FirstChild(); c != nil; c = i.pageText.FirstChild() {
		i.pageText.Remove(c)
	}
	opts := richtext.Options{MaxImageWidth: infoImageMaxWidth, MaxImageHeight: infoImageMaxHeight, Selectable: true,
		CopyTable: richedit.CleanTable, Excerpt: richedit.Excerpts(i.html)}
	if i.hasText {
		i.pageText.Append(richtext.Build(blocks, opts))
	}
	i.pageText.SetVisible(i.hasText)
	switch i.mode {
	case infoNone:
		i.view.SetChild(nil)
		i.content = nil
		return
	case infoHero, infoHeroOff:
		i.heroImage.pic.SetPaintable(i.heroTex)
		i.pageHero.pic.SetPaintable(i.heroTex)
		i.pagePic.SetPaintable(i.heroTex)
		i.view.SetChild(nil)
		i.content = nil
	default:
		i.content = richtext.Build(blocks, opts)
		i.view.SetChild(i.content)
	}
	i.lastWidth = 0
	i.pageWidth = 0
	i.layout()
	i.layoutPage()
}

// showCollapsed shows the collapsed description in its mode, unless the
// page is open.
func (i *channelInfo) showCollapsed() {
	i.root.SetVisible((i.mode == infoNormal || i.mode == infoHeroOff) && !i.open)
	i.heroRoot.SetVisible(i.mode == infoHero && !i.open)
}

// setOpen records whether the page is shown: the collapsed description
// hides meanwhile, the page starts at its top without news.
func (i *channelInfo) setOpen(open bool) {
	i.open = open
	i.showCollapsed()
	setExpanded(i.toggle, open)
	setExpanded(i.heroToggle, open)
	if open {
		i.pageScroll.VAdjustment().SetValue(0)
		i.newsCount = 0
		i.news.SetRevealChild(false)
		i.layoutPage()
	}
}

// addNews counts a message for the page (opening it starts at none).
func (i *channelInfo) addNews() {
	i.newsCount++
	i.newsButton.SetLabel(fmt.Sprintf(i18n.TrN("%d new message", "%d new messages", i.newsCount), i.newsCount))
	i.news.SetRevealChild(true)
}

// heroPicInset is how far the banner picture ends above its faded bottom.
const heroPicInset = 8

// The space above and beside the collapsed text (.channel-info).
const (
	textPadding     = 2
	textSidePadding = 12
)

// layout sizes the collapsed description: from the window's top edge to
// the bottom of the button as high as the setting asks, at most a third of
// the window, the text clipped and fading out. Text that fits into that
// height without the button shows whole, as high as it is. Off, only the
// button shows.
func (i *channelInfo) layout() {
	if i.mode == infoHero {
		i.layoutHero()
		return
	}
	if i.mode == infoNone {
		return
	}
	width := i.root.Width() - 2*textSidePadding
	if width <= 0 {
		width = 400
	}
	room := i.capped(i.banner) - i.top()
	natural := 0
	if i.content != nil {
		_, natural, _, _ = i.content.Measure(gtk.OrientationVertical, width)
	}
	height, overflow := natural, false
	if natural > room {
		height, overflow = room-toggleHeight(i.toggle), true
	}
	i.toggle.SetVisible(overflow)
	i.fade.SetVisible(overflow)
	i.clip.SetVisible(natural > 0 && height > 0)
	height = max(height, 0)
	i.scroll.SetMinContentHeight(-1) // never above the new maximum
	i.scroll.SetMaxContentHeight(height)
	i.scroll.SetMinContentHeight(height)
	i.scroll.VAdjustment().SetValue(0)
}

func toggleLabel(text, icon string) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 4)
	l := gtk.NewLabel(text)
	l.AddCSSClass("caption")
	b.Append(l)
	b.Append(gtk.NewImageFromIconName(icon))
	return b
}

// setExpanded tells screen readers whether b's description is open.
func setExpanded(b *gtk.Button, open bool) {
	// The expanded state is "boolean or undefined": GTK reads it as int.
	expanded := int32(0)
	if open {
		expanded = 1
	}
	b.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateExpanded},
		[]coreglib.Value{*coreglib.NewValue(expanded)})
}

// fullHeroHeight is the banner image's height at width (capped).
func (i *channelInfo) fullHeroHeight(width int) int {
	return min(heroExpandedMaxPx, width*i.heroTex.Height()/max(1, i.heroTex.Width()))
}

// layoutHero sizes the collapsed banner. It reaches from the window's top
// edge to the bottom of the description's button, as high as the
// banner-height setting asks (never taller than the image nor than a third
// of the window).
func (i *channelInfo) layoutHero() {
	if i.heroTex == nil {
		return
	}
	width := i.heroRoot.Width()
	if width <= 0 {
		width = 600
	}
	full := i.fullHeroHeight(width)
	// The button shows when there is more than the collapsed banner.
	toggleH := toggleHeight(i.heroToggle)
	i.heroToggle.SetVisible(i.hasText || full+toggleH > i.banner)
	i.heroImage.sizer.SetSizeRequest(-1, max(i.collapsedHero(full+toggleH), toggleH))
}

// collapsedHero is the collapsed banner's height for an image of height
// full: the setting's, at most the image and a third of the window.
func (i *channelInfo) collapsedHero(full int) int {
	return i.capped(min(i.banner, full))
}

// capped is height, at most a third of the window.
func (i *channelInfo) capped(height int) int {
	if h := i.windowHeight(); h > 0 {
		return min(height, h/3)
	}
	return height
}

// layoutPage sizes the page's image for its width: with the banner on
// across the full width at the window's top edge (see shrinkPageHero),
// with the banner off whole as part of the description, as high as the
// banner would be.
func (i *channelInfo) layoutPage() {
	hero := i.mode == infoHero && i.heroTex != nil
	off := i.mode == infoHeroOff && i.heroTex != nil
	i.pageSpacer.SetVisible(hero)
	i.pageHero.root.SetVisible(hero)
	i.pageOff.SetVisible(off)
	width := i.page.Width()
	if width <= 0 {
		width = 600
	}
	switch {
	case hero:
		i.pageSpacer.SetSizeRequest(-1, i.fullHeroHeight(width))
		i.shrinkPageHero()
	case off:
		w := width - 2*pageImageMargin
		i.pageOffSizer.SetSizeRequest(-1, min(heroExpandedMaxPx, w*i.heroTex.Height()/max(1, i.heroTex.Width())))
	}
}

// shrinkPageHero makes the page's banner shorter as the description
// scrolls, down to the collapsed banner's height.
func (i *channelInfo) shrinkPageHero() {
	if i.mode != infoHero || i.heroTex == nil {
		return
	}
	width := i.page.Width()
	if width <= 0 {
		width = 600
	}
	full := i.fullHeroHeight(width)
	scrolled := int(i.pageScroll.VAdjustment().Value() + 0.5)
	i.pageHero.sizer.SetSizeRequest(-1, max(i.collapsedHero(full), full-scrolled))
}

// focusPage puts the focus on the first text of the page (on its button
// when the description is only an image), each time it opens: a Tab into
// the text would continue after the part focused the last time. The text
// is not selected: GTK selects a label's whole text when it takes the
// focus, and the page would open with the description highlighted.
func (i *channelInfo) focusPage() bool {
	if i.pageText.Visible() {
		if w := firstFocusable(i.pageText); w != nil && gtk.BaseWidget(w).GrabFocus() {
			if l, ok := w.(*gtk.Label); ok {
				l.SelectRegion(0, 0)
			}
			return true
		}
	}
	return i.closeButton.GrabFocus()
}

// firstFocusable is the first widget under w, in the order of its
// children, that can take the keyboard focus (nil: none).
func firstFocusable(w gtk.Widgetter) gtk.Widgetter {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		b := gtk.BaseWidget(c)
		if !b.Visible() || !b.IsSensitive() {
			continue
		}
		if b.Focusable() {
			return c
		}
		if f := firstFocusable(c); f != nil {
			return f
		}
	}
	return nil
}

func toggleHeight(b *gtk.Button) int {
	_, h, _, _ := b.Measure(gtk.OrientationVertical, -1)
	return h
}

// windowHeight is the height of the window the description is in (0
// while it is not in one).
func (i *channelInfo) windowHeight() int {
	for _, w := range []*gtk.Box{i.root, i.heroRoot, i.page} {
		if root := w.Root(); root != nil {
			return gtk.BaseWidget(root).Height()
		}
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
