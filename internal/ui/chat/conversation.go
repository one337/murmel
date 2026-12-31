package chat

import (
	"math"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richtext"
)

// conversation is one chat page: the channel chat or a private
// conversation. A header with the title, the scrollback, and the composer
// reaching down to the window edge.
type conversation struct {
	page     *adw.NavigationPage
	header   *adw.HeaderBar
	heading  *adw.WindowTitle
	banners  *gtk.Box // right under the header
	scroll   *gtk.ScrolledWindow
	list     *gtk.ListBox
	jump     *gtk.Revealer
	composer *composer
	// info is the channel description (channel chat only; nil otherwise).
	// Its page is shown instead of the messages (pages; see openInfo),
	// with foldUp in the header; title and subtitle are the channel's,
	// which the header shows while the page is not.
	info            *channelInfo
	pages           *gtk.Stack
	foldUp          *gtk.Button
	headStart       *gtk.Box // at the header's start, foldUp last
	title, subtitle string
	// hold is the card below the messages that offers to let oneself speak
	// (channel chat only; see holdcard.go); its button calls
	// onAllowSpeaking.
	hold            *holdCard
	onAllowSpeaking func()
	// person, name and where make a private conversation's header: the
	// person's avatar, name and channel (all nil in the channel chat, whose
	// header is title).
	person      *adw.Avatar
	name, where *gtk.Label

	// look is how the messages are shown; namesOnly leaves out the
	// senders' avatars; private and narrow tune the bubbles (no names; the
	// space left to the other side). avatar shows a sender's avatar beside
	// their messages (nil: the initials).
	look      look
	namesOnly bool
	private   bool
	narrow    bool
	avatar    func(a *adw.Avatar, st rowStyle)

	hist *history[*chatRow]
	// pin keeps the view scrolled to the bottom across allocation-driven
	// adjustment changes while the user is anchored there.
	pin bool
	// scrollQueued: a jump to the bottom waits for the next frame.
	scrollQueued bool

	// The keyboard (see keyboard.go): the message last focused, the one
	// whose text is selectable, and the window's focus while the list is
	// realized.
	lastFocus, textRow *chatRow
	focusRoot          *gtk.Root
	focusWatch         coreglib.SignalHandle
	// presses are those anywhere in the window; pressing: one is being
	// handled.
	presses  *gtk.GestureClick
	pressing bool
	// textKept: textRow has the text selected in it although the focus has
	// left the list.
	textKept bool
}

func newConversation(tag, title, emptyText string) *conversation {
	c := &conversation{hist: newHistory[*chatRow](maxRows), pin: true, private: tag != channelTag}

	c.list = gtk.NewListBox()
	c.list.SetSelectionMode(gtk.SelectionNone)
	c.list.AddCSSClass("chat-list")
	c.list.AddCSSClass("bubbles")
	// The hint names the person of a private conversation: a long name
	// wraps instead of making the window wider.
	empty := gtk.NewLabel(emptyText)
	empty.AddCSSClass("dimmed")
	empty.SetMarginTop(24)
	empty.SetWrap(true)
	empty.SetWrapMode(pango.WrapWordChar)
	empty.SetJustify(gtk.JustifyCenter)
	c.list.SetPlaceholder(empty)
	c.setupKeyboard()

	viewport := richtext.NewViewport()
	content := gtk.NewBox(gtk.OrientationVertical, 0)
	content.Append(c.list)
	viewport.SetChild(content)
	c.scroll = gtk.NewScrolledWindow()
	c.scroll.SetChild(viewport)
	c.list.SetAdjustment(c.scroll.VAdjustment()) // for Page Up and Page Down
	c.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	c.scroll.SetVExpand(true)
	c.scroll.AddCSSClass("chat-scroll")
	// The list's width decides the space bubbles leave to the other side.
	c.scroll.HAdjustment().ConnectChanged(func() {
		if w := c.scroll.HAdjustment().PageSize(); w > 0 {
			c.setNarrow(w < narrowListPx)
		}
	})
	adj := c.scroll.VAdjustment()
	adj.ConnectValueChanged(func() {
		c.pin = c.atBottom()
		if c.pin {
			c.jump.SetRevealChild(false)
		}
	})
	adj.ConnectChanged(func() {
		if c.pin {
			c.scrollToBottomSoon()
		}
	})

	jumpBtn := gtk.NewButtonWithLabel(i18n.Tr("Jump to latest"))
	jumpBtn.AddCSSClass("suggested-action")
	jumpBtn.AddCSSClass("pill")
	jumpBtn.SetTooltipText(i18n.Tr("Scroll to the newest line"))
	jumpBtn.ConnectClicked(func() {
		c.pin = true
		c.scrollToBottom()
		c.jump.SetRevealChild(false)
	})
	c.jump = gtk.NewRevealer()
	c.jump.SetChild(jumpBtn)
	c.jump.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	c.jump.SetHAlign(gtk.AlignCenter)
	c.jump.SetVAlign(gtk.AlignEnd)
	c.jump.SetMarginBottom(12)

	overlay := gtk.NewOverlay()
	overlay.SetChild(c.scroll)
	overlay.AddOverlay(c.jump)
	overlay.SetVExpand(true)

	c.composer = newComposer()
	// Files and images dropped on the scrollback are attached too.
	c.composer.addDropTargets(&c.scroll.Widget)

	c.header = adw.NewHeaderBar()
	if c.private {
		// The person, as in their bubbles: avatar, name and channel right
		// after the back button, so the text gets the room up to the window
		// buttons; both lines are shortened with "…" when it is not enough.
		c.person = adw.NewAvatar(24, title, true)
		c.person.SetVAlign(gtk.AlignCenter)
		c.name = headLabel(title, "title")
		c.where = headLabel("", "subtitle")
		c.where.SetVisible(false)
		lines := gtk.NewBox(gtk.OrientationVertical, 0)
		lines.SetVAlign(gtk.AlignCenter)
		lines.Append(c.name)
		lines.Append(c.where)
		head := gtk.NewBox(gtk.OrientationHorizontal, 8)
		head.Append(c.person)
		head.Append(lines)
		c.header.PackStart(head)
		c.header.SetShowTitle(false)
	} else {
		c.heading = adw.NewWindowTitle(title, "")
		c.header.SetTitleWidget(c.heading)
	}

	c.banners = gtk.NewBox(gtk.OrientationVertical, 0)

	toolbar := adw.NewToolbarView()
	toolbar.AddTopBar(c.header)
	toolbar.AddTopBar(c.banners)
	if tag != channelTag {
		toolbar.SetContent(withComposerBar(overlay, c.composer.root))
	} else {
		// The description sits right under the header in the header's
		// colour (no separator line). A banner image instead starts at the
		// window's top edge: the content runs under the transparent header.
		c.hold = newHoldCard(func() {
			if c.onAllowSpeaking != nil {
				c.onAllowSpeaking()
			}
		})
		content.Append(c.hold.root)
		c.info = newChannelInfo()
		c.info.headerHeight = func() int { return c.header.Height() }
		c.info.headerBottom = func() int {
			b, ok := c.header.ComputeBounds(toolbar)
			if !ok {
				return 0
			}
			return int(math.Round(float64(b.Y() + b.Height())))
		}
		toolbar.AddTopBar(c.info.root)
		overlay.AddOverlay(c.info.bottomFade)
		content := gtk.NewBox(gtk.OrientationVertical, 0)
		content.Append(c.info.heroRoot)
		content.Append(overlay)
		c.pages = gtk.NewStack()
		c.pages.AddNamed(content, "chat")
		c.pages.AddNamed(c.info.page, "info")
		c.pages.SetVisibleChildName("chat")
		toolbar.SetContent(withComposerBar(c.pages, c.composer.root))
		c.setupInfoPage(toolbar)
		c.info.onMode = func(m infoMode) {
			if m == infoNone {
				c.closeInfo(true)
			}
			toolbar.SetExtendContentToTopEdge(m == infoHero)
			if m == infoHero {
				c.header.AddCSSClass("hero-header")
			} else {
				c.header.RemoveCSSClass("hero-header")
			}
			if m == infoNone {
				toolbar.SetTopBarStyle(adw.ToolbarRaisedBorder)
			} else {
				toolbar.SetTopBarStyle(adw.ToolbarFlat)
			}
		}
	}

	c.page = adw.NewNavigationPage(toolbar, title)
	c.page.SetTag(tag)
	return c
}

// setTitle updates the header (and the page title used by back buttons).
func (c *conversation) setTitle(title, subtitle string) {
	c.page.SetTitle(title)
	if c.private {
		c.name.SetText(title)
		c.where.SetText(subtitle)
		c.where.SetVisible(subtitle != "")
		return
	}
	c.title, c.subtitle = title, subtitle
	c.showHeading()
}

// headLabel is one line of a private conversation's header in the style
// class of a header title or subtitle.
func headLabel(text, class string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass(class)
	l.SetXAlign(0)
	l.SetEllipsize(pango.EllipsizeEnd)
	l.SetSingleLineMode(true)
	return l
}

// append adds one row, enforces the scrollback cap and keeps the view
// pinned to the bottom while anchored. Scrolled up, the view stays where
// it is and the jump to the latest is offered.
func (c *conversation) append(st rowStyle) {
	// Pinned counts too: rows that came before the pending jump to the
	// bottom have already made the list taller.
	wasAnchored := c.pin || c.atBottom()
	row := c.build(st)
	c.list.Append(row.row)
	dropped, ok := c.hist.push(row)
	if ok {
		c.forget(dropped)
		c.list.Remove(dropped.row)
		c.regroup(0)
	}
	if n := len(c.hist.items); n > 1 {
		c.regroup(n - 2)
	}
	c.regroup(len(c.hist.items) - 1)
	c.setEntryRow()
	c.pin = wasAnchored
	if wasAnchored {
		c.scrollToBottomSoon()
	} else {
		c.jump.SetRevealChild(true)
	}
}

// removeLast takes out the newest row whose content match accepts.
func (c *conversation) removeLast(match func(rowStyle) bool) {
	row, i, ok := c.hist.removeLast(func(r *chatRow) bool { return match(r.st) })
	if !ok {
		return
	}
	c.forget(row)
	c.list.Remove(row.row)
	c.regroup(i - 1)
	c.regroup(i)
	c.setEntryRow()
}

// build makes the row for st in the conversation's look.
func (c *conversation) build(st rowStyle) *chatRow {
	sender := senderOpts{namesOnly: c.namesOnly, avatar: c.avatar}
	if c.look == lookClassic {
		return newRow(st, sender)
	}
	return newBubbleRow(st, bubbleOpts{senderOpts: sender, private: c.private, narrow: c.narrow})
}

// regroup shows row i of the scrollback as the first and/or last of a run
// of messages from one sender, after its neighbours changed.
func (c *conversation) regroup(i int) {
	items := c.hist.items
	if i < 0 || i >= len(items) || items[i].group == nil {
		return
	}
	first := i == 0 || !sameRun(items[i-1].st, items[i].st)
	last := i == len(items)-1 || !sameRun(items[i].st, items[i+1].st)
	items[i].group(first, last)
}

// setLook shows the messages in look l (see rebuild).
func (c *conversation) setLook(l look) {
	if l == c.look {
		return
	}
	c.look = l
	setClass(c.list, "bubbles", l == lookBubbles)
	c.rebuild()
}

// setNamesOnly shows the senders without their avatars (or with them):
// every row is built anew, as for setLook, and the avatar in a private
// conversation's header hides or shows.
func (c *conversation) setNamesOnly(on bool) {
	c.showPerson(!on)
	if on == c.namesOnly {
		return
	}
	c.namesOnly = on
	c.rebuild()
}

// showPerson shows or hides the avatar in a private conversation's header.
func (c *conversation) showPerson(on bool) {
	if c.person != nil {
		c.person.SetVisible(on)
	}
}

// rebuild builds every row anew from its content (nothing is parsed
// again); a view at the bottom stays there.
func (c *conversation) rebuild() {
	wasAnchored := c.pin || c.atBottom()
	last := -1
	for i, old := range c.hist.items {
		if old == c.lastFocus {
			last = i
		}
	}
	c.lastFocus, c.textRow = nil, nil
	c.list.RemoveAll()
	for i, old := range c.hist.items {
		row := c.build(old.st)
		c.hist.items[i] = row
		c.list.Append(row.row)
	}
	if last >= 0 {
		c.lastFocus = c.hist.items[last]
	}
	c.setEntryRow()
	for i := range c.hist.items {
		c.regroup(i)
	}
	if wasAnchored {
		c.pin = true
		c.scrollToBottomSoon()
	}
}

// setNarrow sets the space bubbles leave to the other side for a narrow or
// a wide list.
func (c *conversation) setNarrow(narrow bool) {
	if narrow == c.narrow {
		return
	}
	c.narrow = narrow
	if c.hold != nil {
		c.hold.setNarrow(narrow)
	}
	for _, row := range c.hist.items {
		if row.narrow != nil {
			row.narrow(narrow)
		}
	}
}

// refreshAvatar shows u's avatar anew beside their bubbles (their image
// changed).
func (c *conversation) refreshAvatar(session uint32, name string) {
	if c.avatar == nil {
		return
	}
	for _, row := range c.hist.items {
		if row.avatar != nil && row.st.session == session && row.st.sender == name {
			c.avatar(row.avatar, row.st)
		}
	}
}

// appendOwn adds one's own message: the view goes to the bottom with it
// and stays there.
func (c *conversation) appendOwn(st rowStyle) {
	c.closeInfo(false)
	c.pin = true
	c.jump.SetRevealChild(false)
	c.append(st)
}

// clear removes every message.
func (c *conversation) clear() {
	c.lastFocus, c.textRow = nil, nil
	for _, row := range c.hist.clear() {
		c.list.Remove(row.row)
	}
	c.jump.SetRevealChild(false)
	c.pin = true
}

// refreshTimes writes every time stamp anew (the clock format changed).
func (c *conversation) refreshTimes() {
	for _, row := range c.hist.items {
		row.refreshTime()
	}
}

func (c *conversation) atBottom() bool {
	adj := c.scroll.VAdjustment()
	return anchored(adj.Value(), adj.Upper(), adj.PageSize())
}

func (c *conversation) scrollToBottom() {
	adj := c.scroll.VAdjustment()
	adj.SetValue(adj.Upper() - adj.PageSize())
}

// scrollToBottomSoon jumps to the bottom at the start of the next frame,
// once for any number of calls before it. The adjustment reports a taller
// list while the viewport is being allocated; a value set then is not
// applied until the next layout, which left the newest row below the
// visible area. While the window is not shown, the jump waits for it.
func (c *conversation) scrollToBottomSoon() {
	if c.scrollQueued {
		return
	}
	c.scrollQueued = true
	c.scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		c.scrollQueued = false
		if c.pin {
			c.scrollToBottom()
		}
		return false
	})
}

// withComposerBar puts the composer under content. The margin around the
// field moves the window when dragged and maximizes it on a double click,
// like a title bar; the field itself does not. An AdwToolbarView bottom bar
// would make the whole bar, field included, a window handle, and the text
// view claims a press only once a drag changes the selection: selecting
// text moved the window and a double click on an empty line maximized it.
// So the handle fills the bar behind the field, and the field lies on top
// of it in an overlay instead of inside it.
func withComposerBar(content, field gtk.Widgetter) *gtk.Box {
	handle := gtk.NewWindowHandle()
	bar := gtk.NewOverlay()
	bar.AddCSSClass("composer-bar") // the margin in the chat's colour
	bar.SetChild(handle)
	bar.AddOverlay(field)
	bar.SetMeasureOverlay(field, true)

	box := gtk.NewBox(gtk.OrientationVertical, 0)
	gtk.BaseWidget(content).SetVExpand(true)
	box.Append(content)
	box.Append(bar)
	return box
}
