package admin

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/ui/permname"
)

// aclPerm is one permission the editor offers.
type aclPerm struct {
	bit  int
	root bool // only meaningful on the root channel
	// new14 marks permissions servers know since Mumble 1.4; the editor
	// leaves them out on older servers, like the official client.
	new14 bool
}

// name is the permission's translated name.
func (p aclPerm) name() string { return permname.Name(gumble.Permission(p.bit)) }

// aclPerms lists the permissions in Mumble's order.
var aclPerms = []aclPerm{
	{int(gumble.PermissionWrite), false, false},
	{int(gumble.PermissionTraverse), false, false},
	{int(gumble.PermissionEnter), false, false},
	{int(gumble.PermissionSpeak), false, false},
	{int(gumble.PermissionWhisper), false, false},
	{int(gumble.PermissionMuteDeafen), false, false},
	{int(gumble.PermissionMove), false, false},
	{int(gumble.PermissionMakeChannel), false, false},
	{int(gumble.PermissionMakeTemporaryChannel), false, false},
	{int(gumble.PermissionLinkChannel), false, false},
	{int(gumble.PermissionTextMessage), false, false},
	{int(gumble.PermissionListen), false, true},
	{int(gumble.PermissionKick), true, false},
	{int(gumble.PermissionBan), true, false},
	{int(gumble.PermissionRegister), true, false},
	{int(gumble.PermissionRegisterSelf), true, false},
	{int(gumble.PermissionResetUserContent), true, true},
}

// editorPerms are the permissions the editor shows for a channel: the
// root's server-wide ones only on the root, the newer ones only on
// servers that know them.
func editorPerms(root, listeners bool) []aclPerm {
	var out []aclPerm
	for _, p := range aclPerms {
		if p.root && !root || p.new14 && !listeners {
			continue
		}
		out = append(out, p)
	}
	return out
}

// coupledListen is what Listen follows when Enter changes to st: allowing
// or denying Enter does the same to Listen (as the official client does,
// so a channel one may not enter cannot be listened to by mistake); back
// to Inherit leaves Listen as it is.
func coupledListen(bit int, st permState) (permState, bool) {
	if bit != int(gumble.PermissionEnter) || st == permInherit {
		return permInherit, false
	}
	return st, true
}

// Permissions Write grants on its own (ChanACL::effectivePermissions):
// Traverse, Enter, Mute/Deafen, Move, Make Channel, Link Channel, Text
// Message, Make Temporary Channel and Listen, on the root also Kick, Ban,
// Register, Register Self and Reset User Content. Speak and Whisper are not
// among them.
const writeGrants = int(gumble.PermissionTraverse | gumble.PermissionEnter | gumble.PermissionMuteDeafen |
	gumble.PermissionMove | gumble.PermissionMakeChannel | gumble.PermissionLinkChannel |
	gumble.PermissionTextMessage | gumble.PermissionMakeTemporaryChannel | gumble.PermissionListen |
	gumble.PermissionKick | gumble.PermissionBan | gumble.PermissionRegister |
	gumble.PermissionRegisterSelf | gumble.PermissionResetUserContent)

// coversAll reports whether rule r surely applies to everyone rule t
// applies to: r is for @all, or both name the same group or user.
func coversAll(r, t bus.ACLRuleInfo) bool {
	switch {
	case r.UserID == 0 && r.GroupName == "all":
		return true
	case t.UserID != 0:
		return r.UserID == t.UserID
	default:
		return r.UserID == 0 && r.GroupName == t.GroupName
	}
}

// mayApply reports whether rule r may apply to someone rule t applies to:
// a group may hold anyone; a user rule only to the same user, or to
// someone in t's group.
func mayApply(r, t bus.ACLRuleInfo) bool {
	return r.UserID == 0 || t.UserID == 0 || r.UserID == t.UserID
}

// traverseDenied reports whether the server surely gives those rule t
// applies to no Traverse at the end of this channel's rules, leaving out
// the rule at index skip (-1: none). The server sets Traverse from every
// rule that applies to a user, whether it applies to this channel or only
// to sub-channels, and without Traverse (and Write) at the end of a
// channel grants nothing there. So it is sure when a rule of this channel
// denies Traverse to all of them and no later one may allow it again;
// rules of parent channels cannot undo that. Allowing it with the
// channel password (the token rule of a password pair) is left out: then
// it holds for those without the password.
func traverseDenied(rules []bus.ACLRuleInfo, t bus.ACLRuleInfo, skip int) bool {
	last := -1
	for j, r := range rules {
		if j != skip && r.Denied&int(gumble.PermissionTraverse) != 0 && coversAll(r, t) {
			last = j
		}
	}
	if last < 0 {
		return false
	}
	for j := last + 1; j < len(rules); j++ {
		r := rules[j]
		if j != skip && r.Granted&int(gumble.PermissionTraverse) != 0 && mayApply(r, t) && !isPasswordToken(r) {
			return false
		}
	}
	return true
}

// ineffective lists the permissions rule i allows that surely do nothing in
// this channel: Traverse is denied to those it is for, so the server grants
// them nothing here, and Write would grant the permission anyway. Speak and
// Whisper are never listed (Write does not grant them, and Write may come
// from rules of parent channels that are not shown); neither are the
// permissions of a rule that allows Write or does not apply to this
// channel.
func ineffective(rules []bus.ACLRuleInfo, i int) int {
	r := rules[i]
	if !r.AppliesCurrent || r.Granted&int(gumble.PermissionWrite) != 0 || !traverseDenied(rules, r, -1) {
		return 0
	}
	return r.Granted & writeGrants &^ int(gumble.PermissionTraverse)
}

// traverseOpens reports whether allowing Traverse in rule i lets those it
// is for into this channel (and so on into its sub-channels) where they
// would otherwise surely have no Traverse: it is denied now, or would be
// without this rule's Allow, and allowing it here lifts that.
func traverseOpens(rules []bus.ACLRuleInfo, i int) bool {
	with := func(st permState) []bus.ACLRuleInfo {
		out := slices.Clone(rules)
		setRuleState(&out[i], int(gumble.PermissionTraverse), st)
		return out
	}
	t := rules[i]
	return (traverseDenied(rules, t, -1) || traverseDenied(with(permInherit), t, -1)) &&
		!traverseDenied(with(permAllow), t, -1)
}

// builtinGroups are the groups Mumble computes itself.
var builtinGroups = []string{"all", "auth", "in", "out", "sub"}

// permState is a rule's setting for one permission.
type permState uint8

const (
	permInherit permState = iota
	permAllow
	permDeny
)

func ruleState(r bus.ACLRuleInfo, bit int) permState {
	switch {
	case r.Denied&bit != 0:
		return permDeny
	case r.Granted&bit != 0:
		return permAllow
	}
	return permInherit
}

func setRuleState(r *bus.ACLRuleInfo, bit int, st permState) {
	r.Granted &^= bit
	r.Denied &^= bit
	switch st {
	case permAllow:
		r.Granted |= bit
	case permDeny:
		r.Denied |= bit
	}
}

// ruleTarget names whom a rule applies to: "@group" or the user's name.
func ruleTarget(r bus.ACLRuleInfo, users map[uint32]string) string {
	if r.GroupName != "" {
		return "@" + r.GroupName
	}
	if r.UserName != "" {
		return r.UserName
	}
	if n := users[r.UserID]; n != "" {
		return n
	}
	return "#" + itoa(r.UserID)
}

// ruleSummary lists what a rule allows and denies, e.g. "Allows Enter,
// Speak · Denies Move".
func ruleSummary(r bus.ACLRuleInfo) string {
	var allow, deny []string
	for _, p := range aclPerms {
		switch ruleState(r, p.bit) {
		case permAllow:
			allow = append(allow, p.name())
		case permDeny:
			deny = append(deny, p.name())
		}
	}
	var parts []string
	if len(allow) > 0 {
		// TRANSLATORS: %s is a comma-separated list of permission names.
		parts = append(parts, fmt.Sprintf(i18n.Tr("Allows %s"), strings.Join(allow, ", ")))
	}
	if len(deny) > 0 {
		// TRANSLATORS: %s is a comma-separated list of permission names.
		parts = append(parts, fmt.Sprintf(i18n.Tr("Denies %s"), strings.Join(deny, ", ")))
	}
	if len(parts) == 0 {
		return i18n.Tr("Changes nothing")
	}
	return strings.Join(parts, " · ")
}

// groupNames are the groups a rule can target: built-ins first, then the
// channel's groups (own and inherited), sorted.
func groupNames(groups []bus.ACLGroupInfo) []string {
	names := slices.Clone(builtinGroups)
	var own []string
	for _, g := range groups {
		if !slices.Contains(names, g.Name) && !slices.Contains(own, g.Name) {
			own = append(own, g.Name)
		}
	}
	slices.Sort(own)
	return append(names, own...)
}

// userCatalog collects registered users known from the ACL, online users
// and (if available) the server's user list.
func userCatalog(acl *bus.ACLFetched, online map[uint32]bus.UserInfo, registered []bus.RegisteredUserInfo) map[uint32]string {
	out := map[uint32]string{}
	add := func(id uint32, name string) {
		if id != 0 && name != "" {
			out[id] = name
		}
	}
	for _, u := range registered {
		add(u.UserID, u.Name)
	}
	for _, u := range online {
		add(u.UserID, u.Name)
	}
	if acl != nil {
		for _, g := range acl.Groups {
			for _, list := range [][]bus.ACLUserInfo{g.UsersAdd, g.UsersRemove, g.UsersInherited} {
				for _, u := range list {
					add(u.UserID, u.Name)
				}
			}
		}
		for _, r := range acl.Rules {
			add(r.UserID, r.UserName)
		}
	}
	return out
}

func hasUser(list []bus.ACLUserInfo, id uint32) bool {
	return slices.ContainsFunc(list, func(u bus.ACLUserInfo) bool { return u.UserID == id })
}

func withoutUser(list []bus.ACLUserInfo, id uint32) []bus.ACLUserInfo {
	return slices.DeleteFunc(slices.Clone(list), func(u bus.ACLUserInfo) bool { return u.UserID == id })
}

func itoa(n uint32) string { return strconv.FormatUint(uint64(n), 10) }
