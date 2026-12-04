package ui

import (
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// What keeps the own voice from being sent shows a lock: muted or deafened
// by the server, or not allowed to speak in the channel; the reasons tell
// them apart, being deafened by the server includes being muted by it. The
// own choice is no reason here.
func TestServerHoldOf(t *testing.T) {
	for _, c := range []struct {
		name    string
		u       bus.UserInfo
		icon    string
		tooltip string
		text    string
	}{
		{"nothing", bus.UserInfo{}, "", "", ""},
		{"own choice", bus.UserInfo{SelfMuted: true, SelfDeafened: true}, "", "", ""},
		{"server muted", bus.UserInfo{Muted: true}, "changes-prevent-symbolic", "Muted on the server", "Muted on the server"},
		{"server deafened", bus.UserInfo{Deafened: true, Muted: true}, "changes-prevent-symbolic",
			"Deafened on the server", "Deafened on the server"},
		{"suppressed", bus.UserInfo{Suppressed: true}, "changes-prevent-symbolic",
			"Not allowed to speak in this channel", "Not allowed to speak in this channel"},
		{"server muted and suppressed", bus.UserInfo{Muted: true, Suppressed: true}, "changes-prevent-symbolic",
			"Muted on the server\nNot allowed to speak in this channel",
			"Muted on the server. Not allowed to speak in this channel"},
	} {
		h := serverHoldOf(c.u)
		if h.icon != c.icon || h.tooltip() != c.tooltip || h.text() != c.text {
			t.Errorf("%s: icon %q tooltip %q text %q, want %q %q %q", c.name, h.icon, h.tooltip(), h.text(), c.icon, c.tooltip, c.text)
		}
	}
}

// holdShown is what the window shows of the server's hold on the voice:
// next to the meter and next to the narrow mute button (icon, tooltip,
// whether it has a name), and whether the meter and the narrow mute button
// have a description.
type holdShown struct {
	icon, tip, narrowIcon, narrowTip string
	named, narrowNamed               bool
	meterDesc, narrowDesc            bool
}

func holdOf(app *App) holdShown {
	var h holdShown
	onMain(func() {
		w := app.window
		img, nimg := w.status.hold.image, w.narrowHold.image
		if img.Visible() {
			h.icon, h.tip = img.IconName(), img.TooltipText()
		}
		if nimg.Visible() {
			h.narrowIcon, h.narrowTip = nimg.IconName(), nimg.TooltipText()
		}
		h.named = gtk.TestAccessibleHasProperty(img, gtk.AccessiblePropertyLabel)
		h.narrowNamed = gtk.TestAccessibleHasProperty(nimg, gtk.AccessiblePropertyLabel)
		h.meterDesc = gtk.TestAccessibleHasProperty(w.status.meterBtn, gtk.AccessiblePropertyDescription)
		h.narrowDesc = gtk.TestAccessibleHasProperty(w.narrowMute, gtk.AccessiblePropertyDescription)
	})
	return h
}

// The server's hold on the own voice shows next to the meter and next to
// the narrow mute button, named for screen readers and in the meter's
// description, and goes with the connection. The mute and deafen buttons
// keep showing only the own choice; other users' states change nothing.
func TestGTKServerHoldNextToTheMeter(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	recordToggles(t, b)
	none := holdShown{}
	shown := func(icon, tip string) holdShown {
		return holdShown{icon: icon, tip: tip, narrowIcon: icon, narrowTip: tip,
			named: true, narrowNamed: true, meterDesc: true, narrowDesc: true}
	}
	self := func(u bus.UserInfo) bus.UserInfo {
		u.Session, u.Name = testSelf, "Tester"
		return u
	}
	update := func(u bus.UserInfo) bus.Event {
		return bus.UserUpdated{User: u, Changed: bus.UserChangeAudio}
	}
	lock := "changes-prevent-symbolic"
	for _, st := range []struct {
		name string
		ev   bus.Event
		want holdShown
	}{
		{"start", nil, none},
		{"connected muted by the server", bus.Connected{SelfSession: testSelf,
			Users: []bus.UserInfo{self(bus.UserInfo{Muted: true}), {Session: 8, Name: "Other"}}}, shown(lock, "Muted on the server")},
		{"unmuted", update(self(bus.UserInfo{})), none},
		{"another user muted", update(bus.UserInfo{Session: 8, Name: "Other", Muted: true, Deafened: true}), none},
		{"own choice", update(self(bus.UserInfo{SelfMuted: true})), none},
		{"deafened", update(self(bus.UserInfo{Deafened: true, Muted: true})), shown(lock, "Deafened on the server")},
		{"suppressed", update(self(bus.UserInfo{Suppressed: true})), shown(lock, "Not allowed to speak in this channel")},
		{"muted and suppressed", update(self(bus.UserInfo{Muted: true, Suppressed: true})),
			shown(lock, "Muted on the server\nNot allowed to speak in this channel")},
		{"disconnected", bus.Disconnected{Reason: bus.DisconnectError}, none},
		{"connected free", bus.Connected{SelfSession: testSelf, Users: []bus.UserInfo{self(bus.UserInfo{})}}, none},
		{"muted again", update(self(bus.UserInfo{Muted: true})), shown(lock, "Muted on the server")},
		{"connect error", bus.ConnectError{Text: "refused"}, none},
	} {
		if st.ev != nil {
			b.Emit(st.ev)
		}
		flushBus(t, b)
		if got := holdOf(app); got != st.want {
			t.Errorf("%s: shown %+v, want %+v", st.name, got, st.want)
		}
		// The buttons show the own choice only: never pressed by the
		// server, their icons those of the own (unpressed) state.
		var mute, deaf, narrow bool
		var muteIc, deafIc, narrowIc string
		onMain(func() {
			s := app.window.status
			mute, deaf, narrow = s.selfMute.Active(), s.selfDeafen.Active(), app.window.narrowMute.Active()
			muteIc, deafIc, narrowIc = s.selfMute.IconName(), s.selfDeafen.IconName(), app.window.narrowMute.IconName()
		})
		if mute || deaf || narrow || muteIc != muteIcon(false) || deafIc != deafenIcon(false) || narrowIc != muteIcon(false) {
			t.Errorf("%s: buttons pressed %v %v %v, icons %q %q %q; want the own open choice", st.name,
				mute, deaf, narrow, muteIc, deafIc, narrowIc)
		}
	}
}

// The narrow layout shows the hold next to its mute button, which it
// shows and hides together with it.
func TestGTKNarrowVoiceControlsHoldTheHint(t *testing.T) {
	needGTK(t)
	app, _ := testApp(t)
	var muteIn, hintIn, sameBox bool
	onMain(func() {
		w := app.window
		box := gtk.BaseWidget(w.NarrowVoiceControls())
		native := func(o coreglib.Objector) uintptr { return coreglib.BaseObject(o).Native() }
		muteIn = w.narrowMute.Parent() != nil && native(w.narrowMute.Parent()) == native(box)
		hintIn = w.narrowHold.image.Parent() != nil && native(w.narrowHold.image.Parent()) == native(box)
		w.setCollapsed(true)
		sameBox = box.Visible()
		w.setCollapsed(false)
		sameBox = sameBox && !box.Visible()
	})
	if !muteIn || !hintIn || !sameBox {
		t.Errorf("narrow controls: mute inside %v, hint inside %v, shown with the narrow layout %v", muteIn, hintIn, sameBox)
	}
}
