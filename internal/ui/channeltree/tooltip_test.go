package channeltree

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// A row has one microphone and one speaker: the microphone for being
// muted for any reason, the speaker for being deafened. Each carries a
// lock when the server is among the reasons, and its tooltip names every
// reason; being deafened comes with being muted the same way.
func TestMicAndSpeakerStates(t *testing.T) {
	for _, c := range []struct {
		name         string
		u            bus.UserInfo
		mic, speaker iconState
	}{
		{"nothing", bus.UserInfo{}, iconState{}, iconState{}},
		{"self muted", bus.UserInfo{SelfMuted: true}, iconState{true, false, "Muted themselves"}, iconState{}},
		{"server muted", bus.UserInfo{Muted: true}, iconState{true, true, "Muted on the server"}, iconState{}},
		{"both muted", bus.UserInfo{SelfMuted: true, Muted: true},
			iconState{true, true, "Muted themselves, muted on the server"}, iconState{}},
		{"suppressed", bus.UserInfo{Suppressed: true}, iconState{true, true, "Not allowed to speak in this channel"}, iconState{}},
		{"self muted, suppressed", bus.UserInfo{SelfMuted: true, Suppressed: true},
			iconState{true, true, "Muted themselves, not allowed to speak in this channel"}, iconState{}},
		{"self deafened", bus.UserInfo{SelfDeafened: true, SelfMuted: true},
			iconState{true, false, "Muted themselves"}, iconState{true, false, "Deafened themselves"}},
		// A late joiner may learn only of self_deaf: the microphone shows too.
		{"self deafened only", bus.UserInfo{SelfDeafened: true},
			iconState{true, false, "Muted themselves"}, iconState{true, false, "Deafened themselves"}},
		{"server deafened", bus.UserInfo{Deafened: true, Muted: true},
			iconState{true, true, "Muted on the server"}, iconState{true, true, "Deafened on the server"}},
		{"self deafened, server muted", bus.UserInfo{SelfDeafened: true, SelfMuted: true, Muted: true},
			iconState{true, true, "Muted themselves, muted on the server"}, iconState{true, false, "Deafened themselves"}},
		{"everything", bus.UserInfo{SelfDeafened: true, SelfMuted: true, Deafened: true, Muted: true, Suppressed: true},
			iconState{true, true, "Muted themselves, muted on the server, not allowed to speak in this channel"},
			iconState{true, true, "Deafened themselves, deafened on the server"}},
	} {
		if got := micState(c.u); got != c.mic {
			t.Errorf("%s: microphone %+v, want %+v", c.name, got, c.mic)
		}
		if got := speakerState(c.u); got != c.speaker {
			t.Errorf("%s: speaker %+v, want %+v", c.name, got, c.speaker)
		}
	}
}

// rowIcons counts a row's icons by name (shown or not) and lists the
// shown mute and deafen icons with their lock and tooltip.
func rowIcons(r *userRowWidgets) (count map[string]int, shown string) {
	count = map[string]int{}
	for w := gtk.BaseWidget(r.box).FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
		var imgs []gtk.Widgetter
		if ov, ok := w.(*gtk.Overlay); ok {
			imgs = append(imgs, ov.Child())
			for c := gtk.BaseWidget(ov.Child()).NextSibling(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				imgs = append(imgs, c)
			}
		} else {
			imgs = append(imgs, w)
		}
		for _, i := range imgs {
			if img, ok := i.(*gtk.Image); ok && img.IconName() != "" {
				count[img.IconName()]++
			}
		}
	}
	for _, s := range []*stateIcon{r.mic, r.speaker} {
		if s.root.Visible() {
			lock := ""
			if s.emblem.Visible() {
				lock = " + lock"
			}
			shown += s.image.IconName() + lock + " (" + s.image.TooltipText() + "); "
		}
	}
	return count, shown
}

// In the own row and in others', a row shows at most one microphone and
// one speaker, named like their tooltips. Each is a 20 px square in the
// middle of the row: the 16 px icon in its upper left corner, the nameless
// lock of at most 10 px in its lower right one, covering only the icon's
// outermost corner and clear of the next icon. Priority speaker and
// recording stay as they were.
func TestGTKStateIconsInRows(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := focusTree(t, 5, 40)
	for _, session := range []uint32{self.id, 20} {
		var base bus.UserInfo
		onMain(func() { base = tree.model.users[session] })
		onMain(func() {
			r := tree.userRows[session]
			for _, s := range []*stateIcon{r.mic, r.speaker} {
				e := s.emblem
				if e.IconName() != "changes-prevent-symbolic" || e.PixelSize() > 10 || e.PixelSize() < 9 ||
					e.AccessibleRole() != gtk.AccessibleRolePresentation ||
					gtk.TestAccessibleHasProperty(e, gtk.AccessiblePropertyLabel) || e.CanTarget() {
					t.Errorf("user %d, %s: the lock is not a nameless lock of 9 or 10 px", session, s.image.IconName())
				}
			}
		})
		for _, c := range []struct {
			name  string
			set   func(*bus.UserInfo)
			shown string
		}{
			{"self muted", func(u *bus.UserInfo) { u.SelfMuted = true },
				"microphone-disabled-symbolic (Muted themselves); "},
			{"server muted", func(u *bus.UserInfo) { u.Muted = true },
				"microphone-disabled-symbolic + lock (Muted on the server); "},
			{"suppressed", func(u *bus.UserInfo) { u.Suppressed = true },
				"microphone-disabled-symbolic + lock (Not allowed to speak in this channel); "},
			{"self deafened", func(u *bus.UserInfo) { u.SelfDeafened, u.SelfMuted = true, true },
				"microphone-disabled-symbolic (Muted themselves); audio-volume-muted-symbolic (Deafened themselves); "},
			{"server deafened", func(u *bus.UserInfo) { u.Deafened, u.Muted = true, true },
				"microphone-disabled-symbolic + lock (Muted on the server); audio-volume-muted-symbolic + lock (Deafened on the server); "},
			{"everything", func(u *bus.UserInfo) {
				u.SelfDeafened, u.SelfMuted, u.Deafened, u.Muted, u.Suppressed = true, true, true, true, true
			}, "microphone-disabled-symbolic + lock (Muted themselves, muted on the server, not allowed to speak in this channel); " +
				"audio-volume-muted-symbolic + lock (Deafened themselves, deafened on the server); "},
			{"priority, recording", func(u *bus.UserInfo) { u.PrioritySpeaker, u.Recording = true, true }, "priority; recording; "},
			{"nothing", func(*bus.UserInfo) {}, ""},
		} {
			u := base
			c.set(&u)
			b.Emit(bus.UserUpdated{User: u, Changed: bus.UserChangeAudio | bus.UserChangePrioritySpeaker | bus.UserChangeRecording})
			state := func() string {
				r := tree.userRows[session]
				_, shown := rowIcons(r)
				// Priority speaker and recording also tell when this update
				// has arrived.
				if r.icons[iconPrioritySpeaker].Visible() {
					shown += "priority; "
				}
				if r.icons[iconRecording].Visible() {
					shown += "recording; "
				}
				return shown
			}
			waitFor(t, c.name+": the row's icons", func() bool { return state() == c.shown })
			if c.name == "everything" {
				checkStateUnits(t, tree.userRows[session])
			}
			onMain(func() {
				r := tree.userRows[session]
				count, _ := rowIcons(r)
				if count["microphone-disabled-symbolic"] != 1 || count["audio-volume-muted-symbolic"] != 1 ||
					count["changes-prevent-symbolic"] != 2 || count["action-unavailable-symbolic"] != 0 {
					t.Errorf("user %d, %s: icons in the row %v, want one microphone, one speaker, a lock on each", session, c.name, count)
				}
				for _, s := range []*stateIcon{r.mic, r.speaker} {
					named := gtk.TestAccessibleHasProperty(s.image, gtk.AccessiblePropertyLabel)
					if named != (s.image.TooltipText() != "") || s.root.Visible() != (s.image.TooltipText() != "") {
						t.Errorf("user %d, %s: %s shown %v, named %v, tooltip %q", session, c.name, s.image.IconName(),
							s.root.Visible(), named, s.image.TooltipText())
					}
				}
				if got := r.root.TooltipText(); got != "" {
					t.Errorf("user %d, %s: user row has the tooltip %q", session, c.name, got)
				}
				if got := gtk.BaseWidget(r.root.Child()).AccessibleRole(); got != gtk.AccessibleRoleNone {
					t.Errorf("user %d, %s: user row content has the role %v, want none", session, c.name, got)
				}
			})
		}
		// Speech while muted lights up the microphone, not the speaker,
		// and the light goes when the speech ends.
		u := base
		u.SelfDeafened, u.SelfMuted, u.Muted, u.Suppressed = true, true, true, true
		b.Emit(bus.UserUpdated{User: u, Changed: bus.UserChangeAudio})
		lit := func() string {
			r, got := tree.userRows[session], ""
			for _, s := range []*stateIcon{r.mic, r.speaker} {
				if s.image.HasCSSClass("muted-speaking") {
					got += s.image.IconName() + " "
				}
			}
			return got
		}
		b.Emit(bus.VoiceActivity{Session: session, Active: true})
		waitFor(t, "the muted microphone to light up", func() bool { return lit() == "microphone-disabled-symbolic " })
		b.Emit(bus.VoiceActivity{Session: session, Active: false})
		waitFor(t, "the light to go", func() bool { return lit() == "" })
		b.Emit(bus.UserUpdated{User: base, Changed: bus.UserChangeAudio})
	}
}

// checkStateUnits measures where a row's shown microphone and speaker and
// their locks were laid out.
func checkStateUnits(t *testing.T, r *userRowWidgets) {
	t.Helper()
	waitFor(t, "the icons to be laid out", func() bool {
		return gtk.BaseWidget(r.speaker.root).Width() > 0 && gtk.BaseWidget(r.speaker.emblem).Width() > 0
	})
	onMain(func() {
		for _, s := range []*stateIcon{r.mic, r.speaker} {
			checkUnit(t, s.emblemUnit, r.root)
		}
		if m, sp := bounds(t, r.mic.emblem, r.root), bounds(t, r.speaker.root, r.root); m.x+m.w >= sp.x {
			t.Errorf("microphone's lock ends at %v, speaker starts at %v", m.x+m.w, sp.x)
		}
	})
}

type box struct{ x, y, w, h float32 }

// bounds is where w lies in target.
func bounds(t *testing.T, w, target gtk.Widgetter) box {
	t.Helper()
	b, ok := gtk.BaseWidget(w).ComputeBounds(target)
	if !ok {
		t.Fatalf("no bounds")
	}
	return box{b.X(), b.Y(), b.Width(), b.Height()}
}

// checkUnit checks the layout of a shown state icon with its emblem in
// row: a 20 px square in the middle of the row, the 16 px icon in its
// upper left corner, the nameless 9 px emblem in its lower right one.
// Call it on the main loop.
func checkUnit(t *testing.T, s *emblemUnit, row *gtk.ListBoxRow) {
	t.Helper()
	name := s.image.IconName() + " + " + s.emblem.IconName()
	if u := bounds(t, s.root, s.root); u.w != 20 || u.h != 20 {
		t.Errorf("%s: unit %vx%v, want 20x20", name, u.w, u.h)
	}
	if i := bounds(t, s.image, s.root); i != (box{0, 0, 16, 16}) {
		t.Errorf("%s: icon at %+v, want 16 px in the upper left corner", name, i)
	}
	// The 9 px emblem and its 1 px outline fill the lower right corner;
	// the emblem reaches 6 px into the icon.
	if e := bounds(t, s.emblem, s.root); e != (box{10, 10, 9, 9}) {
		t.Errorf("%s: emblem at %+v, want 9 px at 10,10 in the unit's lower right corner", name, e)
	}
	e := s.emblem
	if e.AccessibleRole() != gtk.AccessibleRolePresentation || gtk.TestAccessibleHasProperty(e, gtk.AccessiblePropertyLabel) ||
		e.CanTarget() || !e.HasCSSClass("state-emblem") {
		t.Errorf("%s: the emblem is not a nameless, outlined emblem that leaves hovering to the icon", name)
	}
	// In the middle of the row.
	u, r := bounds(t, s.root, row), gtk.BaseWidget(row)
	if mid := u.y + u.h/2 - float32(r.Height())/2; mid > 1 || mid < -1 {
		t.Errorf("%s: unit %v px off the row's middle", name, mid)
	}
	if u.y < 0 || u.y+u.h > float32(r.Height()) {
		t.Errorf("%s: unit at y %v..%v outside the row of %d px", name, u.y, u.y+u.h, r.Height())
	}
}
