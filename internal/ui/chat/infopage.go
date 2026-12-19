package chat

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

// The channel description's page: it unfolds over the messages (the
// composer stays below it), with an arrow up in the header and its button
// at the bottom. The arrow, the button and Escape fold it up again and
// return the focus to the button that opened it; the header's own back
// button leads to the channel tree, and the page is folded up on return; sending a message folds it up and
// shows the message; messages that come meanwhile are announced on the
// page, and a click there shows them.

// setupInfoPage wires the description's page into the channel chat in
// toolbar.
func (c *conversation) setupInfoPage(toolbar *adw.ToolbarView) {
	c.foldUp = gtk.NewButtonFromIconName("go-up-symbolic")
	// TRANSLATORS: Button in the header while the channel description is
	// unfolded over the messages; folds it up again.
	label := i18n.Tr("Collapse channel description")
	c.foldUp.SetTooltipText(label)
	c.foldUp.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(label)})
	c.foldUp.SetVisible(false)
	c.foldUp.ConnectClicked(func() { c.closeInfo(true) })
	c.headStart = gtk.NewBox(gtk.OrientationHorizontal, 6)
	c.headStart.Append(c.foldUp)
	c.header.PackStart(c.headStart)

	c.info.onOpen = c.openInfo
	c.info.closeButton.ConnectClicked(func() { c.closeInfo(true) })
	c.info.onNews = func() {
		c.closeInfo(false)
		c.pin = true
		c.jump.SetRevealChild(false)
		c.scrollToBottomSoon()
		c.composer.view.GrabFocus()
	}

	// Escape anywhere on the page (the composer too) folds it up, once
	// the focused widget has not used the key itself.
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		return c.onInfoKey(keyval, state)
	})
	toolbar.AddController(keys)
}

// onInfoKey folds the open description's page up on Escape.
func (c *conversation) onInfoKey(keyval uint, state gdk.ModifierType) bool {
	if keyval != gdk.KEY_Escape || state&gtk.AcceleratorGetDefaultModMask() != 0 || !c.info.open {
		return false
	}
	c.closeInfo(true)
	return true
}

// openInfo shows the description's page with the focus on its text.
func (c *conversation) openInfo() {
	if c.info.mode == infoNone || c.info.open {
		return
	}
	c.info.setOpen(true)
	c.showHeading()
	c.pages.SetTransitionType(gtk.StackTransitionTypeSlideDown)
	c.pages.SetVisibleChildName("info")
	// The page's widgets take the focus once they are mapped.
	c.info.page.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if c.info.open {
			c.info.focusPage()
		}
		return false
	})
}

// closeInfo shows the messages again; toButton puts the focus back on the
// button that opens the description.
func (c *conversation) closeInfo(toButton bool) {
	if c.info == nil || !c.info.open {
		return
	}
	c.info.setOpen(false)
	c.showHeading()
	c.pages.SetTransitionType(gtk.StackTransitionTypeSlideUp)
	c.pages.SetVisibleChildName("chat")
	if !toButton {
		return
	}
	b := c.info.toggle
	if c.info.mode == infoHero {
		b = c.info.heroToggle
	}
	if !b.IsVisible() || !b.GrabFocus() {
		c.composer.view.GrabFocus()
	}
}

// showHeading shows the channel in the header, while the description's
// page is open with "Channel Description" under its name and the button
// that folds the page up.
func (c *conversation) showHeading() {
	open := c.info != nil && c.info.open
	c.heading.SetTitle(c.title)
	if open {
		c.heading.SetSubtitle(i18n.Tr("Channel Description"))
	} else {
		c.heading.SetSubtitle(c.subtitle)
	}
	if c.foldUp != nil {
		c.foldUp.SetVisible(open)
	}
}

// infoNews counts a channel message for the description's page.
func (c *conversation) infoNews() {
	if c.info != nil {
		c.info.addNews()
	}
}
