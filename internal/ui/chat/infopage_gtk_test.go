package chat

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/gsignaltest"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// infoChat shows the channel chat of #Quiet in a width×height window with
// the description html, following st; anna is in the channel too and
// messages one sends are recorded.
func infoChat(t *testing.T, width, height int, st settings.Settings, html string) (*View, *bus.Bus, *gtk.Window, *sentRecorder) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	rec := &sentRecorder{}
	var v *View
	var win *gtk.Window
	var sheet *gtk.CSSProvider
	onMain(func() {
		sheet = gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		v = NewView(ctx, b, rec)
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
	b.Emit(bus.Connected{SelfSession: 1,
		Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}, {ID: 4, Name: "Quiet", Description: html}},
		Users:    []bus.UserInfo{{Session: 1, Name: "me", Channel: 4}, {Session: 7, Name: "anna", Channel: 4}},
	})
	waitUntil(t, "the description", func() bool { return v.channel.info.mode != infoNone && v.channel.heading.Title() == "#Quiet" })
	settleFrames()
	return v, b, win, rec
}

// longRules is a description text that is longer than any window.
var longRules = strings.Repeat("<p>A line of the channel rules that is long enough to wrap in the window.</p>", 80)

// bannerHTML is a description with a banner image (960×640) and text.
func bannerHTML(t *testing.T, text string) string {
	return `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngData(t, 960, 640)) + `"/>` + text
}

// openInfoPage clicks the description's button and waits for its page.
func openInfoPage(t *testing.T, c *conversation, button *gtk.Button) {
	t.Helper()
	onMain(func() { button.Emit("clicked") })
	waitUntil(t, "the description's page", func() bool {
		return c.info.open && c.pages.VisibleChildName() == "info" && c.info.page.IsDrawable() && !c.pages.TransitionRunning()
	})
	settleFrames()
}

// focusIn reports whether win's focus is w or inside it.
func focusIn(win *gtk.Window, w gtk.Widgetter) bool {
	f := win.Focus()
	return f != nil && (focusOn(win, w) || gtk.BaseWidget(f).IsAncestor(w))
}

// hasSelection reports whether some of l's text is selected.
func hasSelection(l *gtk.Label) bool {
	s, e, ok := l.SelectionBounds()
	return ok && s != e
}

// focusOn reports whether win's focus is w.
func focusOn(win *gtk.Window, w gtk.Widgetter) bool {
	f := win.Focus()
	return f != nil && coreglib.BaseObject(f).Native() == coreglib.BaseObject(w).Native()
}

// The banner's button opens the whole description over the messages: the
// header names it over the channel, with an arrow up; the banner starts at the
// window's top edge in full height, the text below it has the focus, and
// the message field stays in view below the page.
func TestGTKInfoPageOpensOverTheMessages(t *testing.T) {
	needGTK(t)
	for _, size := range [][2]int{{360, 640}, {1280, 800}} {
		v, _, win, _ := infoChat(t, size[0], size[1], settings.NewMemory(), bannerHTML(t, longRules))
		c := v.channel
		openInfoPage(t, c, c.info.heroToggle)
		onMain(func() {
			if c.heading.Title() != "#Quiet" || c.heading.Subtitle() != "Channel Description" {
				t.Errorf("%v: header %q / %q", size, c.heading.Title(), c.heading.Subtitle())
			}
			if !c.foldUp.IsDrawable() || !c.header.ShowBackButton() {
				t.Errorf("%v: arrow up shown %v, header's own back button %v; want both", size, c.foldUp.IsDrawable(), c.header.ShowBackButton())
			}
			if name := "Collapse channel description"; c.foldUp.TooltipText() != name || c.foldUp.IconName() != "go-up-symbolic" {
				t.Errorf("%v: arrow up with %q and tooltip %q", size, c.foldUp.IconName(), c.foldUp.TooltipText())
			}
			if c.info.heroRoot.IsDrawable() || c.scroll.IsDrawable() {
				t.Errorf("%v: banner %v or messages %v still shown", size, c.info.heroRoot.IsDrawable(), c.scroll.IsDrawable())
			}
			if !focusIn(win, c.info.pageText) {
				t.Errorf("%v: focus on %T, want the description's text", size, win.Focus())
			}
			if l, ok := win.Focus().(*gtk.Label); !ok || hasSelection(l) {
				t.Errorf("%v: focus on %T, want the text without selection", size, win.Focus())
			}
			full := c.info.fullHeroHeight(c.info.page.Width())
			if c.info.pageHero.root.Height() != full || c.info.pageSpacer.Height() != full {
				t.Errorf("%v: banner %d px over %d px, want the whole image %d px", size,
					c.info.pageHero.root.Height(), c.info.pageSpacer.Height(), full)
			}
			if p, ok := c.info.pageHero.root.ComputePoint(win, graphene.NewPointAlloc()); !ok || p.Y() != 0 {
				t.Errorf("%v: banner starts at %v, want the window's top edge", size, p)
			}
			page, ok1 := c.info.page.ComputeBounds(win)
			field, ok2 := c.composer.root.ComputeBounds(win)
			if !ok1 || !ok2 || !c.composer.root.IsDrawable() || field.Height() < 20 ||
				field.Y() < page.Y()+page.Height()-1 || int(field.Y()+field.Height()+0.5) > win.Height() {
				t.Errorf("%v: page %v, message field %v in a %d px window; want the field below the page", size,
					page, field, win.Height())
			}
		})
	}
}

// Scrolling the description shrinks the banner down to the collapsed
// banner's height; the text scrolls on under it.
func TestGTKInfoPageBannerShrinks(t *testing.T) {
	needGTK(t)
	v, _, _, _ := infoChat(t, 600, 800, settings.NewMemory(), bannerHTML(t, longRules))
	info := v.channel.info
	openInfoPage(t, v.channel, info.heroToggle)
	var full int
	onMain(func() { full = info.fullHeroHeight(info.page.Width()) })
	for _, c := range []struct {
		scroll float64
		want   int
	}{{0, full}, {100, full - 100}, {1e6, bannerMedium}, {0, full}} {
		onMain(func() { info.pageScroll.VAdjustment().SetValue(c.scroll) })
		waitUntil(t, "the banner's height", func() bool { return info.pageHero.root.Height() == c.want })
	}
}

// The arrow up, the page's button and Escape fold the page up again, with the
// focus back on the button that opened it; Escape with a modifier does not.
func TestGTKInfoPageCloses(t *testing.T) {
	needGTK(t)
	v, _, win, _ := infoChat(t, 600, 800, settings.NewMemory(), bannerHTML(t, longRules))
	c := v.channel
	for _, way := range []string{"arrow up", "button", "escape", "escape in the message field"} {
		openInfoPage(t, c, c.info.heroToggle)
		onMain(func() {
			// Every time again on the text's start, without selection.
			if l, ok := win.Focus().(*gtk.Label); !ok || !focusIn(win, c.info.pageText) || hasSelection(l) {
				t.Errorf("%s: opened with the focus on %T, want the text without selection", way, win.Focus())
			}
			switch way {
			case "arrow up":
				c.foldUp.Emit("clicked")
			case "button":
				c.info.closeButton.Emit("clicked")
			case "escape":
				if c.onInfoKey(gdk.KEY_Escape, gdk.ControlMask) || !c.info.open {
					t.Error("Ctrl+Escape folded the page up")
				}
				c.onInfoKey(gdk.KEY_Escape, 0)
			default:
				c.composer.view.GrabFocus()
				c.onInfoKey(gdk.KEY_Escape, 0)
			}
		})
		waitUntil(t, way+": the messages", func() bool {
			return !c.info.open && c.pages.VisibleChildName() == "chat" && c.scroll.IsDrawable()
		})
		onMain(func() {
			if c.heading.Title() != "#Quiet" || c.heading.Subtitle() != "" || c.foldUp.Visible() || !c.header.ShowBackButton() || !c.info.heroRoot.IsDrawable() {
				t.Errorf("%s: header %q / %q, arrow up %v, header's back button %v, banner %v", way, c.heading.Title(), c.heading.Subtitle(),
					c.foldUp.Visible(), c.header.ShowBackButton(), c.info.heroRoot.IsDrawable())
			}
			if !focusOn(win, c.info.heroToggle) {
				t.Errorf("%s: focus on %T, want the description's button", way, win.Focus())
			}
		})
	}
	onMain(func() {
		if c.onInfoKey(gdk.KEY_Escape, 0) {
			t.Error("Escape was taken with the page folded up")
		}
	})
}

// The channel chat's toolbar passes Escape to the page.
func TestGTKInfoPageEscapeController(t *testing.T) {
	needGTK(t)
	v, _, _, _ := infoChat(t, 600, 800, settings.NewMemory(), bannerHTML(t, longRules))
	onMain(func() {
		toolbar := v.channel.page.Child()
		found := false
		list := gtk.BaseWidget(toolbar).ObserveControllers()
		for i := range list.NItems() {
			if k, ok := list.Item(i).Cast().(*gtk.EventControllerKey); ok && k.PropagationPhase() == gtk.PhaseBubble {
				found = true
			}
		}
		if !found {
			t.Error("the toolbar has no key controller in the bubble phase")
		}
	})
}

// scrolledUp fills the channel chat with more messages than it shows and
// scrolls it up to the oldest.
func scrolledUp(t *testing.T, b *bus.Bus, c *conversation) {
	t.Helper()
	for i := range 80 {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: fmt.Sprintf("earlier %d", i)})
	}
	waitUntil(t, "the messages", func() bool { return len(c.hist.items) >= 80 })
	settleFrames()
	onMain(func() { c.scroll.VAdjustment().SetValue(0) })
	settleFrames()
	onMain(func() {
		if c.atBottom() {
			t.Fatal("the chat does not scroll up: too few messages for the window")
		}
	})
}

// Messages that come while the page is open are counted on it; a click
// there folds it up and shows the newest one. Messages while it is
// folded up are not counted.
func TestGTKInfoPageNews(t *testing.T) {
	needGTK(t)
	v, b, win, _ := infoChat(t, 600, 800, settings.NewMemory(), bannerHTML(t, longRules))
	c := v.channel
	scrolledUp(t, b, c)
	openInfoPage(t, c, c.info.heroToggle)
	onMain(func() {
		if c.info.news.RevealChild() {
			t.Error("news shown without a message")
		}
	})
	for n, want := range []string{"1 new message", "2 new messages"} {
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: fmt.Sprintf("news %d", n)})
		waitUntil(t, want, func() bool { return c.info.news.RevealChild() && c.info.newsButton.Label() == want })
	}
	onMain(func() {
		if !c.info.open {
			t.Error("a message folded the page up")
		}
		c.info.newsButton.Emit("clicked")
	})
	waitUntil(t, "the newest message", func() bool {
		return !c.info.open && c.scroll.IsDrawable() && c.atBottom() && !c.pages.TransitionRunning()
	})
	settleFrames()
	onMain(func() {
		if !c.atBottom() {
			t.Error("the chat is not at the newest message")
		}
		if !focusIn(win, c.composer.root) {
			t.Errorf("focus on %T, want the message field", win.Focus())
		}
	})
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "while folded up"})
	waitUntil(t, "the message", func() bool { return len(c.hist.items) >= 83 })
	openInfoPage(t, c, c.info.heroToggle)
	onMain(func() {
		if c.info.news.RevealChild() || c.info.newsCount != 0 {
			t.Errorf("news %v (%d) for messages from before the page opened", c.info.news.RevealChild(), c.info.newsCount)
		}
	})
}

// Sending a message while the page is open folds it up and shows the
// message.
func TestGTKInfoPageSendShowsTheMessage(t *testing.T) {
	needGTK(t)
	v, b, _, rec := infoChat(t, 600, 800, settings.NewMemory(), bannerHTML(t, longRules))
	c := v.channel
	scrolledUp(t, b, c)
	openInfoPage(t, c, c.info.heroToggle)
	onMain(func() {
		c.composer.buffer.SetText("mine")
		c.composer.sendBtn.Emit("clicked")
	})
	waitUntil(t, "the own message", func() bool {
		return rec.count() == 1 && !c.info.open && c.scroll.IsDrawable() && !c.pages.TransitionRunning() && c.atBottom()
	})
	onMain(func() {
		last := c.hist.items[len(c.hist.items)-1]
		if !last.st.own || c.info.news.RevealChild() {
			t.Errorf("newest row own %v, news %v", last.st.own, c.info.news.RevealChild())
		}
	})
}

// A description without a banner image has the same button and opens the
// same page: the collapsed text hides meanwhile, the page has no image,
// the text the focus; folded up, the focus is back on the button.
func TestGTKInfoPageTextOnly(t *testing.T) {
	needGTK(t)
	v, _, win, _ := infoChat(t, 600, 800, settings.NewMemory(), longRules)
	c := v.channel
	waitUntil(t, "the button", func() bool { return c.info.mode == infoNormal && c.info.toggle.IsDrawable() })
	onMain(func() {
		if text, icon := toggleText(c.info.toggle); text != "Channel Description" || icon != "pan-down-symbolic" {
			t.Errorf("button %q with %q", text, icon)
		}
	})
	openInfoPage(t, c, c.info.toggle)
	onMain(func() {
		if c.info.root.IsDrawable() || c.info.pageHero.root.Visible() || c.info.pageSpacer.Visible() || c.info.pageOff.Visible() {
			t.Errorf("collapsed text %v, banner %v, spacer %v, image %v; want only the text", c.info.root.IsDrawable(),
				c.info.pageHero.root.Visible(), c.info.pageSpacer.Visible(), c.info.pageOff.Visible())
		}
		if c.header.HasCSSClass("hero-header") || c.heading.Title() != "#Quiet" || c.heading.Subtitle() != "Channel Description" {
			t.Errorf("header styled %v, title %q / %q", c.header.HasCSSClass("hero-header"), c.heading.Title(), c.heading.Subtitle())
		}
		if !focusIn(win, c.info.pageText) {
			t.Errorf("focus on %T, want the text", win.Focus())
		}
		adj := c.info.pageScroll.VAdjustment()
		if adj.Upper() <= adj.PageSize() {
			t.Error("the long text does not scroll on the page")
		}
		c.onInfoKey(gdk.KEY_Escape, 0)
	})
	waitUntil(t, "the collapsed text", func() bool { return !c.info.open && c.info.root.IsDrawable() })
	onMain(func() {
		if !focusOn(win, c.info.toggle) {
			t.Errorf("focus on %T, want the button", win.Focus())
		}
	})
}

// A description that is only an image puts the focus on the page's
// button.
func TestGTKInfoPageImageOnly(t *testing.T) {
	needGTK(t)
	v, _, win, _ := infoChat(t, 600, 800, settings.NewMemory(), bannerHTML(t, ""))
	c := v.channel
	openInfoPage(t, c, c.info.heroToggle)
	onMain(func() {
		if !focusOn(win, c.info.closeButton) || c.info.pageText.Visible() {
			t.Errorf("focus on %T, text shown %v; want the focus on the button", win.Focus(), c.info.pageText.Visible())
		}
		if text, icon := toggleText(c.info.closeButton); text != "Channel Description" || icon != "pan-up-symbolic" {
			t.Errorf("button %q with %q", text, icon)
		}
	})
}

// A description that is taken away folds the open page up; the focus goes
// to the message field.
func TestGTKInfoPageDescriptionRemoved(t *testing.T) {
	needGTK(t)
	v, b, win, _ := infoChat(t, 600, 800, settings.NewMemory(), bannerHTML(t, longRules))
	c := v.channel
	openInfoPage(t, c, c.info.heroToggle)
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 4, Name: "Quiet"}, Changed: bus.ChannelChangeDescription})
	waitUntil(t, "the messages", func() bool {
		return c.info.mode == infoNone && !c.info.open && c.pages.VisibleChildName() == "chat" && c.heading.Title() == "#Quiet"
	})
	onMain(func() {
		if !focusIn(win, c.composer.root) || c.foldUp.Visible() {
			t.Errorf("focus on %T, arrow up %v; want the focus in the message field", win.Focus(), c.foldUp.Visible())
		}
	})
}

// What the window puts into the header (the microphone button of a narrow
// window) comes first, the arrow up after it.
func TestGTKInfoPageArrowAfterTheWindowsButtons(t *testing.T) {
	needGTK(t)
	v, _, win, _ := infoChat(t, 360, 640, settings.NewMemory(), longRules)
	var mic *gtk.Button
	onMain(func() {
		mic = gtk.NewButtonFromIconName("audio-input-microphone-symbolic")
		v.AddChannelHeaderWidget(mic)
	})
	openInfoPage(t, v.channel, v.channel.info.toggle)
	onMain(func() {
		m, ok1 := mic.ComputeBounds(win)
		a, ok2 := v.channel.foldUp.ComputeBounds(win)
		if !ok1 || !ok2 || m.Width() <= 0 || a.X() < m.X()+m.Width() {
			t.Errorf("microphone at %v, arrow up at %v; want the arrow after it", m, a)
		}
	})
}

// Folded up because the chat was left, the page gives way to the messages
// without taking the focus; without an open page nothing happens.
func TestGTKInfoPageFoldsWhenTheChatIsLeft(t *testing.T) {
	needGTK(t)
	v, _, win, _ := infoChat(t, 360, 640, settings.NewMemory(), longRules)
	c := v.channel
	openInfoPage(t, c, c.info.toggle)
	var elsewhere *gtk.Button
	onMain(func() {
		elsewhere = gtk.NewButtonWithLabel("channel list")
		v.AddChannelHeaderWidget(elsewhere) // stands in for a widget outside the chat
		elsewhere.GrabFocus()
		v.FoldDescription()
	})
	waitUntil(t, "the messages", func() bool {
		return !c.info.open && c.pages.VisibleChildName() == "chat" && c.scroll.IsDrawable() && !c.foldUp.Visible()
	})
	onMain(func() {
		v.FoldDescription()
		if !focusOn(win, elsewhere) {
			t.Errorf("the focus went to %T", win.Focus())
		}
	})
}

// caretColumn is what the page's first text draws where its text cursor
// stands (at the start of the text).
func caretColumn(t *testing.T, l *gtk.Label) string {
	t.Helper()
	p, ok := rendertest.Draw(l)
	if !ok {
		t.Fatal("the text draws nothing")
	}
	b, _ := l.Layout().CursorPos(0)
	x, y := l.LayoutOffsets()
	var s strings.Builder
	for dy := range b.Height() / pango.SCALE {
		for dx := -1; dx <= 1; dx++ {
			c, _ := p.AtWidget(x+dx, y+dy)
			fmt.Fprint(&s, c)
		}
	}
	return s.String()
}

// Opened with the pointer, the page shows no text cursor until the first
// click or key on it, then until it is folded up; opened with the
// keyboard it shows at once. The text has the focus all the time.
func TestGTKInfoPageTextCursor(t *testing.T) {
	needGTK(t)
	for name, html := range map[string]string{"text": longRules, "banner": bannerHTML(t, longRules)} {
		v, _, win, _ := infoChat(t, 600, 800, settings.NewMemory(), html)
		c := v.channel
		button := c.info.toggle
		if name == "banner" {
			button = c.info.heroToggle
		}
		shown := func(step string, want bool) {
			t.Helper()
			onMain(func() {
				l, ok := win.Focus().(*gtk.Label)
				if !ok || !focusIn(win, c.info.pageText) || hasSelection(l) {
					t.Errorf("%s, %s: focus on %T, want the text without selection", name, step, win.Focus())
				}
				if hidden := c.info.pageText.HasCSSClass("caret-hidden"); hidden == want {
					t.Errorf("%s, %s: text cursor hidden %v, want %v", name, step, hidden, !want)
				}
			})
		}
		fold := func() {
			t.Helper()
			onMain(func() { c.onInfoKey(gdk.KEY_Escape, 0) })
			waitUntil(t, "the messages", func() bool { return !c.info.open && !c.pages.TransitionRunning() && button.IsDrawable() })
			settleFrames()
		}
		opened := func() {
			t.Helper()
			waitUntil(t, "the page", func() bool {
				return c.info.open && c.info.page.IsDrawable() && !c.pages.TransitionRunning() && focusIn(win, c.info.pageText)
			})
			settleFrames()
		}

		// The pointer: clicked alone.
		openInfoPage(t, c, button)
		shown("opened with a click", false)
		onMain(func() {
			if !emitPageKey(c.info.page, gdk.KEY_a) {
				t.Error("no key controller on the page")
			}
		})
		shown("after a letter", true)
		fold()

		openInfoPage(t, c, button)
		shown("opened with a click again", false)
		onMain(func() {
			if !emitPageClick(c.info.page) {
				t.Error("no click gesture on the page")
			}
		})
		shown("after a click", true)
		fold()

		// The keyboard: GTK activates the button and clicks it.
		onMain(func() {
			if !button.Activate() {
				t.Error("the button is not activated")
			}
		})
		opened()
		shown("opened with the keyboard", true)
		fold()

		openInfoPage(t, c, button)
		shown("opened with a click after the keyboard", false)
	}
}

// The hidden text cursor is really not drawn.
func TestGTKInfoPageTextCursorPixels(t *testing.T) {
	needGTK(t)
	v, _, win, _ := infoChat(t, 600, 800, settings.NewMemory(), longRules)
	c := v.channel
	openInfoPage(t, c, c.info.toggle)
	var hidden, shown, after string
	onMain(func() { hidden = caretColumn(t, win.Focus().(*gtk.Label)) })
	onMain(func() { emitPageKey(c.info.page, gdk.KEY_a) })
	settleFrames()
	onMain(func() { shown = caretColumn(t, win.Focus().(*gtk.Label)) })
	onMain(func() { c.info.showCaret(false) })
	settleFrames()
	onMain(func() { after = caretColumn(t, win.Focus().(*gtk.Label)) })
	if hidden == shown {
		t.Error("the text cursor draws the same hidden and shown")
	}
	if hidden != after {
		t.Error("the hidden text cursor draws differently the second time")
	}
}

// emitPageKey presses keyval on the page's own key controller.
func emitPageKey(page *gtk.Box, keyval uint) bool {
	list := page.ObserveControllers()
	for i := range list.NItems() {
		if k, ok := list.Item(i).Cast().(*gtk.EventControllerKey); ok && k.PropagationPhase() == gtk.PhaseCapture {
			return !gsignaltest.EmitKeyPressed(k, keyval, 0, 0) // the key goes on to the text
		}
	}
	return false
}

// emitPageClick clicks on the page's own gesture.
func emitPageClick(page *gtk.Box) bool {
	list := page.ObserveControllers()
	for i := range list.NItems() {
		if g, ok := list.Item(i).Cast().(*gtk.GestureClick); ok && g.PropagationPhase() == gtk.PhaseCapture && g.Button() == 0 {
			g.Emit("pressed", 1, 30.0, 30.0)
			return true
		}
	}
	return false
}
