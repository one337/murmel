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
	allowListn = bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "all", Granted: permListen}
)

func TestEveryPasswordFormIsRecognized(t *testing.T) {
	for name, perms := range passwordForms {
		p := pair("geheim", perms)
		for _, rules := range [][]bus.ACLRuleInfo{
			p,
			{ownRule, p[0], allowListn, p[1], denySubs}, // other rules before, between and after
			{p[1], ownRule, p[0]},                       // the halves the other way round
		} {
			if pw := channelPassword(rules); pw != "geheim" {
				t.Errorf("%s %+v: password %q", name, rules, pw)
			}
			if !isPasswordDeny(p[0]) || !isPasswordRule(p[1]) || !hiddenRule(p[0]) || !hiddenRule(p[1]) {
				t.Errorf("%s: the halves are not recognized as the password", name)
			}
		}
	}
}

// Rules that only look like a password half are none.
func TestRulesLikeAPasswordAreNone(t *testing.T) {
	enter := pair("x", permEnter)
	for name, r := range map[string]bus.ACLRuleInfo{
		"deny also for sub-channels":  denySubs,
		"token rule for sub-channels": {AppliesCurrent: true, AppliesChildren: true, GroupName: "#x", Granted: permEnter},
		"token rule also denies":      {AppliesCurrent: true, GroupName: "#x", Granted: permEnter, Denied: permListen},
		"token rule, other rights":    {AppliesCurrent: true, GroupName: "#x", Granted: permEnter | int(gumble.PermissionMuteDeafen)},
		"deny, other rights":          {AppliesCurrent: true, GroupName: "all", Denied: permEnter | int(gumble.PermissionMuteDeafen)},
		"inherited token rule":        {Inherited: true, AppliesCurrent: true, GroupName: "#x", Granted: permEnter},
		"token rule, not here":        {AppliesChildren: true, GroupName: "#x", Granted: permEnter},
		"bare #":                      {AppliesCurrent: true, GroupName: "#", Granted: permEnter},
		"deny for another group":      {AppliesCurrent: true, GroupName: "in", Denied: permEnter},
	} {
		if isPasswordRule(r) || isPasswordDeny(r) {
			t.Errorf("%s: read as a password half", name)
		}
	}
	if pw := channelPassword([]bus.ACLRuleInfo{enter[0]}); pw != "" {
		t.Errorf("a deny without token rule is a password: %q", pw)
	}
}

// Setting a password appends the pair in the official form after the
// channel's rules; inherited rules are not written back.
func TestNewPasswordIsWrittenInTheOfficialForm(t *testing.T) {
	inherited := bus.ACLRuleInfo{Inherited: true, AppliesCurrent: true, GroupName: "admin", Granted: 1}
	got := withPassword([]bus.ACLRuleInfo{inherited, ownRule, denySubs}, "geheim")
	if want := append([]bus.ACLRuleInfo{ownRule, denySubs}, pair("geheim", permPassword)...); !slices.Equal(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// Changing the password of any form writes the official form where the
// pair stands; the rules around it stay.
func TestChangedPasswordReplacesThePairInPlace(t *testing.T) {
	for name, perms := range passwordForms {
		p := pair("alt", perms)
		n := pair("neu", permPassword)
		got := withPassword([]bus.ACLRuleInfo{ownRule, p[0], allowListn, p[1], denySubs}, "neu")
		if want := []bus.ACLRuleInfo{ownRule, n[0], allowListn, n[1], denySubs}; !slices.Equal(got, want) {
			t.Errorf("%s: got %+v\nwant %+v", name, got, want)
		}
		// The same password again (the Protect button) rewrites the form too.
		if got := withPassword(p, "alt"); !slices.Equal(got, pair("alt", permPassword)) {
			t.Errorf("%s: same password gave %+v", name, got)
		}
	}
}

// A pair missing its "@all deny" gets it before the token rule.
func TestChangedPasswordAddsAMissingDeny(t *testing.T) {
	p := pair("alt", permEnter)
	n := pair("neu", permPassword)
	got := withPassword([]bus.ACLRuleInfo{ownRule, p[1]}, "neu")
	if want := []bus.ACLRuleInfo{ownRule, n[0], n[1]}; !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}

// Removing the password removes every password rule of every form, also a
// second pair, so the channel is open; other rules stay.
func TestRemovedPasswordOpensTheChannel(t *testing.T) {
	for name, perms := range passwordForms {
		p := pair("alt", perms)
		second := pair("zwei", permEnter)
		got := withPassword([]bus.ACLRuleInfo{ownRule, p[0], allowListn, p[1], denySubs, second[0], second[1]}, "")
		if want := []bus.ACLRuleInfo{ownRule, allowListn, denySubs}; !slices.Equal(got, want) {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

// With two pairs, the first is the password shown and changed; the second
// stays as it is.
func TestSecondPairStays(t *testing.T) {
	first, second := pair("eins", permPassword), pair("zwei", permEnter)
	rules := []bus.ACLRuleInfo{first[0], first[1], second[0], second[1]}
	if pw := channelPassword(rules); pw != "eins" {
		t.Fatalf("password %q", pw)
	}
	n := pair("neu", permPassword)
	if got := withPassword(rules, "neu"); !slices.Equal(got, []bus.ACLRuleInfo{n[0], n[1], second[0], second[1]}) {
		t.Fatalf("got %+v", got)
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
	if listenUnprotected(nil) {
		t.Error("no password: unprotected")
	}
}
