package admin

import (
	"slices"
	"strings"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// What a channel password means for the rules around it, and what the
// General page says about it.

// voicePerms are what talking and writing in a channel need.
const voicePerms = int(gumble.PermissionSpeak | gumble.PermissionWhisper | gumble.PermissionTextMessage)

// isTokenGroup reports whether r is for those who give an access token.
func isTokenGroup(r bus.ACLRuleInfo) bool {
	return r.UserID == 0 && strings.HasPrefix(r.GroupName, "#")
}

// grantsWrite reports whether one of rules gives Write in this channel to
// everyone rule t is for.
func grantsWrite(rules []bus.ACLRuleInfo, t bus.ACLRuleInfo) bool {
	return slices.ContainsFunc(rules, func(r bus.ACLRuleInfo) bool {
		return (r.Inherited || r.AppliesCurrent) && r.Granted&int(gumble.PermissionWrite) != 0 && coversAll(r, t)
	})
}

// lost lists the permissions rule i allows that do nothing in this channel
// for those it is for, because a rule of the channel denies them
// afterwards, or denies Traverse, without which the server grants nothing.
// Someone among them may still have them by a rule for another group.
// token is the token rule that applies to them as well (-1: none, they
// have given no password); write: they have Write, which grants the rest.
func lost(rules []bus.ACLRuleInfo, i, token int, write bool) int {
	r := rules[i]
	allowed := r.Granted &^ int(gumble.PermissionWrite)
	if !r.AppliesCurrent {
		return 0
	}
	// denied reports whether bit is denied at the end of rules from
	// from on; Traverse counts also in a rule for the sub-channels only.
	denied := func(bit, from int) bool {
		out := false
		for j := from; j < len(rules); j++ {
			x := rules[j]
			if !x.AppliesCurrent && bit != int(gumble.PermissionTraverse) {
				continue
			}
			switch {
			case x.Denied&bit != 0 && coversAll(x, r):
				out = true
			case x.Granted&bit != 0 && (j == token || coversAll(x, r)):
				out = false
			}
		}
		return out
	}
	if !write && denied(int(gumble.PermissionTraverse), 0) {
		return allowed
	}
	gone := 0
	for _, p := range aclPerms {
		if allowed&p.bit != 0 && denied(p.bit, i+1) {
			gone |= p.bit
		}
	}
	if write {
		gone &^= writeGrants
	}
	return gone
}

// ruleNote is what the page says about a rule in a channel with a password.
type ruleNote int

const (
	noteNone ruleNote = iota
	// noteBefore: the rule stands before the password's rules, which take
	// something it allows from those without the password.
	noteBefore
	// noteBetween, noteAfter: the rule stands after the rule that closes
	// the channel (noteAfter: after the token rule too), so that what it
	// allows holds without the password.
	noteBetween
	noteAfter
)

// noteFor is the note for rule i in a channel with the password pw, and for
// noteBefore the permissions that need the password. write: those the rule
// is for have Write.
func noteFor(rules []bus.ACLRuleInfo, pw passwordRules, i int, write bool) (ruleNote, int) {
	r := rules[i]
	if pw.token < 0 || pw.has(i) || isTokenGroup(r) || !r.AppliesCurrent || r.Granted == 0 {
		return noteNone, 0
	}
	if i < pw.closing {
		need := lost(rules, i, -1, write) &^ lost(rules, i, pw.token, write)
		if need == 0 {
			return noteNone, 0
		}
		return noteBefore, need
	}
	if i == pw.closing || lost(rules, i, -1, write) != 0 {
		return noteNone, 0
	}
	if i > pw.token {
		return noteAfter, 0
	}
	return noteBetween, 0
}

// permNames lists the names of perms in the editor's order.
func permNames(perms int) string {
	var names []string
	for _, p := range aclPerms {
		if perms&p.bit != 0 {
			names = append(names, p.name())
		}
	}
	return strings.Join(names, ", ")
}

// accessInfo is what the General page says about who may enter.
type accessInfo struct {
	password bool // the channel has a password that works
	// denied is what those without the password have denied.
	denied int
	// Without a password, the rule to look at and why (see accessKind).
	kind accessKind
	rule int
}

type accessKind int

const (
	accessOK accessKind = iota
	// accessClosed: a rule closes the channel, and there is no password.
	accessClosed
	// accessUseless: a password's token rule is there, but the rule that
	// closes the channel comes after it.
	accessUseless
	// accessOpen: a password's token rule is there, but nothing is closed.
	accessOpen
)

func accessOf(rules []bus.ACLRuleInfo) accessInfo {
	a := accessInfo{password: findPassword(rules).token >= 0, denied: deniedToAll(rules), rule: -1}
	if a.password {
		return a
	}
	token, closing := -1, -1
	for i, r := range rules {
		if isPasswordToken(r) {
			token = i
		}
		if closesChannel(r) {
			closing = i
		}
	}
	switch {
	case token >= 0 && closing >= 0:
		a.kind, a.rule = accessUseless, closing
	case token >= 0:
		a.kind, a.rule = accessOpen, token
	case a.denied&permEnter != 0:
		a.kind, a.rule = accessClosed, closing
	}
	return a
}

// inheritedPasswords marks the rules inherited from parent channels that
// are a password there: the "@all deny" and the token rules after it.
func inheritedPasswords(rules []bus.ACLRuleInfo) map[int]bool {
	marked := map[int]bool{}
	deny := -1
	for i, r := range rules {
		r.Inherited, r.AppliesCurrent = false, true // as in the channel they come from
		switch {
		case isPasswordDeny(r):
			deny = i
		case closesChannel(r):
			deny = -1
		case isPasswordToken(r) && deny >= 0:
			marked[deny], marked[i] = true, true
		}
	}
	return marked
}

// definesInherited reports whether acl, a parent channel's, defines the
// rule r that a channel below inherits.
func definesInherited(acl *bus.ACLFetched, r bus.ACLRuleInfo) bool {
	r.Inherited = false
	return slices.ContainsFunc(ownRulesOf(acl), func(x bus.ACLRuleInfo) bool { return sameRule(x, r) })
}

// parentsToAsk are the nearest parent channels of id whose ACL the server
// surely shows to the local user, nearest first: those with a known right
// to write it, there or on the root channel. For any other the server would
// refuse, which the user would see.
func parentsToAsk(st bus.State, id uint32) (out []uint32) {
	write := func(id uint32) bool {
		p := st.Channels[id].Permissions
		return p != nil && gumble.Permission(*p).Has(gumble.PermissionWrite)
	}
	for id != 0 && len(out) < maxParentsAsked {
		ch, ok := st.Channels[id]
		if !ok {
			break
		}
		id = ch.ParentID
		if !write(id) && !write(0) {
			break
		}
		out = append(out, id)
	}
	return out
}

// maxParentsAsked bounds the requests for the origin of an inherited
// password.
const maxParentsAsked = 3
