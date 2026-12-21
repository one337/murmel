package admin

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// listed are the titles of all rows in the channel's own rules, in order:
// the rules and the rows that add one.
func listed(e *channelEditor) (titles []string) {
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			switch x := c.(type) {
			case *adw.ExpanderRow:
				titles = append(titles, x.Title())
				continue
			case *adw.ButtonRow:
				titles = append(titles, "+ "+x.Title())
				continue
			}
			walk(c)
		}
	}
	walk(e.permsBox)
	return titles
}

const (
	rowWithout  = "Everyone without the password"
	rowWith     = "With the password"
	rowAddGroup = "+ Add Group Rule"
	rowAddUser  = "+ Add User Rule"
)

// buttonRow is the button row with this title inside w.
func buttonRow(w gtk.Widgetter, title string) *adw.ButtonRow {
	for _, r := range buttonRows(w) {
		if r.Title() == title {
			return r
		}
	}
	return nil
}

// The rows that add a rule stand where it goes: before the password's
// rules, else at the end. The page follows the password as it is typed.
func TestGTKPasswordRulesInTheList(t *testing.T) {
	needGTK(t)
	p := pair("pw", permPassword)
	e, _, saves := passwordEditor(t, []bus.ACLRuleInfo{ownRule, p[0], p[1], denyMove}, true)
	onMain(func() {
		if got, want := listed(e), []string{"@auth", rowAddGroup, rowAddUser, rowWithout, rowWith, "@all"}; !slices.Equal(got, want) {
			t.Errorf("with a password: %v", got)
		}
		e.password.SetText("")
		if got, want := listed(e), []string{"@auth", "@all", rowAddGroup, rowAddUser}; !slices.Equal(got, want) {
			t.Errorf("password removed: %v", got)
		}
		e.password.SetText("neu")
		if got, want := listed(e), []string{"@auth", rowAddGroup, rowAddUser, rowWithout, rowWith, "@all"}; !slices.Equal(got, want) {
			t.Errorf("password changed: %v", got)
		}
		e.password.SetText("pw")
		e.save()
	})
	if got := saves(); len(got) != 0 {
		t.Errorf("looking wrote %+v", got)
	}

	e, _, _ = passwordEditor(t, []bus.ACLRuleInfo{ownRule}, true)
	onMain(func() {
		e.password.SetText("neu")
		if got, want := listed(e), []string{"@auth", rowAddGroup, rowAddUser, rowWithout, rowWith}; !slices.Equal(got, want) {
			t.Errorf("new password: %v", got)
		}
		if buttonRow(ruleNamed(e, rowWith), "Edit Both as Normal Rules") != nil {
			t.Error("rules that are not saved yet can be edited")
		}
	})
}

// From a password rule, one row leads to the password; the other lists both
// rules as ordinary ones that can be changed, and nothing is written for it.
func TestGTKPasswordRuleActions(t *testing.T) {
	needGTK(t)
	p := pair("pw", permPassword)
	e, _, saves := passwordEditor(t, []bus.ACLRuleInfo{ownRule, p[0], p[1]}, true)
	onMain(func() {
		e.stack.SetVisibleChildName(PagePermissions)
		buttonRow(ruleNamed(e, rowWithout), "Change Password").Emit("activated")
		if got := e.stack.VisibleChildName(); got != PageGeneral {
			t.Errorf("Change Password shows page %q", got)
		}
		if f := e.password.Root().Focus(); f == nil || !gtk.BaseWidget(f).IsAncestor(e.password) {
			t.Errorf("the focus is not in the password field but on %v", f)
		}
		if ruleNamed(e, "@#pw") != nil {
			t.Error("the password rule is listed as an ordinary one")
		}
		e.stack.SetVisibleChildName(PagePermissions)
		buttonRow(ruleNamed(e, rowWith), "Edit Both as Normal Rules").Emit("activated")
		if got, want := listed(e), []string{"@auth", rowAddGroup, rowAddUser, "@all", "@#pw"}; !slices.Equal(got, want) {
			t.Errorf("as ordinary rules: %v", got)
		}
		e.save()
	})
	if got := saves(); len(got) != 0 {
		t.Errorf("listing them as ordinary rules wrote %+v", got)
	}

	e, _, saves = passwordEditor(t, p, true)
	onMain(func() {
		buttonRow(ruleNamed(e, rowWith), "Edit Both as Normal Rules").Emit("activated")
		buttonWithTooltip(ruleNamed(e, "@all"), "Delete rule").Emit("clicked")
		e.save()
	})
	if got := saves(); len(got) != 1 || !slices.Equal(got[0].Rules, p[1:]) {
		t.Errorf("deleting one of them saved %+v", got)
	}
}

// Rules before the password say what needs it, rules after it that they
// hold without it; neither is a warning. A warning stays where a permission
// really has no effect.
func TestGTKNotesAtRules(t *testing.T) {
	needGTK(t)
	p := pair("pw", permPassword)
	look := func(e *channelEditor, title string) (subtitle string, info, warn bool) {
		exp := ruleNamed(e, title)
		var walk func(w gtk.Widgetter)
		walk = func(w gtk.Widgetter) {
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				if _, ok := c.(*adw.PreferencesRow); ok {
					continue
				}
				if img, ok := c.(*gtk.Image); ok && img.Visible() {
					info = info || img.IconName() == "dialog-information-symbolic"
				}
				walk(c)
			}
		}
		walk(exp)
		img := headerWarning(e, title)
		warn = img != nil && img.Visible()
		_, sub, _ := strings.Cut(exp.Subtitle(), "\n")
		return sub, info, warn
	}
	auth, friends := groupRule("auth", permEnter|pSpeak, 0), groupRule("friends", pTraverse|permEnter, 0)
	listen := groupRule("in", permListen, 0)
	e, _, _ := passwordEditor(t, []bus.ACLRuleInfo{auth, p[0], p[1], friends, listen}, true)
	onMain(func() {
		for title, want := range map[string]struct {
			sub        string
			info, warn bool
		}{
			"@auth":    {"Before the password: Enter, Speak only with the password", true, false},
			"@friends": {"After the password: applies without it too", true, false},
			"@in":      {"", false, false},
		} {
			sub, info, warn := look(e, title)
			if sub != want.sub || info != want.info || warn != want.warn {
				t.Errorf("%s: %q, light bulb %v, warning %v", title, sub, info, warn)
			}
		}
		note, warn, icon, desc := noteOf(rowTitled(ruleNamed(e, "@auth"), "Enter"))
		if note != "Applies here only with the password" || warn || icon || !desc {
			t.Errorf("at the permission: %q, warning %v %v, description %v", note, warn, icon, desc)
		}
		if note, _, _, _ := noteOf(rowTitled(ruleNamed(e, "@auth"), "Move")); note != "" {
			t.Errorf("at a permission the rule leaves alone: %q", note)
		}
		// The note follows the toggles.
		_, toggles := switchState(rowTitled(ruleNamed(e, "@auth"), "Speak"))
		toggles[permInherit].SetActive(true)
		if got := ruleNamed(e, "@auth").Subtitle(); got != "Allows Enter\nBefore the password: Enter only with the password" {
			t.Errorf("after Inherit at Speak: %q", got)
		}
		e.password.SetText("")
		if sub, info, warn := look(e, "@auth"); sub != "" || info || warn {
			t.Errorf("without the password: %q, light bulb %v, warning %v", sub, info, warn)
		}
	})

	// With no rule after it that may lift it, Listen after the password has
	// surely no effect without it.
	e, _, _ = passwordEditor(t, []bus.ACLRuleInfo{p[0], p[1], listen}, true)
	onMain(func() {
		if sub, info, warn := look(e, "@in"); sub != "" || info || !warn {
			t.Errorf("Listen after the password: %q, light bulb %v, warning %v", sub, info, warn)
		}
	})

	// With Write from a parent channel, a rule for the same group keeps
	// everything but Speak and Whisper.
	e, _, _ = passwordEditor(t, []bus.ACLRuleInfo{
		{Inherited: true, AppliesCurrent: true, AppliesChildren: true, GroupName: "admin", Granted: pWrite},
		groupRule("admin", permEnter|pSpeak, 0), p[0], p[1],
	}, true)
	onMain(func() {
		e.work.inherits = true
		e.perms.render()
		if sub, _, warn := look(e, "@admin"); sub != "Before the password: Speak only with the password" || warn {
			t.Errorf("@admin with Write: %q, warning %v", sub, warn)
		}
	})
}

// The General page says what is up in a channel without a working password,
// and Show goes to the rule in question.
func TestGTKAccessNotes(t *testing.T) {
	needGTK(t)
	p, older := pair("pw", permPassword), pair("pw", permPassword&^pTraverse)
	const start = "Those who do not know the password cannot enter the channel"
	for _, c := range []struct {
		name   string
		rules  []bus.ACLRuleInfo
		text   string // how the text goes on
		note   string // "" for none
		warn   bool
		admins string
		focus  string // the rule Show goes to
	}{
		{"open", []bus.ACLRuleInfo{ownRule}, ", listen in", "", false, "", ""},
		{"password", p, ", listen in", "", false, "can enter without the password, but cannot speak there at first", ""},
		{"password without Traverse", older, ". Its sub-channels stay within reach. If they are moved into it anyway, they cannot speak", "", false, "can enter without the password, but cannot speak there at first", ""},
		{"password, only Enter", pair("pw", permEnter), ". Its sub-channels stay within reach. If they are moved into it anyway, they can speak", "", false, "can enter without the password", ""},
		{"password, a form of its own", []bus.ACLRuleInfo{groupRule("all", 0, permEnter|pSpeak), p[1]}, ". Leave it empty", "", false, "can enter without the password, but cannot speak there at first", ""},
		{"closed", []bus.ACLRuleInfo{ownRule, p[0]}, ", listen in", "No password set, but the channel is closed anyway", false, "", "@all"},
		{"useless", []bus.ACLRuleInfo{p[1], p[0]}, ", listen in", "There is a password rule, but it has no effect", true, "", "@all"},
		{"nothing closed", []bus.ACLRuleInfo{ownRule, p[1]}, ", listen in", "There is a password rule, but nothing is closed", true, "", "@#pw"},
	} {
		e, _, _ := passwordEditor(t, c.rules, false)
		onMain(func() {
			if got := e.accessGroup.Description(); !strings.HasPrefix(got, start+c.text) || !strings.HasSuffix(got, " Leave it empty for a channel without a password.") {
				t.Errorf("%s: text %q", c.name, got)
			}
			if got := e.pwAdmins.Visible(); got != (c.admins != "") || got && e.pwAdmins.Subtitle() != c.admins {
				t.Errorf("%s: about those who may change the permissions: %v %q", c.name, got, e.pwAdmins.Subtitle())
			}
			if got := e.pwNote.Visible(); got != (c.note != "") || got && (e.pwNote.Title() != c.note || e.pwIcon.HasCSSClass("warning") != c.warn) {
				t.Errorf("%s: note %v %q", c.name, got, e.pwNote.Title())
			}
		})
		if c.focus == "" {
			continue
		}
		onMain(func() { e.pwShow.Emit("clicked") })
		waitFor(t, c.name+": the rule has the focus", func() bool {
			exp := ruleNamed(e, c.focus)
			f := exp.Root().Focus()
			win, _ := exp.Root().Cast().(interface{ FocusVisible() bool })
			return e.stack.VisibleChildName() == PagePermissions && win != nil && win.FocusVisible() && f != nil && gtk.BaseWidget(f).IsAncestor(exp)
		})
	}

	// The notes follow what is typed and changed.
	e, _, _ := passwordEditor(t, []bus.ACLRuleInfo{pair("", permEnter)[0]}, false)
	onMain(func() {
		e.password.SetText("neu")
		if e.pwNote.Visible() || !e.pwAdmins.Visible() {
			t.Error("a new password: the note is still there, or nothing about those who need none")
		}
		e.password.SetText("")
		buttonWithTooltip(ruleNamed(e, "@all"), "Delete rule").Emit("clicked")
		if e.pwNote.Visible() {
			t.Error("the closing rule is deleted, the note is still there")
		}
	})
}

// Inherited rules of a password say so, and name the channel they come from
// once a parent channel's rules show it. Only channels are asked whose
// rules the server shows; nothing is asked without such rules.
func TestGTKOriginOfAnInheritedPassword(t *testing.T) {
	needGTK(t)
	p := pair("pw", permPassword)
	inherited := slices.Clone(p)
	own := slices.Clone(p)
	for i := range p {
		inherited[i].Inherited, inherited[i].AppliesChildren, own[i].AppliesChildren = true, true, true
	}
	write := pWrite
	for _, c := range []struct {
		name   string
		perms  *int
		rules  []bus.ACLRuleInfo
		asked  []uint32
		origin string
	}{
		{"may see the parents", &write, inherited, []uint32{5, 4, 3}, "Channel password of “Drei”"},
		{"may not", nil, inherited, []uint32{5}, "Channel password of a parent channel"},
		{"nothing inherited", &write, p, []uint32{5}, ""},
	} {
		b := bus.New(nil)
		t.Cleanup(b.Close)
		b.Emit(bus.Connected{SelfSession: 1, Channels: []bus.ChannelInfo{
			{ID: 0, Name: "Root", Permissions: c.perms}, {ID: 3, Name: "Drei"}, {ID: 4, Name: "Vier", ParentID: 3}, {ID: 5, Name: "Fuenf", ParentID: 4},
		}})
		for deadline := time.Now().Add(2 * time.Second); b.State().Connection != bus.StateConnected; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("not connected")
			}
		}
		var mu sync.Mutex
		var asked []uint32
		t.Cleanup(bus.Subscribe(b, func(ev bus.ACLRequested) {
			mu.Lock()
			asked = append(asked, ev.ChannelID)
			mu.Unlock()
			answer := bus.ACLFetched{ChannelID: ev.ChannelID, Inherits: true}
			switch ev.ChannelID {
			case 5:
				answer.Rules = c.rules
			case 3:
				answer.Rules = own
			}
			b.Emit(answer)
		}))
		win := testWindow(t)
		var e *channelEditor
		var d *adw.Dialog
		onMain(func() {
			e, d = newChannelEditor(b, b.State().Channels[5], PagePermissions)
			d.Present(win)
		})
		waitFor(t, c.name+": the rules shown", func() bool { return e.work != nil })
		subtitle := func() (text string) {
			onMain(func() {
				for _, ref := range e.perms.inherited {
					ref.Do(func(r *adw.ActionRow) { text, _, _ = strings.Cut(r.Subtitle(), "\n") })
				}
			})
			return text
		}
		if c.origin != "" {
			if got := subtitle(); got != "Channel password of a parent channel" {
				t.Errorf("%s: at first %q", c.name, got)
			}
		}
		for deadline := time.Now().Add(5 * time.Second); len(c.asked) > 1 && subtitle() != c.origin && time.Now().Before(deadline); {
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep((parentAskDelayMs + 300) * time.Millisecond) // no more requests
		if got := subtitle(); got != c.origin {
			t.Errorf("%s: %q, want %q", c.name, got, c.origin)
		}
		mu.Lock()
		if !slices.Equal(asked, c.asked) {
			t.Errorf("%s: asked for the rules of %v, want %v", c.name, asked, c.asked)
		}
		mu.Unlock()
		onMain(func() { d.ForceClose() })
	}
}
