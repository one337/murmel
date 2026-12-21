package admin

import (
	"slices"
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// pair is a password pair as a client writes it: @all denied perms, the
// password granted them, both for the channel only.
func pair(pw string, perms int) []bus.ACLRuleInfo {
	return []bus.ACLRuleInfo{
		{AppliesCurrent: true, GroupName: "all", Denied: perms},
		{AppliesCurrent: true, GroupName: "#" + pw, Granted: perms},
	}
}

// The forms clients write: the official client's (ACLEditor.cpp of Mumble
// 1.6, with Traverse; older versions without), Murmel's oldest (Enter) and
// the one before the official form (Enter and Listen), and the official
// form with Listen added (written by Murmel test builds).
var passwordForms = map[string]int{
	"official":           permPassword,
	"official, no Trav.": permPassword &^ int(gumble.PermissionTraverse),
	"official + Listen":  permPassword | permListen,
	"Enter":              permEnter,
	"Enter + Listen":     permEnter | permListen,
}

// Rules that are no password: they stay where they are in every case.
var (
	ownRule    = bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, GroupName: "auth", Granted: permEnter}
	denySubs   = bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, GroupName: "all", Denied: permEnter}
	denyMove   = bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, GroupName: "all", Denied: int(gumble.PermissionMove)}
	allowListn = bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "all", Granted: permListen}
)

func TestEveryPasswordFormIsRecognized(t *testing.T) {
	for name, perms := range passwordForms {
		p := pair("geheim", perms)
		subs := pair("geheim", perms)
		subs[0].AppliesChildren, subs[1].AppliesChildren = true, true
		for _, c := range []struct {
			rules       []bus.ACLRuleInfo
			deny, token int
		}{
			{p, 0, 1},
			{subs, 0, 1}, // for the sub-channels too
			{[]bus.ACLRuleInfo{ownRule, p[0], allowListn, p[1], denyMove}, 1, 3}, // other rules before, between and after
		} {
			if pw := channelPassword(c.rules); pw != "geheim" {
				t.Errorf("%s %+v: password %q", name, c.rules, pw)
			}
			if got := findPassword(c.rules); got != (passwordRules{deny: c.deny, token: c.token, closing: c.deny}) {
				t.Errorf("%s %+v: found %+v", name, c.rules, got)
			}
		}
	}
}

// A password is only what works as one: a token rule after a rule that
// closes the channel, with none after it. Of several, the last counts.
// Everything else is no password, and none of its rules belongs to one.
func TestPasswordIsWhatWorksAsOne(t *testing.T) {
	p, q := pair("pw", permPassword), pair("zwei", permPassword)
	none := passwordRules{-1, -1, -1}
	foreign := groupRule("all", 0, permPassword|int(gumble.PermissionMakeChannel))
	admin := groupRule("admin", permEnter, 0)
	for name, c := range map[string]struct {
		rules []bus.ACLRuleInfo
		pw    string
		want  passwordRules
	}{
		"no rules":                        {nil, "", none},
		"closed without a password":       {[]bus.ACLRuleInfo{p[0]}, "", none},
		"only Enter denied":               {pair("", permEnter)[:1], "", none},
		"closed, a group may enter":       {[]bus.ACLRuleInfo{pair("", permEnter|permListen)[0], admin}, "", none},
		"token rule without a closed one": {[]bus.ACLRuleInfo{p[1]}, "", none},
		"token rule before the deny":      {[]bus.ACLRuleInfo{p[1], p[0]}, "", none},
		"closed again after the password": {[]bus.ACLRuleInfo{p[0], p[1], foreign}, "", none},
		"token rule of another form":      {[]bus.ACLRuleInfo{p[0], groupRule("#pw", permEnter|pTraverse, 0)}, "", none},
		"the deny also denies more":       {[]bus.ACLRuleInfo{foreign, p[1]}, "pw", passwordRules{deny: -1, token: 1, closing: 0}},
		"two token rules":                 {[]bus.ACLRuleInfo{p[0], p[1], q[1]}, "zwei", passwordRules{deny: 0, token: 2, closing: 0}},
		"two pairs":                       {[]bus.ACLRuleInfo{p[0], p[1], q[0], q[1]}, "zwei", passwordRules{deny: 2, token: 3, closing: 2}},
	} {
		if pw := channelPassword(c.rules); pw != c.pw {
			t.Errorf("%s: password %q, want %q", name, pw, c.pw)
		}
		if got := findPassword(c.rules); got != c.want {
			t.Errorf("%s: found %+v, want %+v", name, got, c.want)
		}
	}
}

// Rules that only look like a password half are none.
func TestRulesLikeAPasswordAreNone(t *testing.T) {
	for name, r := range map[string]bus.ACLRuleInfo{
		"token rule also denies":   {AppliesCurrent: true, GroupName: "#x", Granted: permEnter, Denied: permListen},
		"token rule, other rights": {AppliesCurrent: true, GroupName: "#x", Granted: permEnter | int(gumble.PermissionMuteDeafen)},
		"deny, other rights":       {AppliesCurrent: true, GroupName: "all", Denied: permEnter | int(gumble.PermissionMuteDeafen)},
		"inherited token rule":     {Inherited: true, AppliesCurrent: true, GroupName: "#x", Granted: permEnter},
		"token rule, not here":     {AppliesChildren: true, GroupName: "#x", Granted: permEnter},
		"bare #":                   {AppliesCurrent: true, GroupName: "#", Granted: permEnter},
		"deny for another group":   {AppliesCurrent: true, GroupName: "in", Denied: permEnter},
	} {
		if isPasswordToken(r) || isPasswordDeny(r) {
			t.Errorf("%s: read as a password half", name)
		}
	}
}

// Setting a password appends the pair in the official form after the
// channel's rules; inherited rules are not written back.
func TestNewPasswordIsWrittenInTheOfficialForm(t *testing.T) {
	inherited := bus.ACLRuleInfo{Inherited: true, AppliesCurrent: true, GroupName: "admin", Granted: 1}
	got, at := withPassword([]bus.ACLRuleInfo{inherited, ownRule, denySubs}, "geheim", false)
	if !slices.Equal(at, []int{-1, 0, 1}) {
		t.Errorf("places %v", at)
	}
	if want := append([]bus.ACLRuleInfo{ownRule, denySubs}, pair("geheim", permPassword)...); !slices.Equal(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A new password in a channel that is closed without one, or whose token
// rule does not work, leaves the rules there as they are.
func TestNewPasswordLeavesOtherRulesAlone(t *testing.T) {
	p, n := pair("alt", permPassword), pair("neu", permPassword)
	for name, rules := range map[string][]bus.ACLRuleInfo{
		"closed":                {p[0]},
		"only Enter denied":     {pair("", permEnter)[0], groupRule("admin", permEnter, 0)},
		"token rule alone":      {ownRule, p[1]},
		"token before the deny": {p[1], p[0]},
	} {
		got, _ := withPassword(rules, "neu", false)
		if want := append(slices.Clone(rules), n...); !slices.Equal(got, want) {
			t.Errorf("%s: got %+v\nwant %+v", name, got, want)
		}
		if pw := channelPassword(got); pw != "neu" {
			t.Errorf("%s: then the password is %q", name, pw)
		}
		if got, _ := withPassword(rules, "", false); !slices.Equal(got, rules) {
			t.Errorf("%s: removing no password gave %+v", name, got)
		}
	}
}

// Changing the password of any form only changes the token rule's name;
// the form and the rules around it stay. Asked for the official form (the
// Protect button), the pair gets it where it stands.
func TestChangedPasswordKeepsItsForm(t *testing.T) {
	for name, perms := range passwordForms {
		p, n, o := pair("alt", perms), pair("neu", perms), pair("alt", permPassword)
		for _, r := range [][]bus.ACLRuleInfo{p, n} {
			r[0].AppliesChildren, r[1].AppliesChildren = name == "Enter", name == "Enter"
		}
		o[0].AppliesChildren, o[1].AppliesChildren = p[0].AppliesChildren, p[1].AppliesChildren
		rules := []bus.ACLRuleInfo{ownRule, p[0], allowListn, p[1], denyMove}
		got, at := withPassword(rules, "neu", false)
		if want := []bus.ACLRuleInfo{ownRule, n[0], allowListn, n[1], denyMove}; !slices.Equal(got, want) || !slices.Equal(at, []int{0, 1, 2, 3, 4}) {
			t.Errorf("%s: got %+v %v\nwant %+v", name, got, at, want)
		}
		got, _ = withPassword(rules, "alt", true)
		if want := []bus.ACLRuleInfo{ownRule, o[0], allowListn, o[1], denyMove}; !slices.Equal(got, want) {
			t.Errorf("%s: official form: got %+v\nwant %+v", name, got, want)
		}
	}
}

// Removing the password removes its two rules, of any form, and nothing
// else.
func TestRemovedPasswordRemovesItsRules(t *testing.T) {
	for name, perms := range passwordForms {
		p := pair("alt", perms)
		got, at := withPassword([]bus.ACLRuleInfo{ownRule, p[0], allowListn, p[1], denyMove}, "", false)
		if want := []bus.ACLRuleInfo{ownRule, allowListn, denyMove}; !slices.Equal(got, want) || !slices.Equal(at, []int{0, -1, 1, -1, 2}) {
			t.Errorf("%s: got %+v %v", name, got, at)
		}
	}
}

// With several passwords the last one is changed and removed, the others
// stay; a rule that closes the channel in a form of its own stays too.
func TestOtherPasswordsAndForeignRulesStay(t *testing.T) {
	first, second := pair("eins", permEnter), pair("zwei", permPassword)
	rules := append(slices.Clone(first), second...)
	if got, _ := withPassword(rules, "neu", false); !slices.Equal(got, append(slices.Clone(first), pair("neu", permPassword)...)) {
		t.Errorf("changed: %+v", got)
	}
	if got, _ := withPassword(rules, "", false); !slices.Equal(got, first) {
		t.Errorf("removed: %+v", got)
	}
	foreign := groupRule("all", 0, permPassword|int(gumble.PermissionMakeChannel))
	if got, _ := withPassword([]bus.ACLRuleInfo{foreign, second[1]}, "", true); !slices.Equal(got, []bus.ACLRuleInfo{foreign}) {
		t.Errorf("foreign deny: %+v", got)
	}
}

// Only a password whose "@all deny" denies neither Listen nor Traverse
// lets others listen in.
func TestListenUnprotected(t *testing.T) {
	for name, want := range map[string]bool{
		"official":           false,
		"official, no Trav.": true,
		"official + Listen":  false,
		"Enter":              true,
		"Enter + Listen":     false,
	} {
		if got := listenUnprotected(pair("x", passwordForms[name])); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	p := pair("x", permEnter)
	for name, rules := range map[string][]bus.ACLRuleInfo{
		"no password":                    nil,
		"closed without one":             p[:1],
		"another rule denies it":         {groupRule("all", 0, permListen), p[0], p[1]},
		"the deny has a form of its own": {groupRule("all", 0, permEnter|int(gumble.PermissionMove)), p[1]},
	} {
		if listenUnprotected(rules) {
			t.Errorf("%s: unprotected", name)
		}
	}
}
