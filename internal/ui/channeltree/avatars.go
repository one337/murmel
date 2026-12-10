package channeltree

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/avatars"
)

// UseAvatars makes the tree take decoded avatars from c (shared with the
// chat, so each is decoded once) instead of its own cache.
func (t *Tree) UseAvatars(c *avatars.Cache) { t.avatars = c }

// applyAvatar shows a user's uploaded avatar in their row, or the
// initials without one.
func (t *Tree) applyAvatar(avatar *adw.Avatar, u bus.UserInfo) { t.avatars.Apply(avatar, u) }
