package admin

import (
	"slices"
	"strings"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// Mumble has no channel password of its own; clients encode it in the ACL
// as a pair of rules for the channel itself (not its sub-channels):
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
// reads its form without Traverse. All of these are read as a password.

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

// isPasswordRule reports whether r is the token half of a password pair.
func isPasswordRule(r bus.ACLRuleInfo) bool {
	return !r.Inherited && r.AppliesCurrent && !r.AppliesChildren && r.UserID == 0 &&
		strings.HasPrefix(r.GroupName, "#") && len(r.GroupName) > 1 &&
		r.Denied == 0 && slices.Contains(passwordPerms, r.Granted)
}

// isPasswordDeny reports whether r is the "@all deny" half of a password
// pair.
func isPasswordDeny(r bus.ACLRuleInfo) bool {
	return !r.Inherited && r.AppliesCurrent && !r.AppliesChildren && r.UserID == 0 &&
		r.GroupName == "all" && r.Granted == 0 && slices.Contains(passwordPerms, r.Denied)
}

// listenUnprotected reports whether the channel's password still lets
// others listen in: its "@all deny" denies neither Listen nor Traverse,
// as Murmel's oldest form does.
func listenUnprotected(rules []bus.ACLRuleInfo) bool {
	if channelPassword(rules) == "" {
		return false
	}
	for _, r := range rules {
		if isPasswordDeny(r) && r.Denied&(permListen|int(gumble.PermissionTraverse)) == 0 {
			return true
		}
	}
	return false
}

// channelPassword returns the password the channel's own rules encode ("" =
// none); with several, the first.
func channelPassword(rules []bus.ACLRuleInfo) string {
	for _, r := range rules {
		if isPasswordRule(r) {
			return r.GroupName[1:]
		}
	}
	return ""
}

// withPassword returns the channel's own (non-inherited) rules with the
// password set to password in the official client's form: the first
// "@all deny" and the first token rule are replaced where they stand (a
// missing half is added next to the other), or the pair is appended. With
// password "" every password rule is removed, so the channel is open.
// Further pairs and all other rules stay as they are.
func withPassword(rules []bus.ACLRuleInfo, password string) []bus.ACLRuleInfo {
	own := make([]bus.ACLRuleInfo, 0, len(rules)+2)
	for _, r := range rules {
		if r.Inherited || password == "" && (isPasswordRule(r) || isPasswordDeny(r)) {
			continue
		}
		own = append(own, r)
	}
	if password == "" {
		return own
	}
	deny := bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "all", Denied: permPassword}
	allow := bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "#" + password, Granted: permPassword}
	d, a := slices.IndexFunc(own, isPasswordDeny), slices.IndexFunc(own, isPasswordRule)
	switch {
	case d >= 0 && a >= 0:
		own[d], own[a] = deny, allow
	case d >= 0:
		own[d] = deny
		own = slices.Insert(own, d+1, allow)
	case a >= 0:
		own[a] = allow
		own = slices.Insert(own, a, deny)
	default:
		own = append(own, deny, allow)
	}
	return own
}
