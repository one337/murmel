package admin

import (
	"slices"
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// What the page says about the rules around a password, as a server
// computes the permissions: which allowed ones need the password, and which
// rules hold without it.
func TestNotesAroundAPassword(t *testing.T) {
	const enter, link = permEnter, int(gumble.PermissionLinkChannel)
	p := pair("pw", permPassword)
	older := pair("pw", permEnter)
	foreign := groupRule("all", 0, permPassword|int(gumble.PermissionMakeChannel))
	auth := groupRule("auth", pTraverse|enter|pSpeak, 0)
	subs := auth
	subs.AppliesCurrent, subs.AppliesChildren = false, true
	for _, c := range []struct {
		name  string
		rules []bus.ACLRuleInfo
		at    int
		write bool
		want  ruleNote
		need  int
	}{
		{"before", []bus.ACLRuleInfo{auth, p[0], p[1]}, 0, false, noteBefore, pTraverse | enter | pSpeak},
		{"before, for those with Write", []bus.ACLRuleInfo{groupRule("admin", enter|pSpeak, 0), p[0], p[1]}, 0, true, noteBefore, pSpeak},
		{"before, only what Write gives anyway", []bus.ACLRuleInfo{groupRule("admin", enter|link, 0), p[0], p[1]}, 0, true, noteNone, 0},
		{"before, something the password leaves", []bus.ACLRuleInfo{groupRule("auth", enter|pSpeak, 0), older[0], older[1]}, 0, false, noteBefore, enter},
		{"before, nothing the password takes", []bus.ACLRuleInfo{groupRule("auth", pSpeak, 0), older[0], older[1]}, 0, false, noteNone, 0},
		{"before, what the password does not give back", []bus.ACLRuleInfo{groupRule("auth", enter|permListen, 0), groupRule("all", 0, permPassword|permListen), p[1]}, 0, false, noteBefore, enter},
		{"before a rule of another form", []bus.ACLRuleInfo{auth, foreign, p[1]}, 0, false, noteBefore, pTraverse | enter | pSpeak},
		{"before, allowed again later", []bus.ACLRuleInfo{groupRule("auth", enter, 0), p[0], p[1], auth}, 0, false, noteNone, 0},
		{"after", []bus.ACLRuleInfo{p[0], p[1], auth}, 2, false, noteAfter, 0},
		{"between", []bus.ACLRuleInfo{p[0], auth, p[1]}, 1, false, noteBetween, 0},
		{"after, without Traverse", []bus.ACLRuleInfo{p[0], p[1], groupRule("auth", enter|pSpeak, 0)}, 2, false, noteNone, 0},
		{"after, without Traverse but with Write", []bus.ACLRuleInfo{p[0], p[1], groupRule("admin", pSpeak, 0)}, 2, true, noteAfter, 0},
		{"after a password without Traverse", []bus.ACLRuleInfo{older[0], older[1], groupRule("auth", enter, 0)}, 2, false, noteAfter, 0},
		{"a rule that denies", []bus.ACLRuleInfo{groupRule("auth", 0, enter), p[0], p[1]}, 0, false, noteNone, 0},
		{"for the sub-channels only", []bus.ACLRuleInfo{subs, p[0], p[1]}, 0, false, noteNone, 0},
		{"another password", []bus.ACLRuleInfo{p[0], groupRule("#eins", permPassword, 0), p[1]}, 1, false, noteNone, 0},
		{"the password itself", []bus.ACLRuleInfo{p[0], p[1]}, 1, false, noteNone, 0},
		{"no password", []bus.ACLRuleInfo{auth, p[0]}, 0, false, noteNone, 0},
	} {
		note, need := noteFor(c.rules, findPassword(c.rules), c.at, c.write)
		if note != c.want || need != c.need {
			t.Errorf("%s: note %d for %#x, want %d for %#x", c.name, note, need, c.want, c.need)
		}
	}
}

func TestGrantsWrite(t *testing.T) {
	admin := bus.ACLRuleInfo{Inherited: true, AppliesChildren: true, GroupName: "admin", Granted: pWrite}
	speak := groupRule("admin", pSpeak, 0)
	if !grantsWrite([]bus.ACLRuleInfo{admin}, speak) {
		t.Error("inherited Write for the same group not seen")
	}
	if grantsWrite([]bus.ACLRuleInfo{admin}, groupRule("auth", pSpeak, 0)) {
		t.Error("Write of @admin counts for @auth")
	}
	subs := groupRule("admin", pWrite, 0)
	subs.AppliesCurrent = false
	if grantsWrite([]bus.ACLRuleInfo{subs, speak}, speak) {
		t.Error("Write for the sub-channels only counts here")
	}
}

// The General page's view of who may enter.
func TestAccessOf(t *testing.T) {
	p, older := pair("pw", permPassword), pair("pw", permEnter)
	admin := groupRule("admin", permEnter, 0)
	for name, c := range map[string]struct {
		rules []bus.ACLRuleInfo
		want  accessInfo
	}{
		"open":                          {nil, accessInfo{rule: -1}},
		"password":                      {p, accessInfo{password: true, denied: permPassword, rule: -1}},
		"older password":                {older, accessInfo{password: true, denied: permEnter, rule: -1}},
		"closed":                        {[]bus.ACLRuleInfo{ownRule, p[0]}, accessInfo{denied: permPassword, kind: accessClosed, rule: 1}},
		"closed, a group may enter":     {[]bus.ACLRuleInfo{older[0], admin}, accessInfo{denied: permEnter, kind: accessClosed, rule: 0}},
		"closed and opened again":       {[]bus.ACLRuleInfo{older[0], groupRule("all", permEnter, 0)}, accessInfo{rule: -1}},
		"password rule before the deny": {[]bus.ACLRuleInfo{p[1], p[0]}, accessInfo{denied: permPassword, kind: accessUseless, rule: 1}},
		"closed again after it":         {[]bus.ACLRuleInfo{older[0], older[1], older[0]}, accessInfo{denied: permEnter, kind: accessUseless, rule: 2}},
		"password rule alone":           {[]bus.ACLRuleInfo{ownRule, p[1]}, accessInfo{kind: accessOpen, rule: 1}},
	} {
		if got := accessOf(c.rules); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestInheritedPasswordRulesAreMarked(t *testing.T) {
	inherit := func(rules ...bus.ACLRuleInfo) []bus.ACLRuleInfo {
		for i := range rules {
			rules[i].Inherited, rules[i].AppliesChildren = true, true
		}
		return rules
	}
	p := pair("pw", permPassword)
	admin := groupRule("admin", pWrite, 0)
	for name, c := range map[string]struct {
		rules []bus.ACLRuleInfo
		want  []int
	}{
		"password":           {inherit(admin, p[0], p[1]), []int{1, 2}},
		"closed only":        {inherit(admin, p[0]), nil},
		"password rule only": {inherit(p[1]), nil},
		"wrong order":        {inherit(p[1], p[0]), nil},
	} {
		got := inheritedPasswords(c.rules)
		for i := range c.rules {
			if got[i] != slices.Contains(c.want, i) {
				t.Errorf("%s: rule %d marked %v, want %v", name, i, got[i], c.want)
			}
		}
	}
}

// Only parent channels are asked whose rules the server surely shows, the
// nearest first and at most three.
func TestParentsToAsk(t *testing.T) {
	write, none := pWrite, permEnter
	tree := func(perms map[uint32]*int) bus.State {
		st := bus.State{Channels: map[uint32]bus.ChannelInfo{}}
		for id := range uint32(6) { // 0 - 1 - 2 - 3 - 4 - 5
			st.Channels[id] = bus.ChannelInfo{ID: id, ParentID: max(id, 1) - 1, Permissions: perms[id]}
		}
		return st
	}
	for name, c := range map[string]struct {
		perms map[uint32]*int
		want  []uint32
	}{
		"nothing known":        {nil, nil},
		"no right to write":    {map[uint32]*int{0: &none, 4: &none}, nil},
		"write on the root":    {map[uint32]*int{0: &write}, []uint32{4, 3, 2}},
		"write in the nearest": {map[uint32]*int{4: &write}, []uint32{4}},
		"not in the nearest":   {map[uint32]*int{3: &write}, nil},
	} {
		if got := parentsToAsk(tree(c.perms), 5); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if got := parentsToAsk(tree(map[uint32]*int{0: &write}), 1); !slices.Equal(got, []uint32{0}) {
		t.Errorf("below the root: %v", got)
	}
}
