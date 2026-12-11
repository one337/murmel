package channeltree

import (
	"strconv"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

const (
	// miniAvatarPx is the size of a small avatar; miniUnitPx its room with
	// the 2 px ring around it, in the row's colour, which keeps
	// overlapping avatars apart.
	miniAvatarPx = 18
	miniUnitPx   = miniAvatarPx + 4
	// miniStepPx is how far the next avatar of a group starts: they
	// overlap by miniUnitPx - miniStepPx = 11 px.
	miniStepPx = 11
	// maxGroupAvatars is the most avatars a group can show (see
	// overviewLimits).
	maxGroupAvatars = 3
	// overviewMoreGapPx is the gap before a group's "+N".
	overviewMoreGapPx = 2
	// showGroupSeparator puts a line between a channel's own group and
	// the group of its sub-channels.
	showGroupSeparator = true
)

// miniAvatar is one small avatar of a channel row's overview.
type miniAvatar struct {
	box     *gtk.Box
	avatar  *adw.Avatar
	session uint32
}

func newMiniAvatar() *miniAvatar {
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.AddCSSClass("overview-avatar")
	avatar := adw.NewAvatar(miniAvatarPx, "", true)
	box.Append(avatar)
	box.SetSizeRequest(miniUnitPx, miniUnitPx)
	return &miniAvatar{box: box, avatar: avatar}
}

// overviewGroupWidgets shows one overview group: the avatars overlapping,
// one's own first when the group has it, and "+N" for the others.
type overviewGroupWidgets struct {
	own   *miniAvatar
	fixed *gtk.Fixed
	minis []*miniAvatar
	more  *gtk.Label
}

func newOverviewGroupWidgets(parent *gtk.Box) *overviewGroupWidgets {
	g := &overviewGroupWidgets{own: newMiniAvatar(), fixed: gtk.NewFixed(), more: gtk.NewLabel("")}
	g.more.AddCSSClass("overview-more")
	g.more.SetMarginStart(overviewMoreGapPx)
	g.more.AddCSSClass("dimmed")
	g.more.AddCSSClass("numeric")
	g.minis = make([]*miniAvatar, maxGroupAvatars)
	// Each place has its avatar at a fixed position; later avatars lie
	// under earlier ones, so the first is put in last, one's own (always
	// on the first place) after all.
	for i := maxGroupAvatars - 1; i >= 0; i-- {
		g.minis[i] = newMiniAvatar()
		g.fixed.Put(g.minis[i].box, float64(miniStepPx*i), 0)
	}
	g.fixed.Put(g.own.box, 0, 0)
	parent.Append(g.fixed)
	parent.Append(g.more)
	return g
}

// show shows group g with at most limit avatars; apply gives an avatar
// its user's picture.
func (w *overviewGroupWidgets) show(g overviewGroup, limit int, self uint32, user func(uint32) (bus.UserInfo, bool),
	apply func(*adw.Avatar, bus.UserInfo)) {
	w.own.box.SetVisible(g.withSelf)
	if g.withSelf {
		w.own.session = self
		if u, ok := user(self); ok {
			w.own.avatar.SetText(u.Name)
			apply(w.own.avatar, u)
		}
	}
	shown, more := g.shown(limit)
	first := 0 // place of the first avatar besides one's own
	if g.withSelf {
		first = 1
	}
	for place, m := range w.minis {
		i := place - first
		if i < 0 || i >= len(shown) {
			m.box.SetVisible(false)
			m.session = 0
			continue
		}
		p := shown[i]
		m.session = p.session
		m.box.SetVisible(true)
		setClass(m.box, "listener", p.listener)
		if u, ok := user(p.session); ok {
			m.avatar.SetText(u.Name)
			apply(m.avatar, u)
		}
	}
	n := first + len(shown)
	w.fixed.SetVisible(n > 0)
	if n > 0 {
		w.fixed.SetSizeRequest(miniUnitPx+miniStepPx*(n-1), miniUnitPx)
	}
	w.more.SetVisible(more > 0)
	if more > 0 {
		w.more.SetText("+" + strconv.Itoa(more))
	}
}

// shows reports whether the group shows session's avatar.
func (w *overviewGroupWidgets) shows(session uint32) bool {
	if w.own.box.Visible() && w.own.session == session {
		return true
	}
	for _, m := range w.minis {
		if m.box.Visible() && m.session == session {
			return true
		}
	}
	return false
}

// userStack is a channel row's overview of who is in it: small avatars
// beside the channel's name, for a closed channel also of everyone in its
// sub-channels. Screen readers get the same as text in the row's
// description; the stack itself is not read.
type userStack struct {
	box    *gtk.Box
	direct *overviewGroupWidgets
	sep    *gtk.Separator
	sub    *overviewGroupWidgets
	tip    *hoverTip
}

func newUserStack() *userStack {
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.AddCSSClass("user-overview")
	box.SetVAlign(gtk.AlignCenter)
	s := &userStack{box: box, direct: newOverviewGroupWidgets(box), tip: newHoverTip(box)}
	s.sep = gtk.NewSeparator(gtk.OrientationVertical)
	s.sep.AddCSSClass("overview-separator")
	box.Append(s.sep)
	s.sub = newOverviewGroupWidgets(box)
	return s
}

// show shows o with at most direct and sub avatars in the two groups.
func (s *userStack) show(o channelOverview, direct, sub int, self uint32, user func(uint32) (bus.UserInfo, bool),
	apply func(*adw.Avatar, bus.UserInfo)) {
	s.direct.show(o.direct, direct, self, user, apply)
	s.sub.show(o.sub, sub, self, user, apply)
	// The line only stands between two groups that both show someone.
	s.sep.SetVisible(o.hasSub && showGroupSeparator && s.direct.showsAnyone() && s.sub.showsAnyone())
}

// showsAnyone reports whether the group shows an avatar or a "+N".
func (w *overviewGroupWidgets) showsAnyone() bool {
	return w.fixed.Visible() || w.more.Visible()
}

// shows reports whether the stack shows session's avatar.
func (s *userStack) shows(session uint32) bool {
	return s.box.Visible() && (s.direct.shows(session) || s.sub.shows(session))
}

func setClass(w gtk.Widgetter, class string, on bool) {
	b := gtk.BaseWidget(w)
	if on {
		b.AddCSSClass(class)
	} else {
		b.RemoveCSSClass(class)
	}
}
