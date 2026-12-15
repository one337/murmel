package admin

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// passwordEditor opens the general page of a channel whose rules are
// rules, on a server that knows listening in or not, and records the ACL
// writes.
func passwordEditor(t *testing.T, rules []bus.ACLRuleInfo, listeners bool) (*channelEditor, *adw.Dialog, func() []bus.ACLSaveRequested) {
	t.Helper()
	win := testWindow(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	b.Emit(bus.Connected{SelfSession: 1, ChannelListeners: listeners})
	for deadline := time.Now().Add(2 * time.Second); b.State().Connection != bus.StateConnected; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
	}
	var mu sync.Mutex
	var saves []bus.ACLSaveRequested
	t.Cleanup(bus.Subscribe(b, func(ev bus.ACLSaveRequested) { mu.Lock(); saves = append(saves, ev); mu.Unlock() }))
	// The server's answer to the check before a write: the ACL unchanged.
	t.Cleanup(bus.Subscribe(b, func(ev bus.ACLRequested) {
		b.Emit(bus.ACLFetched{ChannelID: ev.ChannelID, Rules: slices.Clone(rules)})
	}))
	var e *channelEditor
	var d *adw.Dialog
	onMain(func() {
		e, d = newChannelEditor(b, bus.ChannelInfo{ID: 5, Name: "Lobby"}, PageGeneral)
		e.acl = &bus.ACLFetched{ChannelID: 5, Rules: rules}
		e.aclLoaded()
		d.Present(win)
	})
	t.Cleanup(func() {
		onMain(func() {
			if d.Parent() != nil {
				d.ForceClose()
			}
		})
	})
	return e, d, func() []bus.ACLSaveRequested {
		// A save that writes the ACL first asks the server again.
		waitFor(t, "the check before writing", func() bool { return !e.checking })
		time.Sleep(200 * time.Millisecond)
		onMain(func() {})
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(saves)
	}
}

// An older Murmel password (Enter only) shows the hint row with
// "Protect". Saving without it writes nothing; after it the hint gives way
// to the note, the focus is on the password, and saving writes the
// official form with the same password.
func TestGTKOlderPasswordHintAndProtect(t *testing.T) {
	needGTK(t)
	e, _, saves := passwordEditor(t, pair("alt", permEnter), true)
	onMain(func() {
		if !e.pwHint.Visible() || e.pwDone.Visible() {
			t.Errorf("hint visible %v, note visible %v", e.pwHint.Visible(), e.pwDone.Visible())
		}
		if d := e.accessGroup.Description(); d != "Users need this password to enter the channel, listen in or reach its sub-channels. Leave it empty for an open channel." {
			t.Errorf("access description %q", d)
		}
		if !gtk.TestAccessibleHasProperty(e.password, gtk.AccessiblePropertyDescription) {
			t.Error("the password field does not describe the hint for screen readers")
		}
		e.save()
	})
	if got := saves(); len(got) != 0 {
		t.Fatalf("saving without Protect wrote %+v", got)
	}

	e, _, saves = passwordEditor(t, pair("alt", permEnter), true)
	onMain(func() {
		e.pwProtect.Emit("clicked") // the button, as the user clicks it
		if e.pwHint.Visible() || !e.pwDone.Visible() || e.pwDone.Label() != "Listening in will be protected too when you save." {
			t.Errorf("after Protect: hint visible %v, note visible %v %q", e.pwHint.Visible(), e.pwDone.Visible(), e.pwDone.Label())
		}
		if f := e.password.Root().Focus(); f == nil || !gtk.BaseWidget(f).IsAncestor(e.password) {
			t.Errorf("the focus is not in the password field but on %v", f)
		}
		e.save()
	})
	got := saves()
	if len(got) != 1 || !slices.Equal(got[0].Rules, pair("alt", permPassword)) {
		t.Fatalf("saved %+v, want the official form", got)
	}
}

// Closing without saving changes nothing, also after "Protect".
func TestGTKOlderPasswordNotSavedChangesNothing(t *testing.T) {
	needGTK(t)
	e, d, saves := passwordEditor(t, pair("alt", permEnter), true)
	onMain(func() {
		e.pwProtect.Emit("clicked")
		d.Close()
	})
	if got := saves(); len(got) != 0 {
		t.Fatalf("closing wrote %+v", got)
	}
}

// No hint for a password that keeps others from listening in, for none,
// and on a server that does not know listening in.
func TestGTKNoHintWithoutNeed(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name      string
		rules     []bus.ACLRuleInfo
		listeners bool
	}{
		{"official", pair("x", permPassword), true},
		{"official + Listen", pair("x", permPassword|permListen), true},
		{"Enter + Listen", pair("x", permEnter|permListen), true},
		{"no password", []bus.ACLRuleInfo{{AppliesCurrent: true, GroupName: "all"}}, true},
		{"older server", pair("x", permEnter), false},
	} {
		e, _, saves := passwordEditor(t, c.rules, c.listeners)
		onMain(func() {
			if e.pwHint.Visible() || e.pwDone.Visible() {
				t.Errorf("%s: hint or note shown", c.name)
			}
			e.save()
		})
		if got := saves(); len(got) != 0 {
			t.Errorf("%s: saving unchanged wrote %+v", c.name, got)
		}
	}
}

// Other permission changes leave a password pair of any form as it is,
// bit for bit and in place.
func TestGTKOtherChangesKeepThePassword(t *testing.T) {
	needGTK(t)
	for name, perms := range passwordForms {
		p := pair("alt", perms)
		rules := []bus.ACLRuleInfo{ownRule, p[0], allowListn, p[1]}
		e, _, saves := passwordEditor(t, rules, true)
		onMain(func() {
			e.work.ownRules[0].Granted |= permListen // a change on the Permissions page
			e.work.dirty = true
			e.save()
		})
		changed := ownRule
		changed.Granted |= permListen
		got := saves()
		if len(got) != 1 || !slices.Equal(got[0].Rules, []bus.ACLRuleInfo{changed, p[0], allowListn, p[1]}) {
			t.Errorf("%s: saved %+v", name, got)
		}
	}
}

// Setting a password writes the official form, on every server.
func TestGTKNewPasswordIsTheOfficialForm(t *testing.T) {
	needGTK(t)
	for _, listeners := range []bool{true, false} {
		e, _, saves := passwordEditor(t, nil, listeners)
		onMain(func() {
			e.password.SetText("neu")
			e.save()
		})
		got := saves()
		if len(got) != 1 || !slices.Equal(got[0].Rules, pair("neu", permPassword)) {
			t.Errorf("listeners %v: saved %+v", listeners, got)
		}
	}
}

// Removing the official client's password opens the channel.
func TestGTKRemovedPasswordOpensTheChannel(t *testing.T) {
	needGTK(t)
	e, _, saves := passwordEditor(t, append([]bus.ACLRuleInfo{ownRule}, pair("alt", permPassword)...), true)
	onMain(func() {
		if pw := e.password.Text(); pw != "alt" {
			t.Errorf("password field shows %q", pw)
		}
		e.password.SetText("")
		e.save()
	})
	got := saves()
	if len(got) != 1 || !slices.Equal(got[0].Rules, []bus.ACLRuleInfo{ownRule}) {
		t.Fatalf("saved %+v", got)
	}
}
