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

// pair is the password pair a channel's rules contain, as written by
// Murmel before (Enter only) or since it also protects listening in.
func pair(pw string, perms int) []bus.ACLRuleInfo {
	return []bus.ACLRuleInfo{
		{AppliesCurrent: true, GroupName: "all", Denied: perms},
		{AppliesCurrent: true, GroupName: "#" + pw, Granted: perms},
	}
}

// A password set on a server that knows listening in denies @all Enter
// and Listen and grants both to the password; on an older server Enter
// only. Both forms are a password; changing it keeps the form the server
// allows, clearing it removes either form, and other rules stay as they
// are.
func TestPasswordProtectsListening(t *testing.T) {
	own := bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, GroupName: "auth", Granted: permEnter}
	both := permEnter | permListen
	if got := withPassword([]bus.ACLRuleInfo{own}, "geheim", true); !slices.Equal(got, append([]bus.ACLRuleInfo{own}, pair("geheim", both)...)) {
		t.Errorf("set: %+v", got)
	}
	if got := withPassword([]bus.ACLRuleInfo{own}, "geheim", false); !slices.Equal(got, append([]bus.ACLRuleInfo{own}, pair("geheim", permEnter)...)) {
		t.Errorf("set on an older server: %+v", got)
	}
	for _, perms := range []int{permEnter, both} {
		rules := append([]bus.ACLRuleInfo{own}, pair("alt", perms)...)
		if pw := channelPassword(rules); pw != "alt" {
			t.Errorf("%#x: password %q", perms, pw)
		}
		if !hiddenRule(rules[1]) || !hiddenRule(rules[2]) {
			t.Errorf("%#x: the pair shows as a rule", perms)
		}
		if got := withPassword(rules, "", true); !slices.Equal(got, []bus.ACLRuleInfo{own}) {
			t.Errorf("%#x: clearing left %+v", perms, got)
		}
		if got := withPassword(rules, "neu", true); !slices.Equal(got, append([]bus.ACLRuleInfo{own}, pair("neu", both)...)) {
			t.Errorf("%#x: changing gave %+v", perms, got)
		}
		if got := withPassword(rules, "alt", true); !slices.Equal(got, append([]bus.ACLRuleInfo{own}, pair("alt", both)...)) {
			t.Errorf("%#x: saving the same password gave %+v", perms, got)
		}
	}
}

// Only a password that still lets others listen in needs the new form.
func TestListenUnprotected(t *testing.T) {
	both := permEnter | permListen
	for _, c := range []struct {
		name  string
		rules []bus.ACLRuleInfo
		want  bool
	}{
		{"no password", nil, false},
		{"older password", pair("x", permEnter), true},
		{"protected", pair("x", both), false},
		{"deny without Listen", []bus.ACLRuleInfo{pair("x", permEnter)[0], pair("x", both)[1]}, true},
		{"grant without Listen", []bus.ACLRuleInfo{pair("x", both)[0], pair("x", permEnter)[1]}, true},
	} {
		if got := listenUnprotected(c.rules); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// A deny for @all that also applies to sub-channels is no password, also
// with Listen; it survives clearing.
func TestClearPasswordKeepsUnrelatedListenDeny(t *testing.T) {
	deny := bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, GroupName: "all", Denied: permEnter | permListen}
	got := withPassword(withPassword([]bus.ACLRuleInfo{deny}, "x", true), "", true)
	if !slices.Equal(got, []bus.ACLRuleInfo{deny}) {
		t.Fatalf("got %+v", got)
	}
}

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
		time.Sleep(200 * time.Millisecond)
		onMain(func() {})
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(saves)
	}
}

const hintText = "Listening in is still possible without the password. Saving protects it too."

// An older password shows the hint below the password field; saving,
// with nothing else changed, writes the pair in the new form.
func TestGTKOlderPasswordHintAndSave(t *testing.T) {
	needGTK(t)
	e, _, saves := passwordEditor(t, pair("alt", permEnter), true)
	onMain(func() {
		if !e.pwHint.Visible() || e.pwHint.Label() != hintText {
			t.Errorf("hint visible %v, text %q", e.pwHint.Visible(), e.pwHint.Label())
		}
		if d := e.accessGroup.Description(); d != "Users need this password to enter or listen in on the channel. Leave it empty for an open channel." {
			t.Errorf("access description %q", d)
		}
		if !gtk.TestAccessibleHasProperty(e.password, gtk.AccessiblePropertyDescription) {
			t.Error("the password field does not describe the hint for screen readers")
		}
		e.save()
	})
	got := saves()
	if len(got) != 1 || !slices.Equal(got[0].Rules, pair("alt", permEnter|permListen)) {
		t.Fatalf("saved %+v, want the pair with Listen", got)
	}
}

// Closing without saving changes nothing.
func TestGTKOlderPasswordNotSavedChangesNothing(t *testing.T) {
	needGTK(t)
	_, d, saves := passwordEditor(t, pair("alt", permEnter), true)
	onMain(func() { d.Close() })
	if got := saves(); len(got) != 0 {
		t.Fatalf("closing wrote %+v", got)
	}
}

// No hint, and nothing written on saving, for a protected password, for
// no password, and on a server that does not know listening in (there the
// pair stays Enter only).
func TestGTKNoHintWithoutNeed(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name      string
		rules     []bus.ACLRuleInfo
		listeners bool
	}{
		{"protected", pair("x", permEnter|permListen), true},
		{"no password", []bus.ACLRuleInfo{{AppliesCurrent: true, GroupName: "all"}}, true},
		{"older server", pair("x", permEnter), false},
	} {
		e, _, saves := passwordEditor(t, c.rules, c.listeners)
		onMain(func() {
			if e.pwHint.Visible() {
				t.Errorf("%s: hint shown", c.name)
			}
			e.save()
		})
		if got := saves(); len(got) != 0 {
			t.Errorf("%s: saving unchanged wrote %+v", c.name, got)
		}
	}
}

// Setting a password writes the new form; on a server that does not
// know listening in, Enter only.
func TestGTKNewPasswordProtectsListening(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		listeners bool
		perms     int
	}{
		{true, permEnter | permListen},
		{false, permEnter},
	} {
		e, _, saves := passwordEditor(t, nil, c.listeners)
		onMain(func() {
			e.password.SetText("neu")
			e.save()
		})
		got := saves()
		if len(got) != 1 || !slices.Equal(got[0].Rules, pair("neu", c.perms)) {
			t.Errorf("listeners %v: saved %+v", c.listeners, got)
		}
	}
}
