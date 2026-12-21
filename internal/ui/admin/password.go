package admin

import (
	"slices"
	"strings"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// Mumble has no channel password of its own; clients encode it in the ACL
// as a pair of rules for the channel itself:
//
//	@all       deny  <perms>
//	#password  allow <perms>
//
// "#password" is an access-token group: users who give the password as an
// access token are members. The official client writes Enter, Speak,
// Whisper, Text Message, Link Channel and Traverse. Without Traverse the
// server grants nothing in the channel and its sub-channels, so this form
// also keeps those without the password from listening in and from the
// sub-channels. Murmel writes the same form. Older versions of Murmel
// wrote Enter only, later Enter and Listen; the official client also
// reads its form without Traverse, and either rule may apply to the
// sub-channels too. All of these are read as a password, and changing the
// password keeps the form. Like the official client, Murmel takes the last
// of several passwords, the one that surely works.

const (
	permEnter  = int(gumble.PermissionEnter)
	permListen = int(gumble.PermissionListen)
	// permPassword is what a password denies to @all and grants to the
	// password, in the official client's form.
	permPassword = int(gumble.PermissionEnter | gumble.PermissionSpeak | gumble.PermissionWhisper |
		gumble.PermissionTextMessage | gumble.PermissionLinkChannel | gumble.PermissionTraverse)
)

// passwordPerms are the permission sets a password pair is written with.
var passwordPerms = []int{
	permPassword,
	permPassword &^ int(gumble.PermissionTraverse),
	permPassword | permListen,
	permEnter,
	permEnter | permListen,
}

// isPasswordToken reports whether r has the form of a password's token
// rule.
func isPasswordToken(r bus.ACLRuleInfo) bool {
	return !r.Inherited && r.AppliesCurrent && r.UserID == 0 &&
		strings.HasPrefix(r.GroupName, "#") && len(r.GroupName) > 1 &&
		r.Denied == 0 && slices.Contains(passwordPerms, r.Granted)
}

// isPasswordDeny reports whether r has the form of a password's "@all
// deny" rule. Alone, it closes the channel without any password.
func isPasswordDeny(r bus.ACLRuleInfo) bool {
	return closesChannel(r) && r.Granted == 0 && slices.Contains(passwordPerms, r.Denied)
}

// closesChannel reports whether r denies everyone to enter the channel.
func closesChannel(r bus.ACLRuleInfo) bool {
	return !r.Inherited && r.AppliesCurrent && r.UserID == 0 && r.GroupName == "all" && r.Denied&permEnter != 0
}

// passwordRules are the places of the rules that make up the channel's
// password, -1 for none.
type passwordRules struct {
	// deny is the "@all deny" half: -1 as well when the rule that closes
	// the channel has none of the known forms (it also denies something
	// else, say) and so is a rule of its own.
	deny int
	// token is the "#password" half: -1 without a password.
	token int
	// closing is the last rule before token that closes the channel.
	closing int
}

// has reports whether the rule at i belongs to the password.
func (p passwordRules) has(i int) bool { return i >= 0 && (i == p.deny || i == p.token) }

// start is where the password begins: the rule that closes the channel.
func (p passwordRules) start() int {
	if p.deny >= 0 {
		return p.deny
	}
	return p.closing
}

// findPassword finds the channel's password in its rules: the last token
// rule, provided that a rule before it closes the channel and none after
// it does. Otherwise the token opens nothing, and all rules stand for
// themselves.
func findPassword(rules []bus.ACLRuleInfo) passwordRules {
	none := passwordRules{deny: -1, token: -1, closing: -1}
	p := none
	for i, r := range rules {
		switch {
		case closesChannel(r):
			p.closing, p.token = i, -1
			if isPasswordDeny(r) {
				p.deny = i
			}
		case isPasswordToken(r) && p.closing >= 0:
			p.token = i
		}
	}
	if p.token < 0 {
		return none
	}
	return p
}

// deniedToAll is what the channel's own rules for @all leave denied in
// this channel.
func deniedToAll(rules []bus.ACLRuleInfo) (denied int) {
	for _, r := range rules {
		if !r.Inherited && r.AppliesCurrent && r.UserID == 0 && r.GroupName == "all" {
			denied = denied&^r.Granted | r.Denied
		}
	}
	return denied
}

// listenUnprotected reports whether the channel's password still lets
// others listen in, as Murmel's oldest form does: neither Listen nor
// Traverse stays denied to @all.
func listenUnprotected(rules []bus.ACLRuleInfo) bool {
	return findPassword(rules).deny >= 0 && deniedToAll(rules)&(permListen|int(gumble.PermissionTraverse)) == 0
}

// channelPassword returns the password the channel's own rules encode ("" =
// none).
func channelPassword(rules []bus.ACLRuleInfo) string {
	if p := findPassword(rules); p.token >= 0 {
		return rules[p.token].GroupName[1:]
	}
	return ""
}

// withPassword returns the channel's own (non-inherited) rules with the
// password set to password, and for each of rules its place among them
// (-1: not there). A password that is there only changes its name and
// keeps its form, unless official asks for the official client's form. A
// new one is appended in that form. With password "" the rules of the
// present password are removed. All other rules stay as they are.
func withPassword(rules []bus.ACLRuleInfo, password string, official bool) ([]bus.ACLRuleInfo, []int) {
	p := findPassword(rules)
	own := make([]bus.ACLRuleInfo, 0, len(rules)+2)
	at := make([]int, len(rules))
	for i, r := range rules {
		at[i] = -1
		if r.Inherited || password == "" && p.has(i) {
			continue
		}
		switch i {
		case p.token:
			r.GroupName = "#" + password
			if official {
				r.Granted = permPassword
			}
		case p.deny:
			if official {
				r.Denied = permPassword
			}
		}
		at[i] = len(own)
		own = append(own, r)
	}
	if password != "" && p.token < 0 {
		own = append(own,
			bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "all", Denied: permPassword},
			bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "#" + password, Granted: permPassword})
	}
	return own, at
}
