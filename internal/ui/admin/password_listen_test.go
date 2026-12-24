package admin

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// passwordEditor opens the general page of a channel whose rules are
// rules, on a server that knows listening in or not, and records the ACL
// writes.
func passwordEditor(t *testing.T, rules []bus.ACLRuleInfo, listeners bool) (*channelEditor, *adw.Dialog, func() []bus.ACLSaveRequested) {
	t.Helper()
	win := testWindow(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	b.Emit(bus.Connected{SelfSession: 1, ChannelListeners: listeners, Channels: []bus.ChannelInfo{{ID: 5, Name: "Lobby"}}})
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
		if d := e.accessGroup.Description(); d != "Those who do not know the password cannot enter the channel. Its sub-channels stay within reach. If they are moved into it anyway, they can speak and write there. Leave it empty for a channel without a password." {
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

// visibleRules are the titles of the channel's own rules on the
// Permissions page, in their order.
func visibleRules(e *channelEditor) (titles []string) {
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if x, ok := c.(*adw.ExpanderRow); ok {
				titles = append(titles, x.Title())
				continue
			}
			walk(c)
		}
	}
	walk(e.permsBox)
	return titles
}

// Rules that close a channel, or a token rule, without making up a
// password are listed on the Permissions page and can be deleted there,
// while the password field is empty. A password's rules stand in their
// place, named after whom they are for.
func TestGTKRulesWithoutAPasswordAreListed(t *testing.T) {
	needGTK(t)
	p, q := pair("pw", permPassword), pair("zwei", permPassword)
	const without, with = "Everyone without the password", "With the password"
	for _, c := range []struct {
		name  string
		rules []bus.ACLRuleInfo
		pw    string
		want  []string
	}{
		{"password", p, "pw", []string{without, with}},
		{"closed", p[:1], "", []string{"@all"}},
		{"only Enter denied", []bus.ACLRuleInfo{pair("", permEnter)[0], groupRule("admin", permEnter, 0)}, "", []string{"@all", "@admin"}},
		{"token rule before the deny", []bus.ACLRuleInfo{p[1], p[0]}, "", []string{"@#pw", "@all"}},
		{"two pairs", []bus.ACLRuleInfo{p[0], p[1], q[0], q[1]}, "zwei", []string{"@all", "@#pw", without, with}},
	} {
		e, _, _ := passwordEditor(t, c.rules, true)
		onMain(func() {
			if got := e.password.Text(); got != c.pw {
				t.Errorf("%s: password field %q, want %q", c.name, got, c.pw)
			}
			if got := visibleRules(e); !slices.Equal(got, c.want) {
				t.Errorf("%s: rules %v, want %v", c.name, got, c.want)
			}
		})
	}

	e, _, saves := passwordEditor(t, p[:1], true)
	onMain(func() {
		del := buttonWithTooltip(e.permsBox, "Delete rule")
		if del == nil {
			t.Error("no button to delete the rule")
			return
		}
		del.Emit("clicked")
		e.save()
	})
	if got := saves(); len(got) != 1 || len(got[0].Rules) != 0 {
		t.Fatalf("deleting the rule saved %+v", got)
	}
}

// After removing the last of two passwords, the notes belong to the rules
// they are shown at: the rules of the first password are on the page and
// keep their places in what is saved.
func TestGTKHintsStayAtTheirRules(t *testing.T) {
	needGTK(t)
	p, q := pair("eins", permPassword), pair("zwei", permPassword)
	listen := groupRule("in", permListen, 0)
	e, _, _ := passwordEditor(t, []bus.ACLRuleInfo{q[0], q[1], listen}, true)
	header := func() (on bool) {
		onMain(func() { img := headerWarning(e, "@in"); on = img != nil && img.Visible() })
		return on
	}
	if !header() {
		t.Error("Listen after the password: no warning")
	}
	e, _, _ = passwordEditor(t, []bus.ACLRuleInfo{listen, p[0], p[1], q[0], q[1]}, true)
	onMain(func() { e.password.SetText("") })
	onMain(func() {
		if got := ruleNamed(e, "@in").Subtitle(); got != "Allows Listen\nBefore the password: Listen only with the password" {
			t.Errorf("the first password still closes the channel, the rule before it says %q", got)
		}
	})
	if header() {
		t.Error("a rule before the password shows a warning")
	}
	e, _, _ = passwordEditor(t, []bus.ACLRuleInfo{q[0], q[1], listen}, true)
	onMain(func() { e.password.SetText("") })
	if header() {
		t.Error("without the password: warning still shown")
	}
}

// A new rule goes before the password's rules, so that it cannot open the
// channel to those without it; without a password it goes to the end.
func TestGTKNewRuleGoesBeforeThePassword(t *testing.T) {
	needGTK(t)
	p := pair("pw", permPassword)
	foreign := groupRule("all", 0, permPassword|int(gumble.PermissionMakeChannel))
	added := bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, GroupName: "in"}
	for _, c := range []struct {
		name  string
		rules []bus.ACLRuleInfo
		at    int
	}{
		{"password", []bus.ACLRuleInfo{ownRule, p[0], p[1], denyMove}, 1},
		{"password, the deny has a form of its own", []bus.ACLRuleInfo{ownRule, foreign, p[1]}, 1},
		{"closed without a password", []bus.ACLRuleInfo{p[0], ownRule}, 2},
	} {
		e, _, _ := passwordEditor(t, c.rules, true)
		onMain(func() {
			e.perms.addRule(added)
			if got, want := e.work.ownRules, slices.Insert(slices.Clone(c.rules), c.at, added); !slices.Equal(got, want) {
				t.Errorf("%s: rules %+v", c.name, got)
			}
		})
	}
}

// Moving a rule down takes it past the password's rules, which are not
// listed, in one step.
func TestGTKRulesMovePastThePassword(t *testing.T) {
	needGTK(t)
	p := pair("pw", permPassword)
	e, _, _ := passwordEditor(t, []bus.ACLRuleInfo{ownRule, p[0], p[1], denyMove}, true)
	onMain(func() {
		down := buttonWithTooltip(ruleNamed(e, "@auth"), "Move Down")
		if down == nil {
			t.Error("no button to move the rule")
			return
		}
		down.Emit("clicked")
		if got, want := e.work.ownRules, []bus.ACLRuleInfo{denyMove, p[0], p[1], ownRule}; !slices.Equal(got, want) {
			t.Errorf("rules %+v", got)
		}
	})
}
