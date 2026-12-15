package admin

import (
	"slices"

	"github.com/one337/murmel/internal/bus"
)

// aclChanged reports whether an ACL write for the channel would replace
// something that differs between was (what the editor started from) and
// now (what the server has): whether the channel inherits, its own rules
// (in order) and the groups it defines or modifies. Rules and groups the
// channel only inherits are not written and do not count, nor do the
// names the server shows for user IDs.
func aclChanged(was, now *bus.ACLFetched) bool {
	if was.Inherits != now.Inherits {
		return true
	}
	if !slices.EqualFunc(ownRulesOf(was), ownRulesOf(now), sameRule) {
		return true
	}
	return !slices.EqualFunc(ownGroups(was.Groups), ownGroups(now.Groups), sameGroup)
}

func ownRulesOf(acl *bus.ACLFetched) []bus.ACLRuleInfo {
	return slices.DeleteFunc(slices.Clone(acl.Rules), func(r bus.ACLRuleInfo) bool { return r.Inherited })
}

func sameRule(a, b bus.ACLRuleInfo) bool {
	a.UserName, b.UserName = "", ""
	return a == b
}

func sameGroup(a, b bus.ACLGroupInfo) bool {
	return a.Name == b.Name && a.Inherited == b.Inherited && a.InheritUsers == b.InheritUsers &&
		a.Inheritable == b.Inheritable && slices.Equal(userIDs(a.UsersAdd), userIDs(b.UsersAdd)) &&
		slices.Equal(userIDs(a.UsersRemove), userIDs(b.UsersRemove))
}

// userIDs are the IDs of list, sorted: the order carries no meaning.
func userIDs(list []bus.ACLUserInfo) []uint32 {
	ids := make([]uint32, len(list))
	for i, u := range list {
		ids[i] = u.UserID
	}
	slices.Sort(ids)
	return ids
}
