package chat

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/clock"
	"github.com/one337/murmel/internal/ui/richedit"
	"github.com/one337/murmel/internal/ui/richtext"
)

// look is how a conversation shows messages: the chat-messages setting.
type look uint8

const (
	lookBubbles look = iota
	lookClassic
)

// lookOf maps the chat-messages setting to a look (bubbles unless
// "classic").
func lookOf(v string) look {
	if v == "classic" {
		return lookClassic
	}
	return lookBubbles
}

const (
	// Displayed image bounds inside bubbles.
	bubbleImageMaxWidth  = 240
	bubbleImageMaxHeight = 180
	// bubbleMaxChars bounds how long a bubble's lines grow.
	bubbleMaxChars = 42
	// bubbleAvatarPx is the avatar beside other people's bubbles.
	bubbleAvatarPx = 32
	// The space a bubble leaves to the other side, in a narrow and a wide
	// list; narrowListPx is where narrow ends.
	bubbleGapNarrow = 48
	bubbleGapWide   = 120
	narrowListPx    = 500
	// bubbleRowMargin is the space at both ends of a bubble row.
	bubbleRowMargin = 8
)

// senderOpts is how rows of both looks show who wrote a message.
type senderOpts struct {
	// namesOnly leaves out the avatars (the chat-sender setting).
	namesOnly bool
	// avatar shows the sender's avatar in a (nil: the initials).
	avatar func(a *adw.Avatar, st rowStyle)
}

// newSenderAvatar is the avatar of st's sender, size px.
func (o senderOpts) newSenderAvatar(st rowStyle, px int) *adw.Avatar {
	a := adw.NewAvatar(px, st.sender, true)
	a.SetVAlign(gtk.AlignStart)
	if o.avatar != nil {
		o.avatar(a, st)
	}
	return a
}

// bubbleOpts is what bubble rows take from their conversation.
type bubbleOpts struct {
	senderOpts
	// private: a private conversation; its header names the person, the
	// bubbles do not.
	private bool
	narrow  bool
}

// isBubble reports whether rows of kind k are bubbles in the bubble look.
func isBubble(k rowKind) bool { return k == rowMessage || k == rowPrivate }

// sameRun reports whether b continues a's run of messages from one sender:
// such bubbles show the name and avatar once and have tighter corners
// between them.
func sameRun(a, b rowStyle) bool {
	return isBubble(a.kind) && isBubble(b.kind) && a.own == b.own && a.session == b.session && a.sender == b.sender
}

// bubbleGap is the space a bubble leaves to the other side.
func bubbleGap(narrow bool) int {
	if narrow {
		return bubbleGapNarrow
	}
	return bubbleGapWide
}

// newBubbleRow builds a row of the bubble look: a message as a bubble
// (one's own at the end, others' at the start with name and avatar), an
// event or error as a centred pill, anything else (the server's welcome)
// as in the classic look.
func newBubbleRow(st rowStyle, o bubbleOpts) *chatRow {
	switch {
	case st.kind == rowLog || st.kind == rowError:
		return newPillRow(st)
	case !isBubble(st.kind):
		return newRow(st, o.senderOpts)
	}

	images := richtext.HasImages(st.blocks)
	var content gtk.Widgetter
	var texts []*gtk.Label
	var selectable []richtext.Selectable
	if len(st.blocks) > 0 {
		content, texts, selectable = richtext.BuildText(st.blocks, richtext.Options{
			MaxImageWidth: bubbleImageMaxWidth, MaxImageHeight: bubbleImageMaxHeight,
			MaxWidthChars: bubbleMaxChars, CopyTable: richedit.CleanTable, Excerpt: st.excerpt, From: st.sender, At: st.at})
	} else {
		l := gtk.NewLabel(st.content)
		l.SetWrap(true)
		l.SetWrapMode(pango.WrapWordChar)
		l.SetXAlign(0)
		l.SetMaxWidthChars(bubbleMaxChars)
		content = l
		texts, selectable = []*gtk.Label{l}, []richtext.Selectable{l}
	}
	stamp := shownOnly(clock.Time(st.at))
	stamp.AddCSSClass("bubble-stamp")
	stamp.SetHAlign(gtk.AlignEnd)
	stamp.SetVAlign(gtk.AlignEnd)

	bubble := gtk.NewBox(gtk.OrientationVertical, 0)
	bubble.AddCSSClass("bubble")
	// Beside a taller avatar the bubble keeps its own height (it would
	// stretch to the avatar's, with the text at its top).
	bubble.SetVAlign(gtk.AlignStart)
	if st.own {
		bubble.AddCSSClass("own")
	} else {
		bubble.AddCSSClass("other")
	}
	if images {
		// Image and caption over the whole bubble, the time below.
		bubble.AddCSSClass("image-bubble")
		bubble.Append(content)
		bubble.Append(stamp)
	} else {
		// A short message has the time on its line.
		line := gtk.NewBox(gtk.OrientationHorizontal, 8)
		line.Append(content)
		line.Append(stamp)
		bubble.Append(line)
	}

	side := gtk.NewBox(gtk.OrientationHorizontal, 8)
	var avatar *adw.Avatar
	var name *gtk.Label
	nameIndent := 12
	if st.own {
		side.SetHAlign(gtk.AlignEnd)
		side.Append(bubble)
	} else {
		side.SetHAlign(gtk.AlignStart)
		if !o.namesOnly {
			// The slot keeps its width where a run's later bubbles have
			// no avatar, so the bubbles stay in line.
			slot := gtk.NewBox(gtk.OrientationVertical, 0)
			slot.SetSizeRequest(bubbleAvatarPx, -1)
			avatar = o.newSenderAvatar(st, bubbleAvatarPx)
			slot.Append(avatar)
			side.Append(slot)
			nameIndent += bubbleAvatarPx + 8
		}
		side.Append(bubble)
	}

	outer := gtk.NewBox(gtk.OrientationVertical, 2)
	outer.SetMarginStart(bubbleRowMargin)
	outer.SetMarginEnd(bubbleRowMargin)
	if !st.own && !o.private {
		name = shownOnly(st.sender)
		name.AddCSSClass("bubble-sender")
		name.SetXAlign(0)
		name.SetEllipsize(pango.EllipsizeEnd)
		name.SetMarginStart(nameIndent)
		outer.Append(name)
	}
	outer.Append(side)

	row := listRow(outer)
	r := &chatRow{row: row, st: st, setTime: stamp.SetText, avatar: avatar, texts: texts, selectable: selectable}
	r.narrow = func(narrow bool) {
		if st.own {
			side.SetMarginStart(bubbleGap(narrow))
		} else {
			side.SetMarginEnd(bubbleGap(narrow))
		}
	}
	r.narrow(o.narrow)
	r.group = func(first, last bool) {
		setClass(bubble, "cont-up", !first)
		setClass(bubble, "cont-down", !last)
		if name != nil {
			name.SetVisible(first)
		}
		if avatar != nil {
			avatar.SetVisible(first)
		}
		if first {
			outer.SetMarginTop(6)
		} else {
			outer.SetMarginTop(1)
		}
	}
	r.group(true, true)
	r.name()
	return r
}

// newPillRow is an event or error between bubbles: a small centred pill
// with the text and the time.
func newPillRow(st rowStyle) *chatRow {
	pill := gtk.NewLabel("")
	pill.SetWrap(true)
	pill.SetWrapMode(pango.WrapWordChar)
	pill.SetJustify(gtk.JustifyCenter)
	pill.SetXAlign(0.5)
	pill.SetHAlign(gtk.AlignCenter)
	pill.AddCSSClass("system-pill")
	if st.kind == rowError {
		pill.AddCSSClass("error")
	}
	pill.SetMarginTop(6)
	pill.SetMarginBottom(6)
	pill.SetMarginStart(24)
	pill.SetMarginEnd(24)
	setTime := func(at string) { pill.SetText(st.content + "  ·  " + at) }
	setTime(clock.Time(st.at))
	return &chatRow{row: listRow(pill), st: st, setTime: setTime}
}

// listRow puts child in a row that is neither activatable nor selectable.
func listRow(child gtk.Widgetter) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	row.SetChild(child)
	row.SetActivatable(false)
	row.SetSelectable(false)
	return row
}

// setClass adds or removes a style class.
func setClass(w gtk.Widgetter, class string, on bool) {
	if on {
		gtk.BaseWidget(w).AddCSSClass(class)
	} else {
		gtk.BaseWidget(w).RemoveCSSClass(class)
	}
}
