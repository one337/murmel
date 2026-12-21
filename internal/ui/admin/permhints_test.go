package admin

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

const (
	pTraverse = int(gumble.PermissionTraverse)
	pWrite    = int(gumble.PermissionWrite)
	pSpeak    = int(gumble.PermissionSpeak)
	pWhisper  = int(gumble.PermissionWhisper)
	pText     = int(gumble.PermissionTextMessage)
)

func groupRule(group string, allow, deny int) bus.ACLRuleInfo {
	return bus.ACLRuleInfo{AppliesCurrent: true, GroupName: group, Granted: allow, Denied: deny}
}

func userRule(id uint32, allow, deny int) bus.ACLRuleInfo {
	return bus.ACLRuleInfo{AppliesCurrent: true, UserID: id, Granted: allow, Denied: deny}
}

// The permissions a rule allows that surely do nothing here, computed as
// the server does: only when a rule of this channel denies Traverse to
// all the rule is for and no later rule may allow it again (the channel
// password left out); never Speak or Whisper, never for a rule that
// allows Write or does not apply to this channel.
func TestIneffectivePermissions(t *testing.T) {
	listenAll := groupRule("all", permListen, 0)
	subsOnly := func(r bus.ACLRuleInfo) bus.ACLRuleInfo { r.AppliesCurrent = false; return r }
	childrenToo := func(r bus.ACLRuleInfo) bus.ACLRuleInfo { r.AppliesChildren = true; return r }
	cases := []struct {
		name  string
		rules []bus.ACLRuleInfo
		at    int
		want  int
	}{
		{"open channel", []bus.ACLRuleInfo{listenAll}, 0, 0},
		{"Traverse denied before", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), listenAll}, 1, permListen},
		{"Traverse denied after", []bus.ACLRuleInfo{listenAll, groupRule("all", 0, pTraverse)}, 0, permListen},
		{"denied for sub-channels only still counts", []bus.ACLRuleInfo{subsOnly(childrenToo(groupRule("all", 0, pTraverse))), listenAll}, 1, permListen},
		{"allowed again later for a group", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), listenAll, groupRule("auth", pTraverse, 0)}, 1, 0},
		{"allowed again later for a user", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), listenAll, userRule(7, pTraverse, 0)}, 1, 0},
		{"allowed before the deny", []bus.ACLRuleInfo{groupRule("all", pTraverse, 0), groupRule("all", 0, pTraverse), listenAll}, 2, permListen},
		{"rule allows Traverse itself after the deny", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), groupRule("all", pTraverse|permListen, 0)}, 1, 0},
		{"rule allows Traverse itself before the deny", []bus.ACLRuleInfo{groupRule("all", pTraverse|permListen, 0), groupRule("all", 0, pTraverse)}, 0, permListen},
		{"denied only to another group", []bus.ACLRuleInfo{groupRule("auth", 0, pTraverse), listenAll}, 1, 0},
		{"denied to the same group", []bus.ACLRuleInfo{groupRule("auth", 0, pTraverse), groupRule("auth", permListen, 0)}, 1, permListen},
		{"denied to the same user", []bus.ACLRuleInfo{userRule(7, 0, pTraverse), userRule(7, permListen, 0)}, 1, permListen},
		{"another user allowed later", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), userRule(7, permListen, 0), userRule(8, pTraverse, 0)}, 1, permListen},
		{"rule for sub-channels only", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), subsOnly(childrenToo(listenAll))}, 1, 0},
		{"rule allows Write", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), groupRule("all", permListen|pWrite, 0)}, 1, 0},
		{"Speak and Whisper never", []bus.ACLRuleInfo{groupRule("all", 0, pTraverse), groupRule("all", pSpeak|pWhisper|pText, 0)}, 1, pText},
	}
	for name, perms := range passwordForms {
		rules := append([]bus.ACLRuleInfo{listenAll}, pair("secret", perms)...)
		want := 0
		if perms&pTraverse != 0 {
			want = permListen
		}
		cases = append(cases, struct {
			name  string
			rules []bus.ACLRuleInfo
			at    int
			want  int
		}{"password " + name, rules, 0, want})
	}
	for _, c := range cases {
		if got := ineffective(c.rules, c.at); got != c.want {
			t.Errorf("%s: %#x, want %#x", c.name, got, c.want)
		}
	}
}

// The note at Traverse: allowing it in this rule lifts a Traverse that is
// surely denied now, or would be without this rule's Allow.
func TestTraverseOpens(t *testing.T) {
	deny := groupRule("all", 0, pTraverse)
	cases := []struct {
		name  string
		rules []bus.ACLRuleInfo
		at    int
		want  bool
	}{
		{"open channel", []bus.ACLRuleInfo{groupRule("all", permListen, 0)}, 0, false},
		{"denied, rule after it", []bus.ACLRuleInfo{deny, groupRule("all", permListen, 0)}, 1, true},
		{"rule's Allow lifts it", []bus.ACLRuleInfo{deny, groupRule("all", pTraverse, 0)}, 1, true},
		{"rule before the deny cannot lift it", []bus.ACLRuleInfo{groupRule("all", permListen, 0), deny}, 0, false},
		{"rule is the deny", []bus.ACLRuleInfo{deny}, 0, true},
		{"lifted by a later rule anyway", []bus.ACLRuleInfo{deny, groupRule("all", permListen, 0), groupRule("all", pTraverse, 0)}, 1, false},
		{"official password", append([]bus.ACLRuleInfo{groupRule("auth", permListen, 0)}, pair("pw", permPassword)...), 0, false},
		{"official password, rule after it", append(pair("pw", permPassword), groupRule("all", permListen, 0)), 2, true},
	}
	for _, c := range cases {
		if got := traverseOpens(c.rules, c.at); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// noteOf returns the note shown below a permission row ("" if none),
// whether it is a warning, whether the warning icon shows, and whether
// screen readers get a description of the row (its own property, no
// described-by relation that would override it).
func noteOf(row gtk.Widgetter) (note string, warn, icon, desc bool) {
	r := row.(*adw.PreferencesRow)
	texts := gtk.BaseWidget(gtk.BaseWidget(r.Child()).FirstChild())
	if l, ok := texts.LastChild().(*gtk.Label); ok && l.Visible() {
		note, warn = l.Text(), l.HasCSSClass("warning")
	}
	titleLine := gtk.BaseWidget(texts.FirstChild())
	if img, ok := titleLine.FirstChild().(*gtk.Image); ok {
		icon = img.Visible()
	}
	desc = gtk.TestAccessibleHasProperty(r, gtk.AccessiblePropertyDescription) &&
		!gtk.TestAccessibleHasRelation(r, gtk.AccessibleRelationDescribedBy)
	return note, warn, icon, desc
}

// ruleNamed is the first of the channel's own rules listed with this title.
func ruleNamed(e *channelEditor, title string) *adw.ExpanderRow {
	var found *adw.ExpanderRow
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil && found == nil; c = gtk.BaseWidget(c).NextSibling() {
			if x, ok := c.(*adw.ExpanderRow); ok {
				if x.Title() == title {
					found = x
				}
				continue
			}
			walk(c)
		}
	}
	walk(e.permsBox)
	return found
}

// headerWarning is the warning icon in the header of the rule with this
// title.
func headerWarning(e *channelEditor, title string) *gtk.Image {
	exp := ruleNamed(e, title)
	if exp == nil {
		return nil
	}
	var found *gtk.Image
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil && found == nil; c = gtk.BaseWidget(c).NextSibling() {
			if img, ok := c.(*gtk.Image); ok && img.HasCSSClass("warning") && img.TooltipText() != "" {
				found = img
				return
			}
			walk(c)
		}
	}
	walk(exp)
	return found
}

// In a channel with the official password form, a rule allowing Listen
// to @all gets the warning at Listen (also read by screen readers) and
// the icon in its header, Traverse says what allowing it opens without
// the password. Removing the password on the General page takes both
// away, a new password brings them back; the older form without Traverse
// never shows them.
func TestGTKPermissionHintsFollowThePassword(t *testing.T) {
	needGTK(t)
	listen := groupRule("all", permListen, 0)
	e, _, _ := passwordEditor(t, append(pair("secret", permPassword), listen), true)
	type shown struct {
		note             string
		warn, icon, desc bool
		header           bool
		traverse         string
		traverseDesc     bool
		headerLabel      bool
	}
	look := func() shown {
		var s shown
		onMain(func() {
			s.note, s.warn, s.icon, s.desc = noteOf(rowTitled(e.permsBox, "Listen"))
			s.traverse, _, _, s.traverseDesc = noteOf(rowTitled(e.permsBox, "Traverse"))
			if img := headerWarning(e, "@all"); img != nil {
				s.header = img.Visible()
				s.headerLabel = gtk.TestAccessibleHasProperty(img, gtk.AccessiblePropertyLabel) &&
					img.TooltipText() == "Some allowed permissions have no effect here"
			}
		})
		return s
	}
	nonePW := "No effect here without the password: without Traverse, the server grants no permissions in this channel"
	got := look()
	want := shown{nonePW, true, true, true, true, "Allowing it also opens the way into the sub-channels without the password", true, true}
	if got != want {
		t.Fatalf("with the password:\n got %+v\nwant %+v", got, want)
	}

	onMain(func() { e.password.SetText("") })
	got = look()
	// Listen keeps its subtitle as description; Traverse has none left.
	if got.note != "" || got.icon || got.header || got.traverse != "" || !got.desc || got.traverseDesc || !got.headerLabel {
		t.Errorf("without the password: %+v", got)
	}

	onMain(func() { e.password.SetText("new") })
	if got = look(); got != want {
		t.Errorf("with a new password:\n got %+v\nwant %+v", got, want)
	}

	old, _, _ := passwordEditor(t, append(pair("secret", permEnter|permListen), listen), true)
	onMain(func() {
		if note, _, icon, _ := noteOf(rowTitled(old.permsBox, "Listen")); note != "" || icon {
			t.Errorf("older password form: note %q, icon %v", note, icon)
		}
		if img := headerWarning(old, "@all"); img == nil || img.Visible() {
			t.Error("older password form: header warning shown or missing")
		}
	})
}

// In a channel without a password whose rule denies Traverse, a later
// rule's allowed permission is marked; allowing Traverse in that rule
// with its toggle takes the warning away, while Traverse keeps saying
// what it opens. Inherit brings the warning back.
func TestGTKPermissionHintsFollowTheToggles(t *testing.T) {
	needGTK(t)
	rules := []bus.ACLRuleInfo{
		groupRule("all", 0, pTraverse),
		groupRule("all", permListen|pSpeak, 0),
	}
	e, _, _ := passwordEditor(t, rules, true)
	onMain(func() {
		// The first rule (the deny) is shown first; work on the second.
		var exps []*adw.ExpanderRow
		var walk func(w gtk.Widgetter)
		walk = func(w gtk.Widgetter) {
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				if x, ok := c.(*adw.ExpanderRow); ok {
					exps = append(exps, x)
					continue
				}
				walk(c)
			}
		}
		walk(e.permsBox)
		if len(exps) != 2 {
			t.Fatalf("%d rules shown", len(exps))
		}
		second := exps[1]
		none := "No effect here: without Traverse, the server grants no permissions in this channel"
		opens := "Allowing it also opens the way into the sub-channels"
		check := func(name, wantListen, wantTraverse string) {
			t.Helper()
			ln, lw, li, _ := noteOf(rowTitled(second, "Listen"))
			sn, _, si, _ := noteOf(rowTitled(second, "Speak"))
			tn, tw, _, _ := noteOf(rowTitled(second, "Traverse"))
			if ln != wantListen || lw != (wantListen != "") || li != (wantListen != "") {
				t.Errorf("%s: Listen note %q warn %v icon %v", name, ln, lw, li)
			}
			if sn != "" || si {
				t.Errorf("%s: Speak marked (%q)", name, sn)
			}
			if tn != wantTraverse || tw {
				t.Errorf("%s: Traverse note %q warn %v", name, tn, tw)
			}
		}
		check("start", none, opens)
		_, toggles := switchState(rowTitled(second, "Traverse"))
		toggles[permAllow].SetActive(true)
		check("Traverse allowed", "", opens)
		if !slices.Equal([]int{e.work.ownRules[1].Granted & pTraverse}, []int{pTraverse}) {
			t.Error("the toggle did not allow Traverse in the rule")
		}
		toggles[permInherit].SetActive(true)
		check("Traverse back to Inherit", none, opens)
	})
}
