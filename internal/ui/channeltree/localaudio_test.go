package channeltree

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/resources"
)

// What one set for oneself shows on a user's row as the person with an
// emblem, built like the microphone with its lock: the wrench for a
// volume other than 100 % (the person at full strength), the cross with
// the person in the error colour for being muted. Muted wins over a
// volume, but the tooltip and the description tell both. Nothing set (or
// a volume that rounds to 100 %) shows nothing.
func TestGTKLocalAudioBadge(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := focusTree(t, 5, 40)
	const session = 20
	row := func() *userRowWidgets { return tree.userRows[session] }
	for _, c := range []struct {
		name          string
		volume        float64
		muted         bool
		emblem        string // "" when nothing is shown
		red           bool
		tooltip, desc string
	}{
		{"volume", 0.5, false, "murmel-wrench-symbolic", false, "Volume for you: 50%", "volume for you: 50%"},
		{"muted", 1, true, "murmel-cross-symbolic", true, "Muted for you", "muted for you"},
		{"muted with a volume", 1.5, true, "murmel-cross-symbolic", true, "Muted for you, volume 150%", "muted for you, volume 150%"},
		{"volume again", 1.5, false, "murmel-wrench-symbolic", false, "Volume for you: 150%", "volume for you: 150%"},
		{"nothing", 1, false, "", false, "", ""},
		{"rounds to 100 %", 1.001, false, "", false, "", ""},
	} {
		b.Emit(bus.UserLocalAudioChanged{Session: session, Volume: c.volume, Muted: c.muted})
		waitFor(t, c.name+": the row to take it", func() bool {
			a := row().local
			return a.volume == c.volume && a.muted == c.muted
		})
		if c.emblem != "" {
			waitFor(t, c.name+": the badge to be laid out", func() bool {
				return gtk.BaseWidget(row().localAudio.emblem).Width() > 0
			})
		}
		onMain(func() {
			r := row()
			u := r.localAudio
			if c.emblem == "" {
				if u.root.Visible() || u.emblem.Visible() {
					t.Errorf("%s: the person or its emblem shows", c.name)
				}
			} else {
				if !u.root.Visible() || !u.emblem.Visible() || u.image.IconName() != "murmel-person-symbolic" ||
					u.emblem.IconName() != c.emblem {
					t.Errorf("%s: shows %v %s + %v %s, want murmel-person-symbolic + %s", c.name,
						u.root.Visible(), u.image.IconName(), u.emblem.Visible(), u.emblem.IconName(), c.emblem)
				}
				checkUnit(t, u, r.root)
				if u.image.TooltipText() != c.tooltip {
					t.Errorf("%s: tooltip %q, want %q", c.name, u.image.TooltipText(), c.tooltip)
				}
			}
			if red := u.image.HasCSSClass("local-muted"); red != c.red || u.emblem.HasCSSClass("local-muted") != c.red {
				t.Errorf("%s: person red %v, emblem red %v, want %v", c.name, red, u.emblem.HasCSSClass("local-muted"), c.red)
			}
			for _, class := range []string{"dimmed", "dim-label", "local-audio"} {
				if u.image.HasCSSClass(class) {
					t.Errorf("%s: the person is dimmed (%s)", c.name, class)
				}
			}
			if got := r.text.desc; got != c.desc {
				t.Errorf("%s: description %q, want %q", c.name, got, c.desc)
			}
		})
	}
}

// The person, the wrench, the cross and both ears come with Murmel's GResource,
// where the application points the icon theme.
func TestGTKStateIconsAreShipped(t *testing.T) {
	needGTK(t)
	resources.Register()
	var missing []string
	onMain(func() {
		theme := gtk.NewIconTheme()
		theme.AddResourcePath("/io/github/one337/murmel/icons")
		for _, name := range []string{iconPerson, emblemAdjusted, emblemLocalMuted, iconListening, iconListeningAdjusted} {
			if !theme.HasIcon(name) {
				missing = append(missing, name)
			}
		}
	})
	if len(missing) != 0 {
		t.Errorf("the GResource lacks %v", missing)
	}
}

// The badges and the menus' "Reset Volume" entry agree on what counts as
// 100 %: a volume that rounds to 100 % shows no badge and leaves the entry
// greyed out, one that rounds to anything else shows the badge and makes
// the entry available. This holds for a user's row and menu and for one's
// own listener row and its menu.
func TestGTKBadgeAndResetAgree(t *testing.T) {
	needGTK(t)
	factors := []float64{1.004, 1.006, 0.996, 0.994}
	tree, b, _, _ := focusTree(t, 5, 40)
	for _, v := range factors {
		b.Emit(bus.UserLocalAudioChanged{Session: 20, Volume: v})
		waitFor(t, "the row to take the volume", func() bool { return tree.userRows[20].local.volume == v })
		// The row may still hold the earlier, closed menu: take the open one.
		onMain(func() { tree.showUserMenu(20, 5, 5) })
		var pop *gtk.PopoverMenu
		waitFor(t, "the menu to open", func() bool {
			if tree.menu != nil {
				pop = tree.menu.popover
			}
			return pop != nil
		})
		onMain(func() {
			badge, reset := tree.userRows[20].localAudio.root.Visible(), entrySensitive(t, pop, "Reset Volume")
			if badge != reset || badge != (percent(v) != 100) {
				t.Errorf("user volume %v: badge %v, reset available %v", v, badge, reset)
			}
			pop.Popdown()
		})
		waitFor(t, "the menu to close", func() bool { return tree.menu == nil })
	}
	ltree, lb, _ := listenerTree(t)
	for _, v := range factors {
		lb.Emit(bus.ListeningVolumesChanged{Volumes: map[uint32]float64{2: v}})
		waitFor(t, "the row to take the volume", func() bool { return ltree.listenerRows[listenerKey{1, 2}].listenVolume == v })
		pop := openOwnListenerMenu(t, ltree)
		onMain(func() {
			badge, reset := ltree.listenerRows[listenerKey{1, 2}].ear.emblem.Visible(), entrySensitive(t, pop, "Reset Volume")
			if badge != reset || badge != (percent(v) != 100) {
				t.Errorf("listening volume %v: badge %v, reset available %v", v, badge, reset)
			}
			pop.Popdown()
		})
		waitFor(t, "the menu to close", func() bool { return ltree.menu == nil })
	}
}

// One's own row never shows a volume or mute set for oneself, not even
// when one was remembered for this account: there it has no effect. The
// same value on another user shows.
func TestGTKOwnRowShowsNoLocalAudio(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := focusTree(t, 5, 40)
	const self, other = 1, 20
	for _, c := range []struct {
		volume float64
		muted  bool
	}{{0.27, false}, {1, true}, {1.5, true}} {
		b.Emit(bus.UserLocalAudioChanged{Session: self, Volume: c.volume, Muted: c.muted})
		b.Emit(bus.UserLocalAudioChanged{Session: other, Volume: c.volume, Muted: c.muted})
		waitFor(t, "the other user's row to take it", func() bool {
			a := tree.userRows[other].local
			return a.volume == c.volume && a.muted == c.muted
		})
		onMain(func() {
			r := tree.userRows[self]
			if u := r.localAudio; u.root.Visible() || u.emblem.Visible() || u.image.TooltipText() != "" {
				t.Errorf("%+v: the own row shows a badge (tooltip %q)", c, u.image.TooltipText())
			}
			if strings.Contains(r.text.desc, "for you") {
				t.Errorf("%+v: the own row reads %q", c, r.text.desc)
			}
			if r.local != (localAudio{volume: 1}) {
				t.Errorf("%+v: the own row holds %+v", c, r.local)
			}
			if !tree.userRows[other].localAudio.root.Visible() {
				t.Errorf("%+v: another user's row shows no badge", c)
			}
		})
	}
	onMain(func() {
		if a := tree.localAudioOf(self); a != (localAudio{volume: 1}) {
			t.Errorf("own menu gets %+v", a)
		}
	})
}
