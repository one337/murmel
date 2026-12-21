package admin

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/ui/rowmenu"
	"github.com/one337/murmel/internal/ui/weakref"
)

// aclWork is the editor's working copy of the channel's ACL, shared by the
// General (password), Groups and Permissions pages.
type aclWork struct {
	inherits       bool
	groups         []bus.ACLGroupInfo
	ownRules       []bus.ACLRuleInfo // including the password's rules
	inheritedRules []bus.ACLRuleInfo
	users          map[uint32]string
	dirty          bool
}

func newACLWork(acl *bus.ACLFetched, users map[uint32]string) *aclWork {
	w := &aclWork{inherits: acl.Inherits, users: users}
	for _, g := range acl.Groups {
		g.UsersAdd = slices.Clone(g.UsersAdd)
		g.UsersRemove = slices.Clone(g.UsersRemove)
		w.groups = append(w.groups, g)
	}
	for _, r := range acl.Rules {
		if r.Inherited {
			w.inheritedRules = append(w.inheritedRules, r)
		} else {
			w.ownRules = append(w.ownRules, r)
		}
	}
	return w
}

// --- shared widgets --------------------------------------------------------

// userPicker is a button whose popover lists known registered users to
// pick from (with a filter).
func userPicker(icon, tooltip string, users func() map[uint32]string, skip func(uint32) bool, pick func(uint32, string)) *gtk.MenuButton {
	btn := gtk.NewMenuButton()
	btn.SetIconName(icon)
	btn.SetTooltipText(tooltip)
	btn.AddCSSClass("flat")
	btn.SetVAlign(gtk.AlignCenter)
	btn.SetPopover(userPickerPopover(users, skip, pick))
	return btn
}

// userPickerPopover lists known registered users to pick from (with a
// filter).
func userPickerPopover(users func() map[uint32]string, skip func(uint32) bool, pick func(uint32, string)) *gtk.Popover {
	search := gtk.NewSearchEntry()
	list := gtk.NewListBox()
	list.AddCSSClass("boxed-list")
	list.SetSelectionMode(gtk.SelectionNone)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(280)
	scroll.SetChild(list)
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.SetSizeRequest(260, -1)
	box.Append(search)
	box.Append(scroll)
	pop := gtk.NewPopover()
	pop.SetChild(box)

	// The closures hold the search field and the popover only weakly:
	// they are attached to them or to widgets inside them.
	searchRef, popRef := weakref.New(search), weakref.New(pop)
	fill := func() {
		search, ok := searchRef.Get()
		if !ok {
			return
		}
		for c := list.FirstChild(); c != nil; c = list.FirstChild() {
			list.Remove(c)
		}
		type entry struct {
			id   uint32
			name string
		}
		var all []entry
		q := strings.ToLower(search.Text())
		for id, n := range users() {
			if (skip == nil || !skip(id)) && strings.Contains(strings.ToLower(n), q) {
				all = append(all, entry{id, n})
			}
		}
		slices.SortFunc(all, func(a, b entry) int {
			return cmp.Or(
				strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)),
				strings.Compare(a.name, b.name),
				cmp.Compare(a.id, b.id),
			)
		})
		if len(all) == 0 {
			list.Append(messageRow(i18n.Tr("No matching registered users. Users must be registered on the server; online ones and those from the user list are shown.")))
			return
		}
		for _, u := range all {
			row := adw.NewActionRow()
			row.SetUseMarkup(false) // user and group names come from the server
			row.SetTitle(u.name)
			row.SetActivatable(true)
			row.ConnectActivated(func() {
				popRef.Do(func(pop *gtk.Popover) { pop.Popdown() })
				pick(u.id, u.name)
			})
			list.Append(row)
		}
	}
	search.ConnectSearchChanged(fill)
	pop.ConnectShow(func() {
		search.SetText("")
		fill()
		search.GrabFocus()
	})
	return pop
}

// activeGetter is a widget with an "active" boolean property.
type activeGetter interface {
	coreglib.Objector
	Active() bool
}

// onActive calls f with the new value whenever w's "active" changes.
func onActive(w activeGetter, f func(bool)) {
	self := weakref.New(w)
	coreglib.BaseObject(w).NotifyProperty("active", func() {
		self.Do(func(w activeGetter) { f(w.Active()) })
	})
}

func iconButton(icon, tooltip string, onClick func()) *gtk.Button {
	b := gtk.NewButtonFromIconName(icon)
	b.AddCSSClass("flat")
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(tooltip)
	b.ConnectClicked(onClick)
	return b
}

func clearBox(b *gtk.Box) {
	for c := b.FirstChild(); c != nil; c = b.FirstChild() {
		b.Remove(c)
	}
}

// --- Groups page -------------------------------------------------------------

// groupsPage is held by the channel editor; the closures of its widgets
// reach it through a weak pointer (see internal/ui/weakref).
type groupsPage struct {
	self     weak.Pointer[groupsPage]
	w        *aclWork
	box      *gtk.Box
	expanded map[string]bool
}

func newGroupsPage(w *aclWork, box *gtk.Box) *groupsPage {
	p := &groupsPage{w: w, box: box, expanded: map[string]bool{}}
	p.self = weak.Make(p)
	p.render()
	return p
}

// on returns a callback that runs fn with the page while it exists.
func (p *groupsPage) on(fn func(p *groupsPage)) func() {
	ws := p.self
	return func() {
		if p := ws.Value(); p != nil {
			fn(p)
		}
	}
}

// onBool is on for callbacks with a boolean.
func (p *groupsPage) onBool(fn func(p *groupsPage, on bool)) func(bool) {
	ws := p.self
	return func(on bool) {
		if p := ws.Value(); p != nil {
			fn(p, on)
		}
	}
}

func (p *groupsPage) changed() { p.w.dirty = true }

func (p *groupsPage) render() {
	clearBox(p.box)
	groups := adw.NewPreferencesGroup()
	groups.SetTitle(i18n.Tr("Groups"))
	groups.SetDescription(i18n.Tr("Groups collect registered users. Rules on the Permissions page can refer to them as @name."))
	if len(p.w.groups) == 0 {
		empty := adw.NewActionRow()
		empty.SetTitle(i18n.Tr("No groups in this channel"))
		empty.AddCSSClass("dimmed")
		groups.Add(empty)
	}
	for i := range p.w.groups {
		groups.Add(p.groupRow(i))
	}
	p.box.Append(groups)

	add := adw.NewEntryRow()
	add.SetTitle(i18n.Tr("New group name"))
	add.SetShowApplyButton(true)
	addRef := weakref.New(add)
	add.ConnectApply(p.on(func(p *groupsPage) {
		add, ok := addRef.Get()
		if !ok {
			return
		}
		name := strings.TrimSpace(add.Text())
		if name == "" || strings.ContainsAny(name, " @#~") || slices.Contains(builtinGroups, name) ||
			slices.ContainsFunc(p.w.groups, func(g bus.ACLGroupInfo) bool { return g.Name == name }) {
			add.AddCSSClass("error")
			return
		}
		p.w.groups = append(p.w.groups, bus.ACLGroupInfo{Name: name, InheritUsers: true, Inheritable: true})
		p.expanded[name] = true
		p.changed()
		p.render()
	}))
	add.ConnectChanged(func() { addRef.Do(func(add *adw.EntryRow) { add.RemoveCSSClass("error") }) })
	newGroup := adw.NewPreferencesGroup()
	newGroup.Add(add)
	p.box.Append(newGroup)
}

func (p *groupsPage) groupRow(i int) *adw.ExpanderRow {
	g := &p.w.groups[i]
	exp := adw.NewExpanderRow()
	exp.SetUseMarkup(false)
	exp.SetTitle(g.Name)
	members := len(g.UsersAdd)
	if g.InheritUsers {
		for _, u := range g.UsersInherited {
			if !hasUser(g.UsersRemove, u.UserID) {
				members++
			}
		}
	}
	sub := fmt.Sprintf(i18n.TrN("%d member", "%d members", members), members)
	if g.Inherited {
		sub = i18n.Tr("Inherited from the parent channel") + " · " + sub
	}
	exp.SetSubtitle(sub)
	exp.SetExpanded(p.expanded[g.Name])
	name := g.Name
	expRef := weakref.New(exp)
	coreglib.BaseObject(exp).NotifyProperty("expanded", p.on(func(p *groupsPage) {
		expRef.Do(func(exp *adw.ExpanderRow) { p.expanded[name] = exp.Expanded() })
	}))

	if !g.Inherited {
		exp.AddSuffix(iconButton("user-trash-symbolic", i18n.Tr("Delete group"), p.on(func(p *groupsPage) {
			p.w.groups = slices.Delete(p.w.groups, i, i+1)
			p.changed()
			p.render()
		})))
	}

	inherit := adw.NewSwitchRow()
	inherit.SetTitle(i18n.Tr("Inherit members"))
	inherit.SetSubtitle(i18n.Tr("Members of the same group in the parent channel belong to it too"))
	inherit.SetActive(g.InheritUsers)
	onActive(inherit, p.onBool(func(p *groupsPage, on bool) {
		p.w.groups[i].InheritUsers = on
		p.changed()
		p.render()
	}))
	exp.AddRow(inherit)

	inheritable := adw.NewSwitchRow()
	inheritable.SetTitle(i18n.Tr("Inheritable"))
	inheritable.SetSubtitle(i18n.Tr("Sub-channels can use this group"))
	inheritable.SetActive(g.Inheritable)
	onActive(inheritable, p.onBool(func(p *groupsPage, on bool) {
		p.w.groups[i].Inheritable = on
		p.changed()
	}))
	exp.AddRow(inheritable)

	for _, u := range g.UsersAdd {
		row := adw.NewActionRow()
		row.SetUseMarkup(false)
		row.SetTitle(p.userName(u))
		row.AddPrefix(gtk.NewImageFromIconName("avatar-default-symbolic"))
		id := u.UserID
		row.AddSuffix(iconButton("list-remove-symbolic", i18n.Tr("Remove from group"), p.on(func(p *groupsPage) {
			p.w.groups[i].UsersAdd = withoutUser(p.w.groups[i].UsersAdd, id)
			p.changed()
			p.render()
		})))
		exp.AddRow(row)
	}
	if g.InheritUsers {
		for _, u := range g.UsersInherited {
			row := adw.NewActionRow()
			row.SetUseMarkup(false)
			row.SetTitle(p.userName(u))
			row.AddPrefix(gtk.NewImageFromIconName("avatar-default-symbolic"))
			id := u.UserID
			excluded := hasUser(g.UsersRemove, id)
			if excluded {
				row.SetSubtitle(i18n.Tr("Inherited, excluded here"))
				row.AddCSSClass("dimmed")
			} else {
				row.SetSubtitle(i18n.Tr("Inherited from the parent channel"))
			}
			sw := gtk.NewSwitch()
			sw.SetActive(!excluded)
			sw.SetVAlign(gtk.AlignCenter)
			sw.SetTooltipText(i18n.Tr("Member in this channel"))
			onActive(sw, p.onBool(func(p *groupsPage, on bool) {
				if on {
					p.w.groups[i].UsersRemove = withoutUser(p.w.groups[i].UsersRemove, id)
				} else if !hasUser(p.w.groups[i].UsersRemove, id) {
					p.w.groups[i].UsersRemove = append(p.w.groups[i].UsersRemove, u)
				}
				p.changed()
				p.render()
			}))
			row.AddSuffix(sw)
			exp.AddRow(row)
		}
	}

	addRow := adw.NewActionRow()
	addRow.SetTitle(i18n.Tr("Add member…"))
	ws := p.self
	addRow.AddSuffix(userPicker("list-add-symbolic", i18n.Tr("Add member"),
		func() map[uint32]string {
			if p := ws.Value(); p != nil {
				return p.w.users
			}
			return nil
		},
		func(id uint32) bool {
			p := ws.Value()
			return p == nil || hasUser(p.w.groups[i].UsersAdd, id)
		},
		func(id uint32, name string) {
			p := ws.Value()
			if p == nil {
				return
			}
			p.w.groups[i].UsersAdd = append(p.w.groups[i].UsersAdd, bus.ACLUserInfo{UserID: id, Name: name})
			p.w.groups[i].UsersRemove = withoutUser(p.w.groups[i].UsersRemove, id)
			p.changed()
			p.render()
		}))
	exp.AddRow(addRow)
	return exp
}

func (p *groupsPage) userName(u bus.ACLUserInfo) string {
	if u.Name != "" {
		return u.Name
	}
	if n := p.w.users[u.UserID]; n != "" {
		return n
	}
	return "#" + itoa(u.UserID)
}

// --- Permissions page --------------------------------------------------------

// permsPage is held by the channel editor; the closures of its widgets
// reach it through a weak pointer (see internal/ui/weakref).
type permsPage struct {
	self weak.Pointer[permsPage]
	w    *aclWork
	box  *gtk.Box
	root bool // the root channel: server-wide permissions apply
	// listeners: the server knows Listen and Reset User Content.
	listeners bool
	expanded  map[int]bool
	// narrow: the dialog is in its narrow form; a permission's three
	// states then stand below its name.
	narrow bool
	// forms switch the permission rows shown to the narrow (true) or
	// wide form.
	forms []func(narrow bool)
	// hints update the notes of the rules shown, by the rule's index, from
	// the rules as saving would write them (at: the rule's index there).
	hints map[int]func(rules []bus.ACLRuleInfo, at int, password bool)
	// saved returns the rules as saving would write them, with the
	// password from the General page, and the place of each of the
	// editor's rules among them; without places, or nil: the rules as
	// they are.
	saved func() ([]bus.ACLRuleInfo, []int)
	// split: the password's rules are listed as ordinary ones, on the
	// user's request, until the dialog closes.
	split bool
	// changed is told of every change to the rules.
	changed func()
	// changePassword shows the password on the General page.
	changePassword func()
	// password is whether the page shows a password's rules.
	password bool
	// inherited are the rows of the inherited password rules, by the
	// rule's index; origin names the channel they come from ("" unknown).
	inherited map[int]weakref.Ref[*adw.ActionRow]
	origin    string
	// rows are the channel's own rules on the page, by index.
	rows map[int]weakref.Ref[*adw.ExpanderRow]
}

// current returns the rules as saving would write them and the place of
// each of the editor's rules among them.
func (p *permsPage) current() ([]bus.ACLRuleInfo, []int) {
	rules, at := p.w.ownRules, []int(nil)
	if p.saved != nil {
		rules, at = p.saved()
	}
	if at == nil {
		at = make([]int, len(p.w.ownRules))
		for i := range at {
			at[i] = i
		}
	}
	return rules, at
}

// passwordChanged follows the password on the General page: a new one
// brings its rules, an empty one takes them away.
func (p *permsPage) passwordChanged() {
	rules, _ := p.current()
	if (findPassword(rules).token >= 0) != p.password {
		p.render()
		return
	}
	p.updateHints()
}

func newPermsPage(w *aclWork, box *gtk.Box, root, listeners, narrow bool) *permsPage {
	p := &permsPage{w: w, box: box, root: root, listeners: listeners, expanded: map[int]bool{}, narrow: narrow}
	p.self = weak.Make(p)
	p.render()
	return p
}

// setNarrow follows the dialog's narrow form. The rows stay; only their
// layout changes, so focus, expanded rules and scrolling are kept.
func (p *permsPage) setNarrow(on bool) {
	if p.narrow == on {
		return
	}
	p.narrow = on
	for _, f := range p.forms {
		f(on)
	}
}

// on returns a callback that runs fn with the page while it exists.
func (p *permsPage) on(fn func(p *permsPage)) func() {
	ws := p.self
	return func() {
		if p := ws.Value(); p != nil {
			fn(p)
		}
	}
}

// onBool is on for callbacks with a boolean.
func (p *permsPage) onBool(fn func(p *permsPage, on bool)) func(bool) {
	ws := p.self
	return func(on bool) {
		if p := ws.Value(); p != nil {
			fn(p, on)
		}
	}
}

func (p *permsPage) render() {
	clearBox(p.box)
	p.forms = nil
	p.hints = map[int]func(rules []bus.ACLRuleInfo, at int, password bool){}
	p.rows = map[int]weakref.Ref[*adw.ExpanderRow]{}
	p.inherited = map[int]weakref.Ref[*adw.ActionRow]{}

	inherit := adw.NewSwitchRow()
	inherit.SetTitle(i18n.Tr("Inherit permissions from the parent channel"))
	inherit.SetActive(p.w.inherits)
	onActive(inherit, p.onBool(func(p *permsPage, on bool) {
		p.w.inherits = on
		p.w.dirty = true
		p.render()
	}))
	top := adw.NewPreferencesGroup()
	top.Add(inherit)
	p.box.Append(top)

	if p.w.inherits && len(p.w.inheritedRules) > 0 {
		inh := adw.NewPreferencesGroup()
		inh.SetTitle(i18n.Tr("Inherited Rules"))
		inh.SetDescription(i18n.Tr("Defined in parent channels; they apply before the rules below."))
		passwords := inheritedPasswords(p.w.inheritedRules)
		for i, r := range p.w.inheritedRules {
			row := adw.NewActionRow()
			row.SetUseMarkup(false)
			if passwords[i] {
				row.SetTitle(passwordTitle(r))
				row.AddPrefix(gtk.NewImageFromIconName("dialog-password-symbolic"))
				p.inherited[i] = weakref.New(row)
			} else {
				row.SetTitle(ruleTarget(r, p.w.users))
				row.SetSubtitle(ruleSummary(r))
				row.SetSubtitleLines(2)
			}
			row.AddCSSClass("dimmed")
			inh.Add(row)
		}
		p.box.Append(inh)
		p.showOrigin(p.origin)
	}

	own := adw.NewPreferencesGroup()
	own.SetTitle(i18n.Tr("Rules of This Channel"))
	own.SetDescription(i18n.Tr("Applied from top to bottom: a later rule overrides an earlier one."))
	rules, at := p.current()
	pw := findPassword(rules)
	p.password = pw.token >= 0
	addGroup, addUser := p.addRuleRows()
	for i := range rules {
		// New rules go before the password's (addRule), and the rows that
		// add them stand where they go.
		if p.password && i == pw.start() {
			own.Add(addGroup)
			own.Add(addUser)
		}
		mine := slices.Index(at, i)
		if pw.has(i) && (mine < 0 || !p.split) {
			own.Add(p.passwordRow(rules[i], mine >= 0, pw.deny >= 0))
			continue
		}
		own.Add(p.ruleRow(mine))
	}
	if len(rules) == 0 {
		empty := adw.NewActionRow()
		empty.SetTitle(i18n.Tr("No rules in this channel"))
		empty.AddCSSClass("dimmed")
		own.Add(empty)
	}
	if !p.password {
		own.Add(addGroup)
		own.Add(addUser)
	}
	p.box.Append(own)
	p.updateHints()
}

// passwordTitle says whom a rule of a channel password is for.
func passwordTitle(r bus.ACLRuleInfo) string {
	if isTokenGroup(r) {
		// TRANSLATORS: Title of the ACL rule for users who gave the channel password.
		return i18n.Tr("With the password")
	}
	// TRANSLATORS: Title of the ACL rule for everyone, which the channel password lifts.
	return i18n.Tr("Everyone without the password")
}

// passwordRow lists r, a rule of the channel password, in its place. It
// cannot be changed there; it leads to the password, and a rule that is
// saved already (mine) can be listed as an ordinary one. both: the
// password has two rules.
func (p *permsPage) passwordRow(r bus.ACLRuleInfo, mine, both bool) *adw.ExpanderRow {
	exp := adw.NewExpanderRow()
	exp.SetUseMarkup(false)
	exp.SetTitle(passwordTitle(r))
	exp.SetSubtitle(ruleSummary(r))
	exp.SetSubtitleLines(2)
	exp.AddPrefix(gtk.NewImageFromIconName("dialog-password-symbolic"))
	about := adw.NewActionRow()
	about.SetTitle(i18n.Tr("Belongs to the channel password"))
	about.SetSubtitle(i18n.Tr("Changed and removed with the password on the General page"))
	exp.AddRow(about)
	change := adw.NewButtonRow()
	change.SetTitle(i18n.Tr("Change Password"))
	change.SetStartIconName("dialog-password-symbolic")
	change.ConnectActivated(p.on(func(p *permsPage) {
		if p.changePassword != nil {
			p.changePassword()
		}
	}))
	exp.AddRow(change)
	if mine {
		edit := adw.NewButtonRow()
		edit.SetTitle(i18n.Tr("Edit as Normal Rule"))
		if both {
			// TRANSLATORS: Button at a rule of the channel password, which consists of two rules.
			edit.SetTitle(i18n.Tr("Edit Both as Normal Rules"))
		}
		edit.SetStartIconName("document-edit-symbolic")
		edit.ConnectActivated(p.on(func(p *permsPage) {
			p.split = true
			p.render()
			p.showRule(findPassword(p.w.ownRules).token)
		}))
		exp.AddRow(edit)
	}
	return exp
}

// showOrigin names the channel the inherited password rules come from
// ("" while or if it is not known).
func (p *permsPage) showOrigin(channel string) {
	p.origin = channel
	// TRANSLATORS: Subtitle of the rules a channel inherits from the password of a channel above it.
	text := i18n.Tr("Channel password of a parent channel")
	if channel != "" {
		// TRANSLATORS: Subtitle of the rules a channel inherits from the password of a channel above it; %s is that channel's name.
		text = fmt.Sprintf(i18n.Tr("Channel password of “%s”"), channel)
	}
	for i, ref := range p.inherited {
		summary := ruleSummary(p.w.inheritedRules[i])
		ref.Do(func(row *adw.ActionRow) { row.SetSubtitle(text + "\n" + summary) })
	}
}

// showRule moves the focus to the header of the channel's own rule i, which
// scrolls it into view, and shows the focus.
func (p *permsPage) showRule(i int) {
	ref, ok := p.rows[i]
	if !ok {
		return
	}
	ref.Do(func(exp *adw.ExpanderRow) {
		// The page may just have come up: the focus finds the row, and the
		// page scrolls to it, once it is laid out.
		frames := 0
		exp.AddTickCallback(func(w gtk.Widgetter, _ gdk.FrameClocker) bool {
			if frames++; frames < 3 {
				return true
			}
			exp := gtk.BaseWidget(w)
			exp.ChildFocus(gtk.DirTabForward)
			if win, ok := exp.Root().Cast().(interface{ SetFocusVisible(bool) }); ok {
				win.SetFocusVisible(true)
			}
			return false
		})
	})
}

// listedAsPassword reports whether the own rule i is listed as part of the
// password.
func (p *permsPage) listedAsPassword(i int) bool {
	return !p.split && findPassword(p.w.ownRules).has(i)
}

// neighbour is the index of the next rule before (dir -1) or after (dir 1)
// i that can be moved, or -1.
func (p *permsPage) neighbour(i, dir int) int {
	for j := i + dir; j >= 0 && j < len(p.w.ownRules); j += dir {
		if !p.listedAsPassword(j) {
			return j
		}
	}
	return -1
}

func (p *permsPage) ruleRow(i int) *adw.ExpanderRow {
	r := &p.w.ownRules[i]
	exp := adw.NewExpanderRow()
	exp.SetUseMarkup(false)
	exp.SetTitle(ruleTarget(*r, p.w.users))
	exp.SetSubtitle(ruleSummary(*r))
	exp.SetSubtitleLines(2)
	exp.SetExpanded(p.expanded[i])
	expRef := weakref.New(exp)
	p.rows[i] = expRef
	// Shown with the note about the password (showNote).
	info := gtk.NewImageFromIconName("dialog-information-symbolic")
	info.SetVisible(false)
	exp.AddPrefix(info)
	infoRef := weakref.New(info)
	// Shown while an allowed permission has no effect, so that it is seen
	// with the rule collapsed too.
	// TRANSLATORS: Tooltip and screen reader text of a warning icon in the header of an ACL rule.
	warnText := i18n.Tr("Some allowed permissions have no effect here")
	warn := gtk.NewImageFromIconName("dialog-warning-symbolic")
	warn.AddCSSClass("warning")
	warn.SetTooltipText(warnText)
	warn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(warnText)})
	warn.SetVisible(false)
	exp.AddPrefix(warn)
	warnRef := weakref.New(warn)
	var notes []permNote
	coreglib.BaseObject(exp).NotifyProperty("expanded", p.on(func(p *permsPage) {
		expRef.Do(func(exp *adw.ExpanderRow) { p.expanded[i] = exp.Expanded() })
	}))

	move := func(p *permsPage, dir int) {
		j := p.neighbour(i, dir)
		if j < 0 {
			return
		}
		p.w.ownRules[i], p.w.ownRules[j] = p.w.ownRules[j], p.w.ownRules[i]
		p.expanded[i], p.expanded[j] = p.expanded[j], p.expanded[i]
		p.w.dirty = true
		p.render()
	}
	up := namedIconButton("go-up-symbolic", i18n.Tr("Move Up"))
	up.SetSensitive(p.neighbour(i, -1) >= 0)
	up.ConnectClicked(p.on(func(p *permsPage) { move(p, -1) }))
	down := namedIconButton("go-down-symbolic", i18n.Tr("Move Down"))
	down.SetSensitive(p.neighbour(i, 1) >= 0)
	down.ConnectClicked(p.on(func(p *permsPage) { move(p, 1) }))
	order := gtk.NewBox(gtk.OrientationHorizontal, 0)
	order.AddCSSClass("linked")
	order.SetVAlign(gtk.AlignCenter)
	order.Append(up)
	order.Append(down)
	// In the rule's header, as on the Groups page.
	del := namedIconButton("user-trash-symbolic", i18n.Tr("Delete rule"))
	del.AddCSSClass("flat")
	del.ConnectClicked(p.on(func(p *permsPage) {
		p.w.ownRules = slices.Delete(p.w.ownRules, i, i+1)
		p.expanded = map[int]bool{}
		p.w.dirty = true
		p.render()
	}))
	exp.AddSuffix(del)
	manage := adw.NewActionRow()
	// TRANSLATORS: Position of an ACL rule in the rule list (rules are applied in order).
	manage.SetTitle(i18n.Tr("Order"))
	manage.SetSubtitle(i18n.Tr("Later rules override earlier ones"))
	manage.AddSuffix(order)
	exp.AddRow(manage)

	here := adw.NewSwitchRow()
	here.SetTitle(i18n.Tr("Applies to this channel"))
	here.SetActive(r.AppliesCurrent)
	onActive(here, p.onBool(func(p *permsPage, on bool) {
		p.w.ownRules[i].AppliesCurrent = on
		p.w.dirty = true
		p.updateHints()
	}))
	subs := adw.NewSwitchRow()
	subs.SetTitle(i18n.Tr("Applies to sub-channels"))
	subs.SetActive(r.AppliesChildren)
	onActive(subs, p.onBool(func(p *permsPage, on bool) {
		p.w.ownRules[i].AppliesChildren = on
		p.w.dirty = true
	}))
	exp.AddRow(here)
	exp.AddRow(subs)

	// setListen switches the rule's Listen row (nil without one).
	var setListen func(permState)
	for _, perm := range editorPerms(p.root, p.listeners) {
		bit := perm.bit
		ws := p.self
		sw, set := stateSwitch(ruleState(*r, bit), func(st permState) {
			p := ws.Value()
			if p == nil {
				return
			}
			setRuleState(&p.w.ownRules[i], bit, st)
			p.w.dirty = true
			if follow, ok := coupledListen(bit, st); ok && setListen != nil {
				setListen(follow)
			}
			p.updateHints()
		})
		var subtitle string
		if bit == int(gumble.PermissionListen) {
			setListen = set
			// TRANSLATORS: Subtitle of the permission Listen in a rule.
			subtitle = i18n.Tr("Follows Enter when you allow or deny it; can be changed afterwards")
		}
		row, form, setNote := switchRow(perm.name(), subtitle, sw)
		form(p.narrow)
		p.forms = append(p.forms, form)
		notes = append(notes, permNote{bit, setNote})
		exp.AddRow(row)
	}
	p.hints[i] = func(rules []bus.ACLRuleInfo, at int, password bool) {
		note := p.showHints(rules, at, password, warnRef, notes)
		infoRef.Do(func(img *gtk.Image) { img.SetVisible(note != "") })
		expRef.Do(func(exp *adw.ExpanderRow) {
			text, lines := ruleSummary(p.w.ownRules[i]), 2
			if note != "" {
				text, lines = text+"\n"+note, 0
			}
			exp.SetSubtitle(text)
			exp.SetSubtitleLines(lines)
		})
	}
	return exp
}

// permNote is a permission row of a rule and the function that sets its
// note.
type permNote struct {
	bit int
	set func(note string, warn bool)
}

// showHints marks the permissions rule at (in rules, as saving would
// write them) allows that surely have no effect in this channel, with
// the warning icon in the rule's header, and says at Traverse what
// allowing it opens. Permissions that only the password makes effective
// are no fault: they get a plain note, and the note returned for the
// rule's header names them.
func (p *permsPage) showHints(rules []bus.ACLRuleInfo, at int, password bool, warn weakref.Ref[*gtk.Image], notes []permNote) (header string) {
	write := grantsWrite(rules, rules[at]) || p.w.inherits && grantsWrite(p.w.inheritedRules, rules[at])
	kind, need := noteFor(rules, findPassword(rules), at, write)
	switch kind {
	case noteBefore:
		// TRANSLATORS: Below an ACL rule that stands before those of the channel password; %s is a comma-separated list of the permissions it allows.
		header = fmt.Sprintf(i18n.Tr("Before the password: %s only with the password"), permNames(need))
	case noteBetween:
		header = i18n.Tr("Applies without the password too")
	case noteAfter:
		header = i18n.Tr("After the password: applies without it too")
	}
	dead := 0
	if !write {
		dead = ineffective(rules, at) &^ need
	}
	opens := traverseOpens(rules, at)
	var none, open string
	if password {
		// TRANSLATORS: Note at an allowed permission of an ACL rule in a channel with a password.
		none = i18n.Tr("No effect here without the password: without Traverse, the server grants no permissions in this channel")
		// TRANSLATORS: Note at the permission Traverse of an ACL rule in a channel with a password.
		open = i18n.Tr("Allowing it also opens the way into the sub-channels without the password")
	} else {
		// TRANSLATORS: Note at an allowed permission of an ACL rule.
		none = i18n.Tr("No effect here: without Traverse, the server grants no permissions in this channel")
		// TRANSLATORS: Note at the permission Traverse of an ACL rule.
		open = i18n.Tr("Allowing it also opens the way into the sub-channels")
	}
	for _, n := range notes {
		switch {
		case need&n.bit != 0:
			n.set(i18n.Tr("Applies here only with the password"), false)
		case dead&n.bit != 0:
			n.set(none, true)
		case n.bit == int(gumble.PermissionTraverse) && opens:
			n.set(open, false)
		default:
			n.set("", false)
		}
	}
	warn.Do(func(img *gtk.Image) { img.SetVisible(dead != 0) })
	return header
}

// updateHints recomputes the notes of every rule, after a change to any
// rule or to the password.
func (p *permsPage) updateHints() {
	rules, at := p.current()
	password := channelPassword(rules) != ""
	for i, f := range p.hints {
		if i < len(at) && at[i] >= 0 && at[i] < len(rules) {
			f(rules, at[i], password)
		}
	}
	if p.changed != nil {
		p.changed()
	}
}

// switchRow is a row with a title, an optional subtitle and control. Wide,
// it looks like an action row with control as its suffix; narrow, control
// stands below the title and takes the whole width. The first returned
// function switches between the two forms on the same widgets; the second
// shows a note below the subtitle ("" hides it), as a warning with an icon
// before the title or as a plain subtitle. Screen readers get subtitle
// and note as the row's description.
func switchRow(title, subtitle string, control *gtk.Box) (*adw.PreferencesRow, func(narrow bool), func(note string, warn bool)) {
	row := adw.NewPreferencesRow()
	row.SetTitle(title)
	row.SetActivatable(false)
	row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(title)})
	header := gtk.NewBox(gtk.OrientationHorizontal, 0)
	texts := gtk.NewBox(gtk.OrientationVertical, 0)
	texts.SetHExpand(true)
	texts.SetVAlign(gtk.AlignCenter)
	titleLine := gtk.NewBox(gtk.OrientationHorizontal, 6)
	icon := gtk.NewImageFromIconName("dialog-warning-symbolic")
	icon.AddCSSClass("warning")
	icon.SetVisible(false)
	titleLine.Append(icon)
	label := gtk.NewLabel(title)
	label.AddCSSClass("title")
	label.SetXAlign(0)
	label.SetWrap(true)
	titleLine.Append(label)
	texts.Append(titleLine)
	var sub *gtk.Label
	if subtitle != "" {
		row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(subtitle)})
		sub = gtk.NewLabel(subtitle)
		sub.SetXAlign(0)
		sub.SetWrap(true)
		texts.Append(sub)
	}
	note := gtk.NewLabel("")
	note.SetXAlign(0)
	note.SetWrap(true)
	note.SetVisible(false)
	texts.Append(note)
	header.Append(texts)
	control.SetHExpand(false)
	header.Append(control)
	row.SetChild(header)

	headerRef, textsRef, controlRef := weakref.New(header), weakref.New(texts), weakref.New(control)
	rowRef, iconRef, noteRef := weakref.New(row), weakref.New(icon), weakref.New(note)
	hasSub := sub != nil
	var subRef weakref.Ref[*gtk.Label]
	if hasSub {
		subRef = weakref.New(sub)
	}
	narrowNow, warnNow := false, false
	// noteClasses gives the note the look of a subtitle in the current
	// form, coloured as a warning when it is one.
	noteClasses := func(note *gtk.Label) {
		for _, c := range []string{"subtitle", "dimmed", "caption", "warning"} {
			note.RemoveCSSClass(c)
		}
		switch {
		case warnNow:
			note.AddCSSClass("caption")
			note.AddCSSClass("warning")
		case narrowNow:
			note.AddCSSClass("dimmed")
			note.AddCSSClass("caption")
		default:
			note.AddCSSClass("subtitle")
		}
	}
	setNote := func(text string, warn bool) {
		warnNow = warn && text != ""
		noteRef.Do(func(note *gtk.Label) {
			note.SetLabel(text)
			note.SetVisible(text != "")
			noteClasses(note)
		})
		iconRef.Do(func(icon *gtk.Image) { icon.SetVisible(warnNow) })
		desc := subtitle
		if text != "" {
			desc = strings.TrimSpace(subtitle + "\n" + text)
		}
		rowRef.Do(func(row *adw.PreferencesRow) {
			if desc == "" {
				row.ResetProperty(gtk.AccessiblePropertyDescription)
				return
			}
			row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(desc)})
		})
	}
	return row, func(narrow bool) {
		narrowNow = narrow
		noteRef.Do(noteClasses)
		// Wide, the style classes of an action row's parts give the
		// row its look; narrow, the row's own spacing.
		classes := func(w *gtk.Widget, wide, narrowClasses []string) {
			for _, c := range wide {
				if narrow {
					w.RemoveCSSClass(c)
				} else {
					w.AddCSSClass(c)
				}
			}
			for _, c := range narrowClasses {
				if narrow {
					w.AddCSSClass(c)
				} else {
					w.RemoveCSSClass(c)
				}
			}
		}
		margin, spacing, orientation := 0, 0, gtk.OrientationHorizontal
		if narrow {
			margin, spacing, orientation = 8, 6, gtk.OrientationVertical
		}
		headerRef.Do(func(header *gtk.Box) {
			classes(&header.Widget, []string{"header"}, nil)
			header.SetOrientation(orientation)
			header.SetSpacing(spacing)
			header.SetMarginTop(margin)
			header.SetMarginBottom(margin)
			header.SetMarginStart(margin * 3 / 2)
			header.SetMarginEnd(margin * 3 / 2)
		})
		textsRef.Do(func(texts *gtk.Box) {
			classes(&texts.Widget, []string{"title"}, nil)
			texts.SetSpacing(spacing)
		})
		if hasSub {
			subRef.Do(func(sub *gtk.Label) {
				classes(&sub.Widget, []string{"subtitle"}, []string{"dimmed", "caption"})
			})
		}
		controlRef.Do(func(control *gtk.Box) {
			for c := control.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				gtk.BaseWidget(c).SetHExpand(narrow)
			}
		})
	}, setNote
}

// namedIconButton is a button with an icon, named text for screen readers
// and as its tooltip.
func namedIconButton(icon, text string) *gtk.Button {
	b := gtk.NewButtonFromIconName(icon)
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(text)
	b.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
	return b
}

// stateSwitch is a linked Inherit / Allow / Deny toggle group; the
// returned function switches it (and so calls set) from elsewhere.
func stateSwitch(st permState, set func(permState)) (*gtk.Box, func(permState)) {
	buttons := map[permState]weakref.Ref[*gtk.ToggleButton]{}
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.AddCSSClass("linked")
	box.SetVAlign(gtk.AlignCenter)
	var first *gtk.ToggleButton
	for _, o := range []struct {
		st    permState
		label string
		class string
	}{
		// TRANSLATORS: Inherit, Allow, Deny: the three states of one permission in an ACL rule.
		{permInherit, i18n.Tr("Inherit"), ""},
		{permAllow, i18n.Tr("Allow"), "success"},
		{permDeny, i18n.Tr("Deny"), "error"},
	} {
		b := gtk.NewToggleButtonWithLabel(o.label)
		b.AddCSSClass("small-toggle")
		if first == nil {
			first = b
		} else {
			b.SetGroup(first)
		}
		b.SetActive(o.st == st)
		if o.class != "" && o.st == st {
			b.AddCSSClass(o.class)
		}
		ost, class := o.st, o.class
		self := weakref.New(b)
		buttons[ost] = self
		b.ConnectToggled(func() {
			b, ok := self.Get()
			if !ok {
				return
			}
			if class != "" {
				if b.Active() {
					b.AddCSSClass(class)
				} else {
					b.RemoveCSSClass(class)
				}
			}
			if b.Active() {
				set(ost)
			}
		})
		box.Append(b)
	}
	return box, func(st permState) {
		buttons[st].Do(func(b *gtk.ToggleButton) { b.SetActive(true) })
	}
}

// addRuleRows are the rows at the end of the rule list that add a rule
// for a group or for a registered user; each opens a popover to choose
// from.
func (p *permsPage) addRuleRows() (group, user *adw.ButtonRow) {
	ws := p.self
	group = popoverRow("list-add-symbolic", i18n.Tr("Add Group Rule"), func() *gtk.Popover {
		if p := ws.Value(); p != nil {
			return p.groupRulePopover()
		}
		return nil
	})
	// TRANSLATORS: Row at the end of a channel's rules: adds a rule for one registered user.
	user = popoverRow("avatar-default-symbolic", i18n.Tr("Add User Rule"), func() *gtk.Popover {
		return userPickerPopover(
			func() map[uint32]string {
				if p := ws.Value(); p != nil {
					return p.w.users
				}
				return nil
			}, nil,
			func(id uint32, name string) {
				if p := ws.Value(); p != nil {
					p.addRule(bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, UserID: id, UserName: name})
				}
			})
	})
	return group, user
}

// popoverRow is a button row that opens the popover made by popover on
// itself (rowmenu.PopoverAt); screen readers learn that it opens one.
func popoverRow(icon, title string, popover func() *gtk.Popover) *adw.ButtonRow {
	row := adw.NewButtonRow()
	row.SetTitle(title)
	row.SetStartIconName(icon)
	row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyHasPopup},
		[]coreglib.Value{*coreglib.NewValue(true)})
	self := weakref.New(row)
	row.ConnectActivated(func() {
		self.Do(func(row *adw.ButtonRow) {
			if pop := popover(); pop != nil {
				rowmenu.PopoverAt(row, pop)
			}
		})
	})
	return row
}

// groupRulePopover offers the channel's groups for a new rule.
func (p *permsPage) groupRulePopover() *gtk.Popover {
	names := groupNames(p.w.groups)
	groups := gtk.NewDropDownFromStrings(names)
	add := gtk.NewButtonWithLabel(i18n.Tr("Add"))
	add.AddCSSClass("suggested-action")
	choice := gtk.NewBox(gtk.OrientationHorizontal, 6)
	choice.Append(groups)
	choice.Append(add)
	heading := gtk.NewLabel(i18n.Tr("Rule for a group"))
	heading.SetXAlign(0)
	heading.AddCSSClass("heading")
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.Append(heading)
	box.Append(choice)
	pop := gtk.NewPopover()
	pop.SetChild(box)
	// The button's closure reaches the drop-down and the popover (its
	// ancestors' children) only weakly.
	groupsRef, popRef := weakref.New(groups), weakref.New(pop)
	add.ConnectClicked(p.on(func(p *permsPage) {
		groups, ok := groupsRef.Get()
		if !ok {
			return
		}
		sel := int(groups.Selected())
		if sel < 0 || sel >= len(names) {
			return
		}
		popRef.Do(func(pop *gtk.Popover) { pop.Popdown() })
		p.addRule(bus.ACLRuleInfo{AppliesCurrent: true, AppliesChildren: true, GroupName: names[sel]})
	}))
	return pop
}

func (p *permsPage) addRule(r bus.ACLRuleInfo) {
	// Before the rule that closes the channel for the password, so the
	// password keeps the last word on entering it.
	at := len(p.w.ownRules)
	if pw := findPassword(p.w.ownRules); pw.token >= 0 {
		at = pw.start()
	}
	p.w.ownRules = slices.Insert(p.w.ownRules, at, r)
	p.expanded = map[int]bool{at: true}
	p.w.dirty = true
	p.render()
}
