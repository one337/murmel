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
