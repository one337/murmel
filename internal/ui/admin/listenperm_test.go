package admin

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

func permBits(ps []aclPerm) []int {
	var out []int
	for _, p := range ps {
		out = append(out, p.bit)
	}
	return out
}

// Listen follows Text Message; Reset User Content follows Register Self
// and only on the root; both only on servers that know them.
func TestEditorPerms(t *testing.T) {
	listen, reset := int(gumble.PermissionListen), int(gumble.PermissionResetUserContent)
	text, regSelf := int(gumble.PermissionTextMessage), int(gumble.PermissionRegisterSelf)
	for _, c := range []struct {
		name             string
		root, listeners  bool
		hasListen, reset bool
	}{
		{"channel", false, true, true, false},
		{"root", true, true, true, true},
		{"channel, old server", false, false, false, false},
		{"root, old server", true, false, false, false},
	} {
		bits := permBits(editorPerms(c.root, c.listeners))
		i := slices.Index(bits, listen)
		if (i >= 0) != c.hasListen || i >= 0 && bits[i-1] != text {
			t.Errorf("%s: Listen at %d in %#x", c.name, i, bits)
		}
		j := slices.Index(bits, reset)
		if (j >= 0) != c.reset || j >= 0 && bits[j-1] != regSelf {
			t.Errorf("%s: Reset User Content at %d in %#x", c.name, j, bits)
		}
		if !c.root && slices.Contains(bits, int(gumble.PermissionKick)) {
			t.Errorf("%s: root permissions on a channel", c.name)
		}
	}
}

// Allowing or denying Enter does the same to Listen; Inherit leaves it;
// other permissions take nothing along.
func TestCoupledListen(t *testing.T) {
	enter := int(gumble.PermissionEnter)
	for _, c := range []struct {
		bit  int
		st   permState
		want permState
		ok   bool
	}{
		{enter, permAllow, permAllow, true},
		{enter, permDeny, permDeny, true},
		{enter, permInherit, permInherit, false},
		{int(gumble.PermissionSpeak), permDeny, permInherit, false},
		{int(gumble.PermissionListen), permDeny, permInherit, false},
	} {
		if got, ok := coupledListen(c.bit, c.st); got != c.want || ok != c.ok {
			t.Errorf("%#x %d: %d %v, want %d %v", c.bit, c.st, got, ok, c.want, c.ok)
		}
	}
}

// permRow finds the row titled title below w (a permission row or an
// action row) and its subtitle.
func permRow(w gtk.Widgetter, title string) (gtk.Widgetter, string) {
	switch r := w.(type) {
	case *adw.ActionRow:
		if r.Title() == title {
			return r, r.Subtitle()
		}
	case *adw.PreferencesRow:
		if r.Title() == title {
			// The subtitle is the first label below the title line;
			// the note follows it.
			var sub string
			texts := gtk.BaseWidget(r.Child()).FirstChild()
			if l, ok := gtk.BaseWidget(gtk.BaseWidget(texts).FirstChild()).NextSibling().(*gtk.Label); ok && l.Visible() {
				sub = l.Text()
			}
			return r, sub
		}
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r, sub := permRow(c, title); r != nil {
			return r, sub
		}
	}
	return nil, ""
}

// rowTitled is permRow without the subtitle.
func rowTitled(w gtk.Widgetter, title string) gtk.Widgetter {
	r, _ := permRow(w, title)
	return r
}

// switchState is which of a permission row's Inherit/Allow/Deny toggles
// is pressed, and the toggles themselves.
func switchState(row gtk.Widgetter) (permState, []*gtk.ToggleButton) {
	var toggles []*gtk.ToggleButton
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if b, ok := w.(*gtk.ToggleButton); ok {
			toggles = append(toggles, b)
			return
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(row)
	for i, b := range toggles {
		if b.Active() {
			return permState(i), toggles
		}
	}
	return permState(99), toggles
}

// permsEditor opens the editor of channel id with one rule for @all, on a
// server that knows listening in or not.
func permsEditor(t *testing.T, id uint32, listeners bool) *channelEditor {
	t.Helper()
	win := testWindow(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	b.Emit(bus.Connected{SelfSession: 1, ChannelListeners: listeners, Channels: []bus.ChannelInfo{{ID: id, Name: "Lobby"}}})
	for deadline := time.Now().Add(2 * time.Second); b.State().Connection != bus.StateConnected; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
	}
	var e *channelEditor
	onMain(func() {
		var d *adw.Dialog
		e, d = newChannelEditor(b, bus.ChannelInfo{ID: id, Name: "Lobby"}, PagePermissions)
		e.acl = &bus.ACLFetched{ChannelID: id, Rules: []bus.ACLRuleInfo{{AppliesCurrent: true, GroupName: "all"}}}
		e.aclLoaded()
		d.Present(win)
		t.Cleanup(func() { onMain(func() { d.ForceClose() }) })
	})
	return e
}

// The editor lists Listen with its subtitle (also its description for
// screen readers) and, on the root, Reset User Content; on a server before
// 1.4 neither.
func TestGTKEditorListsListenAndReset(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name             string
		id               uint32
		listeners        bool
		hasListen, reset bool
	}{
		{"channel", 5, true, true, false},
		{"root", 0, true, true, true},
		{"old server", 0, false, false, false},
	} {
		e := permsEditor(t, c.id, c.listeners)
		onMain(func() {
			l, sub := permRow(e.permsBox, "Listen")
			if (l != nil) != c.hasListen {
				t.Errorf("%s: Listen row %v", c.name, l != nil)
			}
			if l != nil && sub != "Follows Enter when you allow or deny it; can be changed afterwards" {
				t.Errorf("%s: Listen subtitle %q", c.name, sub)
			}
			if l != nil && !gtk.TestAccessibleHasProperty(l.(*adw.PreferencesRow), gtk.AccessiblePropertyDescription) {
				t.Errorf("%s: the Listen row's subtitle is not its description for screen readers", c.name)
			}
			if r := rowTitled(e.permsBox, "Reset User Content"); (r != nil) != c.reset {
				t.Errorf("%s: Reset User Content row %v", c.name, r != nil)
			}
		})
	}
}

// Allowing or denying Enter visibly switches Listen along, in the rule
// too; Inherit for Enter leaves Listen; Listen stays changeable on its own.
func TestGTKEnterSwitchesListenAlong(t *testing.T) {
	needGTK(t)
	e := permsEditor(t, 5, true)
	enter, listen := int(gumble.PermissionEnter), int(gumble.PermissionListen)
	check := func(name string, wantEnter, wantListen permState) {
		onMain(func() {
			es, _ := switchState(rowTitled(e.permsBox, "Enter"))
			ls, _ := switchState(rowTitled(e.permsBox, "Listen"))
			r := e.work.ownRules[0]
			if es != wantEnter || ls != wantListen || ruleState(r, enter) != wantEnter || ruleState(r, listen) != wantListen {
				t.Errorf("%s: shown Enter %d Listen %d, rule Enter %d Listen %d; want %d %d", name, es, ls,
					ruleState(r, enter), ruleState(r, listen), wantEnter, wantListen)
			}
		})
	}
	press := func(row string, st permState) {
		onMain(func() {
			_, toggles := switchState(rowTitled(e.permsBox, row))
			toggles[st].SetActive(true)
		})
	}
	check("start", permInherit, permInherit)
	press("Enter", permDeny)
	check("Enter denied", permDeny, permDeny)
	press("Listen", permAllow)
	check("Listen allowed by hand", permDeny, permAllow)
	press("Enter", permInherit)
	check("Enter back to Inherit", permInherit, permAllow)
	press("Enter", permAllow)
	check("Enter allowed", permAllow, permAllow)
	press("Speak", permDeny)
	check("Speak denied", permAllow, permAllow)
	if !e.work.dirty {
		t.Error("the change is not marked for saving")
	}
}
