package ui

import (
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/atspitest"
)

// connectedWith shows a connection whose sound devices are in and out.
func connectedWith(t *testing.T, b *bus.Bus, app *App, in, out bus.AudioDeviceState) {
	t.Helper()
	b.Emit(bus.Connected{})
	waitMain(t, "the connection", func() bool { return app.window.connected })
	b.Emit(bus.AudioDevices{Input: in, Output: out})
}

// shows reports whether the status bar shows the mute and deafen toggles
// (true) or the hints in their place (main loop only).
func (s *statusBar) shows() (mute, deafen, micHint, outHint bool) {
	return s.selfMute.Visible(), s.selfDeafen.Visible(), s.micHint.button.Visible(), s.outHint.button.Visible()
}

// Without a microphone, an output or both, the hint stands in for the
// toggle with the toggle's crossed-out icon, greyed out; it names itself.
// A device that comes back brings the toggle back; so does leaving.
func TestGTKMissingDeviceHints(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name            string
		in, out         bus.AudioDeviceState
		micHint, outHnt string // the hint's name ("" = the toggle shows)
		icon            string
	}{
		{"no microphone", bus.AudioDeviceMissing, bus.AudioDeviceOK, "No microphone found", "", iconMicOff},
		{"no output", bus.AudioDeviceOK, bus.AudioDeviceMissing, "", "No sound output found", iconDeafened},
		{"neither", bus.AudioDeviceMissing, bus.AudioDeviceMissing, "No microphone found", "No sound output found", iconMicOff},
		{"microphone not allowed", bus.AudioDeviceNotAllowed, bus.AudioDeviceOK, "Microphone Not Allowed", "", iconMicOff},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, b := testApp(t)
			connectedWith(t, b, app, tt.in, tt.out)
			s := app.window.status
			waitMain(t, "the hints", func() bool {
				mute, deafen, mh, oh := s.shows()
				return mute == (tt.micHint == "") && mh == (tt.micHint != "") &&
					deafen == (tt.outHnt == "") && oh == (tt.outHnt != "")
			})
			onMain(func() {
				for _, c := range []struct {
					h    *deviceHint
					want string
				}{{s.micHint, tt.micHint}, {s.outHint, tt.outHnt}} {
					if c.want == "" {
						continue
					}
					if got := c.h.button.TooltipText(); got != c.want {
						t.Errorf("tooltip %q, want %q", got, c.want)
					}
					img, ok := c.h.button.Child().(*gtk.Image)
					if !ok || !img.HasCSSClass("dimmed") {
						t.Errorf("%s: the icon is not greyed out", c.want)
					}
					if !c.h.button.Sensitive() || !c.h.button.Focusable() && !c.h.button.CanFocus() {
						t.Errorf("%s: the hint cannot be used", c.want)
					}
				}
				if tt.micHint != "" {
					if img := s.micHint.button.Child().(*gtk.Image); img.IconName() != iconMicOff {
						t.Errorf("microphone hint icon %q", img.IconName())
					}
				}
				if tt.outHnt != "" {
					if img := s.outHint.button.Child().(*gtk.Image); img.IconName() != iconDeafened {
						t.Errorf("output hint icon %q", img.IconName())
					}
				}
			})
			b.Emit(bus.AudioDevices{Input: bus.AudioDeviceOK, Output: bus.AudioDeviceOK})
			waitMain(t, "the toggles back", func() bool {
				mute, deafen, mh, oh := s.shows()
				return mute && deafen && !mh && !oh
			})
			b.Emit(bus.AudioDevices{Input: tt.in, Output: tt.out})
			waitMain(t, "the hints again", func() bool {
				_, _, mh, oh := s.shows()
				return mh == (tt.micHint != "") && oh == (tt.outHnt != "")
			})
			b.Emit(bus.Disconnected{})
			waitMain(t, "the toggles after leaving", func() bool {
				mute, deafen, mh, oh := s.shows()
				return mute && deafen && !mh && !oh
			})
		})
	}
}

// Activating the hint neither mutes nor deafens: it opens its note, whose
// button opens the matching preferences page (or, for a microphone that
// is not allowed, asks for the instructions).
func TestGTKDeviceHintOpensItsNote(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name    string
		in, out bus.AudioDeviceState
		output  bool // the output's hint (else the microphone's)
		button  string
		page    string // "" = the instructions are asked for
	}{
		{"no microphone", bus.AudioDeviceMissing, bus.AudioDeviceOK, false, "Preferences", PrefsInputPage},
		{"no output", bus.AudioDeviceOK, bus.AudioDeviceMissing, true, "Preferences", PrefsOutputPage},
		{"not allowed", bus.AudioDeviceNotAllowed, bus.AudioDeviceOK, false, "Instructions", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, b := testApp(t)
			var toggles, help atomic.Int32
			t.Cleanup(bus.Subscribe(b, func(bus.SelfMuteToggle) { toggles.Add(1) }))
			t.Cleanup(bus.Subscribe(b, func(bus.SelfDeafenToggle) { toggles.Add(1) }))
			t.Cleanup(bus.Subscribe(b, func(bus.AudioPermissionHelpRequested) { help.Add(1) }))
			pages := make(chan string, 1)
			onMain(func() { app.OnPreferences(func(page string) { pages <- page }) })
			connectedWith(t, b, app, tt.in, tt.out)
			h := app.window.status.micHint
			if tt.output {
				h = app.window.status.outHint
			}
			waitMain(t, "the hint", func() bool { return h.button.Visible() })
			var muted, deafened bool
			onMain(func() {
				muted, deafened = app.window.status.SelfMuted(), app.window.status.SelfDeafened()
				h.button.Activate()
			})
			waitMain(t, "the note", func() bool { return h.button.Popover().Visible() })
			onMain(func() {
				if h.action.Label() != tt.button {
					t.Errorf("note button %q, want %q", h.action.Label(), tt.button)
				}
				if app.window.status.SelfMuted() != muted || app.window.status.SelfDeafened() != deafened {
					t.Error("activating the hint changed mute or deafen")
				}
				h.action.Activate()
			})
			if tt.page == "" {
				waitMain(t, "the instructions asked for", func() bool { return help.Load() == 1 })
			} else {
				select {
				case got := <-pages:
					if got != tt.page {
						t.Errorf("opened %q, want %q", got, tt.page)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the preferences were not opened")
				}
			}
			time.Sleep(100 * time.Millisecond)
			if n := toggles.Load(); n != 0 {
				t.Errorf("%d mute or deafen requests", n)
			}
		})
	}
}

// The hint is in the focus chain where the toggle was, and the device
// menu beside it stays usable.
func TestGTKDeviceHintTakesTheFocus(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	connectedWith(t, b, app, bus.AudioDeviceMissing, bus.AudioDeviceMissing)
	s := app.window.status
	// The focus chain follows the layout: wait until the hints have their
	// place left of their menus.
	waitMain(t, "the hints laid out", func() bool {
		for _, c := range []struct {
			h    *deviceHint
			menu *gtk.MenuButton
		}{{s.micHint, s.micMenu}, {s.outHint, s.outMenu}} {
			hb, ok1 := c.h.button.ComputeBounds(app.window)
			mb, ok2 := c.menu.ComputeBounds(app.window)
			if !ok1 || !ok2 || hb.Width() == 0 || hb.X()+hb.Width() > mb.X() {
				return false
			}
		}
		return true
	})
	var order []string
	onMain(func() {
		win := &app.window.Window
		// From the window's start through its focus chain, as Tab moves.
		win.SetFocus(nil)
		for range 200 {
			win.ChildFocus(gtk.DirTabForward)
			f := win.Focus()
			if f == nil {
				continue
			}
			for _, c := range []struct {
				w    gtk.Widgetter
				name string
			}{{s.micHint.button, "mic hint"}, {s.outHint.button, "output hint"}, {s.micMenu, "input menu"}, {s.outMenu, "output menu"}} {
				if gtk.BaseWidget(f).IsAncestor(c.w) || coreglib.BaseObject(f).Native() == coreglib.BaseObject(c.w).Native() {
					if len(order) == 0 || order[len(order)-1] != c.name {
						order = append(order, c.name)
					}
				}
			}
			if len(order) >= 4 {
				break
			}
		}
	})
	want := []string{"mic hint", "input menu", "output hint", "output menu"}
	if len(order) != len(want) {
		t.Fatalf("focus reached %q, want %q", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("focus reached %q, want %q", order, want)
		}
	}
}

// One toast per connection says what is missing, with Preferences; a
// microphone that is not allowed gets none (the connection explains it).
func TestGTKMissingDeviceToast(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name    string
		in, out bus.AudioDeviceState
		text    string // "" = no toast
		page    string
	}{
		{"no microphone", bus.AudioDeviceMissing, bus.AudioDeviceOK, "No microphone", PrefsInputPage},
		{"no output", bus.AudioDeviceOK, bus.AudioDeviceMissing, "No sound output", PrefsOutputPage},
		{"neither", bus.AudioDeviceMissing, bus.AudioDeviceMissing, "No audio device", PrefsInputPage},
		{"not allowed", bus.AudioDeviceNotAllowed, bus.AudioDeviceOK, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, b := testApp(t)
			pages := make(chan string, 1)
			onMain(func() { app.OnPreferences(func(page string) { pages <- page }) })
			connectedWith(t, b, app, tt.in, tt.out)
			if tt.text == "" {
				waitMain(t, "the hint", func() bool { return app.window.status.micHint.button.Visible() })
				onMain(func() {
					if toastButton(app.window.toasts, "Preferences") != nil {
						t.Error("a toast for a microphone that is not allowed")
					}
				})
				return
			}
			var button *gtk.Button
			waitMain(t, tt.text, func() bool {
				button = toastButton(app.window.toasts, "Preferences")
				return button != nil && hasLabel(app.window.toasts, tt.text)
			})
			onMain(func() { button.Activate() })
			select {
			case got := <-pages:
				if got != tt.page {
					t.Errorf("opened %q, want %q", got, tt.page)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the preferences were not opened")
			}
			waitMain(t, "the toast gone", func() bool { return !hasLabel(app.window.toasts, tt.text) })
			// Once per connection: the same report again adds none.
			b.Emit(bus.AudioDevices{Input: bus.AudioDeviceOK, Output: bus.AudioDeviceOK})
			b.Emit(bus.AudioDevices{Input: tt.in, Output: tt.out})
			time.Sleep(300 * time.Millisecond)
			onMain(func() {
				if hasLabel(app.window.toasts, tt.text) {
					t.Error("a second toast in the same connection")
				}
			})
			// A new connection tells again.
			connectedWith(t, b, app, tt.in, tt.out)
			waitMain(t, "the toast of the next connection", func() bool { return hasLabel(app.window.toasts, tt.text) })
		})
	}
}

// Once, not again in the next connection, a toast says that images from the
// chat are not being saved, and leads to the preferences of the chat.
func TestGTKImagesNotSavedToast(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	pages := make(chan string, 1)
	onMain(func() { app.OnPreferences(func(page string) { pages <- page }) })
	connectedWith(t, b, app, bus.AudioDeviceOK, bus.AudioDeviceOK)
	b.Emit(bus.ChatImagesNotSaved{})
	const text = "Images are not being saved"
	var button *gtk.Button
	waitMain(t, "the toast", func() bool {
		button = toastButton(app.window.toasts, "Preferences")
		return button != nil && hasLabel(app.window.toasts, text)
	})
	onMain(func() { button.Activate() })
	select {
	case got := <-pages:
		if got != PrefsChatPage {
			t.Errorf("opened %q, want %q", got, PrefsChatPage)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the preferences were not opened")
	}
	waitMain(t, "the toast gone", func() bool { return !hasLabel(app.window.toasts, text) })
	connectedWith(t, b, app, bus.AudioDeviceOK, bus.AudioDeviceOK)
	b.Emit(bus.ChatImagesNotSaved{})
	time.Sleep(300 * time.Millisecond)
	onMain(func() {
		if hasLabel(app.window.toasts, text) {
			t.Error("a second toast")
		}
	})
}

// The window's toasts stand above the status bar, not on its buttons or
// the meter: the one about a missing device and the one about an output
// that plays nothing.
func TestGTKToastsStandAboveTheStatusBar(t *testing.T) {
	needGTK(t)
	for _, text := range []string{"No microphone", "No audio on the output device"} {
		t.Run(text, func(t *testing.T) { toastAboveStatusBar(t, text) })
	}
}

func toastAboveStatusBar(t *testing.T, text string) {
	app, b := testApp(t)
	if text == "No microphone" {
		connectedWith(t, b, app, bus.AudioDeviceMissing, bus.AudioDeviceOK)
	} else {
		connectedWith(t, b, app, bus.AudioDeviceOK, bus.AudioDeviceOK)
		b.Emit(bus.AudioDeviceProblem{})
	}
	// check waits until the toast stands still (it slides in) and
	// compares where it ends with where the status bar begins.
	check := func(text string) {
		t.Helper()
		var last float32 = -1
		steady := 0
		waitMain(t, text+" standing still", func() bool {
			toast := toastWidget(app.window.toasts, text)
			if toast == nil {
				return false
			}
			tb, ok := toast.ComputeBounds(app.window)
			if !ok || tb.Height() < 24 {
				return false
			}
			if end := tb.Y() + tb.Height(); end == last {
				steady++
			} else {
				last, steady = end, 0
			}
			return steady >= 3
		})
		onMain(func() {
			sb, ok := app.window.status.root.ComputeBounds(app.window)
			if !ok || !app.window.status.root.Mapped() {
				t.Fatal("the status bar is not shown")
			}
			if last > sb.Y() {
				t.Errorf("%s: the toast ends at %v, the status bar begins at %v", text, last, sb.Y())
			}
		})
	}
	check(text)
}

// toastWidget returns the toast showing text below w, or nil (main loop
// only).
func toastWidget(w gtk.Widgetter, text string) *gtk.Widget {
	base := gtk.BaseWidget(w)
	if base.HasCSSClass("toast") || base.CSSName() == "toast" {
		if hasLabel(w, text) {
			return base
		}
	}
	for child := base.FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if t := toastWidget(child, text); t != nil {
			return t
		}
	}
	return nil
}

// The hints name themselves for screen readers by what they say, and
// describe themselves by their note; asked over AT-SPI.
func TestGTKDeviceHintOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKDeviceHintOverATSPI") {
		return
	}
	app, b := testApp(t)
	connectedWith(t, b, app, bus.AudioDeviceMissing, bus.AudioDeviceMissing)
	root := atspitest.Root(t)
	for _, c := range []struct{ name, desc string }{
		{"No microphone found", "The others hear you once a microphone is connected."},
		{"No sound output found", "You hear the others once speakers or headphones are connected."},
	} {
		var found atspitest.Node
		var ok bool
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !ok; time.Sleep(50 * time.Millisecond) {
			for _, n := range root.Find("", c.name) {
				if n.Showing() && n.Role() != "label" && n.Role() != "tool tip" {
					found, ok = n, true
				}
			}
		}
		if !ok {
			t.Errorf("no showing control named %q", c.name)
			continue
		}
		if d := found.Description(); d != c.desc {
			t.Errorf("%q (%s) is described as %q, want %q", c.name, found.Role(), d, c.desc)
		}
	}
}

// The mute button of the chat header (narrow layout) shows the same hint
// as the one below the channel tree and does not mute either. (The test
// window has no chat view to carry the header, so the note itself is
// tested on the status bar's hint, the same building block.)
func TestGTKNarrowMuteShowsTheHint(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name  string
		in    bus.AudioDeviceState
		title string
	}{
		{"no microphone", bus.AudioDeviceMissing, "No microphone found"},
		{"not allowed", bus.AudioDeviceNotAllowed, "Microphone Not Allowed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, b := testApp(t)
			var toggles atomic.Int32
			t.Cleanup(bus.Subscribe(b, func(bus.SelfMuteToggle) { toggles.Add(1) }))
			connectedWith(t, b, app, tt.in, bus.AudioDeviceOK)
			w := app.window
			waitMain(t, "the hint in the chat header", func() bool { return w.narrowHint.button.Visible() && !w.narrowMute.Visible() })
			var muted bool
			onMain(func() {
				if got := w.narrowHint.button.TooltipText(); got != tt.title {
					t.Errorf("tooltip %q, want %q", got, tt.title)
				}
				if w.narrowHint.button.Direction() != gtk.ArrowDown {
					t.Error("the note does not open downwards from the header")
				}
				if w.narrowHint.button.Parent() == nil || coreglib.BaseObject(w.narrowHint.button.Parent()).Native() != coreglib.BaseObject(w.narrowVoice).Native() {
					t.Error("the hint is not among the narrow voice controls")
				}
				muted = w.status.SelfMuted()
				w.narrowHint.button.Activate()
			})
			time.Sleep(200 * time.Millisecond)
			onMain(func() {
				if w.status.SelfMuted() != muted || w.narrowMute.Active() != muted {
					t.Error("activating the hint changed mute")
				}
			})
			if n := toggles.Load(); n != 0 {
				t.Errorf("%d mute requests", n)
			}
			b.Emit(bus.AudioDevices{Input: bus.AudioDeviceOK, Output: bus.AudioDeviceOK})
			waitMain(t, "the mute button back", func() bool { return !w.narrowHint.button.Visible() && w.narrowMute.Visible() })
			b.Emit(bus.AudioDevices{Input: tt.in, Output: bus.AudioDeviceOK})
			waitMain(t, "the hint again", func() bool { return w.narrowHint.button.Visible() })
			b.Emit(bus.Disconnected{})
			waitMain(t, "the mute button after leaving", func() bool { return !w.narrowHint.button.Visible() && w.narrowMute.Visible() })
		})
	}
}

// Opening the hint closes the notice about the missing device: not two
// Preferences buttons side by side.
func TestGTKOpeningTheHintClosesTheToast(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name    string
		in, out bus.AudioDeviceState
		text    string
		output  bool
	}{
		{"no microphone", bus.AudioDeviceMissing, bus.AudioDeviceOK, "No microphone", false},
		{"no output", bus.AudioDeviceOK, bus.AudioDeviceMissing, "No sound output", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, b := testApp(t)
			connectedWith(t, b, app, tt.in, tt.out)
			waitMain(t, "the toast", func() bool { return hasLabel(app.window.toasts, tt.text) })
			h := app.window.status.micHint
			if tt.output {
				h = app.window.status.outHint
			}
			onMain(func() { h.button.Activate() })
			waitMain(t, "the note open and the toast gone", func() bool {
				return h.button.Popover().Visible() && toastButton(app.window.toasts, "Preferences") == nil
			})
		})
	}
}
