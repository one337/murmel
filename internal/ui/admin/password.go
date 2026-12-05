package admin

import (
	"strings"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// Mumble has no channel password of its own; clients encode it in the ACL
// (as the official client's channel editor does):
//
//	@all       deny  Enter, Listen   (this channel, not sub-channels)
//	#password  allow Enter, Listen   (this channel, not sub-channels)
//
// "#password" is an access-token group: users who give the password as an
// access token are members. Listen (servers since Mumble 1.4) keeps those
// without the password from listening in; older versions of this editor
// wrote Enter only, and that form is still read as a password. These
// helpers read and write that pair.

const (
	permEnter  = int(gumble.PermissionEnter)
	permListen = int(gumble.PermissionListen)
)

// isPasswordRule reports whether r is the token rule that grants Enter.
func isPasswordRule(r bus.ACLRuleInfo) bool {
	return !r.Inherited && r.AppliesCurrent && strings.HasPrefix(r.GroupName, "#") &&
		len(r.GroupName) > 1 && r.Granted&permEnter != 0
}

// isPasswordDeny reports whether r is the "@all deny" half: Enter, with or
// without Listen.
func isPasswordDeny(r bus.ACLRuleInfo) bool {
	return !r.Inherited && r.AppliesCurrent && !r.AppliesChildren && r.GroupName == "all" &&
		r.UserID == 0 && r.Granted == 0 && (r.Denied == permEnter || r.Denied == permEnter|permListen)
}

// listenUnprotected reports whether the channel's password still lets
// others listen in: a half of the pair leaves out Listen.
func listenUnprotected(rules []bus.ACLRuleInfo) bool {
	if channelPassword(rules) == "" {
		return false
	}
	for _, r := range rules {
		if isPasswordRule(r) && r.Granted&permListen == 0 || isPasswordDeny(r) && r.Denied&permListen == 0 {
			return true
		}
	}
	return false
}

// channelPassword returns the password the channel's own rules encode ("" =
// none).
func channelPassword(rules []bus.ACLRuleInfo) string {
	for _, r := range rules {
		if isPasswordRule(r) {
			return r.GroupName[1:]
		}
	}
	return ""
}

// withPassword returns the channel's own (non-inherited) rules with the
// password pair set to password: replaced, added, or removed (""). With
// listen (the server knows Listen) the pair covers Listen too, also when
// it was written without.
func withPassword(rules []bus.ACLRuleInfo, password string, listen bool) []bus.ACLRuleInfo {
	perms := permEnter
	if listen {
		perms |= permListen
	}
	out := make([]bus.ACLRuleInfo, 0, len(rules)+2)
	replaced := false
	for _, r := range rules {
		switch {
		case r.Inherited:
			continue
		case isPasswordRule(r):
			if password != "" && !replaced {
				r.GroupName = "#" + password
				r.Granted |= perms
				out = append(out, r)
				replaced = true
			}
			continue
		case isPasswordDeny(r):
			if password == "" {
				continue
			}
			r.Denied |= perms
		}
		out = append(out, r)
	}
	if password != "" && !replaced {
		out = append(out,
			bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "all", Denied: perms},
			bus.ACLRuleInfo{AppliesCurrent: true, GroupName: "#" + password, Granted: perms})
	}
	return out
}
