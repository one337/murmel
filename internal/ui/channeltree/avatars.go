package channeltree

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/bus"
)

// applyAvatar shows a user's uploaded avatar in their row, or the
// initials without one.
func (t *Tree) applyAvatar(avatar *adw.Avatar, u bus.UserInfo) { t.avatars.Apply(avatar, u) }
