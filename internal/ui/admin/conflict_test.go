package admin

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// Only what an ACL write replaces counts as changed elsewhere.
func TestACLChanged(t *testing.T) {
	user := bus.ACLRuleInfo{AppliesCurrent: true, UserID: 7, UserName: "Ola", Granted: permEnter}
	inherited := bus.ACLRuleInfo{AppliesCurrent: true, Inherited: true, GroupName: "all", Granted: permEnter}
	group := bus.ACLGroupInfo{Name: "mods", InheritUsers: true, Inheritable: true,
		UsersAdd: []bus.ACLUserInfo{{UserID: 3}, {UserID: 4}}}
	fromParent := bus.ACLGroupInfo{Name: "admin", Inherited: true, InheritUsers: true, Inheritable: true,
		UsersInherited: []bus.ACLUserInfo{{UserID: 1}}}
	base := func() *bus.ACLFetched {
		return &bus.ACLFetched{ChannelID: 5, Inherits: true,
			Rules:  []bus.ACLRuleInfo{inherited, ownRule, user},
			Groups: []bus.ACLGroupInfo{fromParent, group}}
	}
	for _, tc := range []struct {
		name   string
		change func(a *bus.ACLFetched)
		want   bool
	}{
		{"nothing", func(*bus.ACLFetched) {}, false},
		{"inherits", func(a *bus.ACLFetched) { a.Inherits = false }, true},
		{"own rule", func(a *bus.ACLFetched) { a.Rules[1].Granted |= permListen }, true},
		{"own rule added", func(a *bus.ACLFetched) { a.Rules = append(a.Rules, denySubs) }, true},
		{"own rules reordered", func(a *bus.ACLFetched) { a.Rules[1], a.Rules[2] = a.Rules[2], a.Rules[1] }, true},
		{"inherited rule", func(a *bus.ACLFetched) { a.Rules[0].Granted |= permListen }, false},
		{"user renamed", func(a *bus.ACLFetched) { a.Rules[2].UserName = "Ola2" }, false},
		{"member added", func(a *bus.ACLFetched) {
			a.Groups[1].UsersAdd = append(slices.Clone(a.Groups[1].UsersAdd), bus.ACLUserInfo{UserID: 9})
		}, true},
		{"members in other order", func(a *bus.ACLFetched) {
			a.Groups[1].UsersAdd = []bus.ACLUserInfo{{UserID: 4}, {UserID: 3}}
		}, false},
		{"member removed here", func(a *bus.ACLFetched) {
			a.Groups[0].UsersRemove = []bus.ACLUserInfo{{UserID: 1}}
		}, true},
		{"parent's members", func(a *bus.ACLFetched) {
			a.Groups[0].UsersInherited = append(slices.Clone(a.Groups[0].UsersInherited), bus.ACLUserInfo{UserID: 2})
		}, false},
		{"group flag", func(a *bus.ACLFetched) { a.Groups[1].Inheritable = false }, true},
		{"group added", func(a *bus.ACLFetched) { a.Groups = append(a.Groups, bus.ACLGroupInfo{Name: "new"}) }, true},
	} {
		now := base()
		tc.change(now)
		if got := aclChanged(base(), now); got != tc.want {
			t.Errorf("%s: changed %v, want %v", tc.name, got, tc.want)
		}
	}
}

// conflictEditor is a channel editor opened on the ACL opened; the
// server answers every new request with *server (under mu) and the test
// sees the writes, the channel edits and how often the ACL was asked for.
type conflictEditor struct {
	e      *channelEditor
	d      *adw.Dialog
	b      *bus.Bus
	mu     sync.Mutex
	server bus.ACLFetched
	deny   bool // the server refuses the next request
	hold   bool // the server does not answer (the test does)
	saves  []bus.ACLSaveRequested
	edits  []bus.ChannelEditRequested
	asked  int
}

func newConflictEditor(t *testing.T, opened bus.ACLFetched) *conflictEditor {
	t.Helper()
	win := testWindow(t)
	c := &conflictEditor{b: bus.New(nil), server: opened}
	t.Cleanup(c.b.Close)
	c.b.Emit(bus.Connected{
		SelfSession: 1, ChannelListeners: true, Channels: []bus.ChannelInfo{{ID: opened.ChannelID, Name: "Lobby"}},
	})
	for deadline := time.Now().Add(2 * time.Second); c.b.State().Connection != bus.StateConnected; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
	}
	t.Cleanup(bus.Subscribe(c.b, func(ev bus.ACLSaveRequested) { c.mu.Lock(); c.saves = append(c.saves, ev); c.mu.Unlock() }))
	t.Cleanup(bus.Subscribe(c.b, func(ev bus.ChannelEditRequested) { c.mu.Lock(); c.edits = append(c.edits, ev); c.mu.Unlock() }))
	t.Cleanup(bus.Subscribe(c.b, func(ev bus.ACLRequested) {
		c.mu.Lock()
		c.asked++
		asked, deny, hold, now := c.asked, c.deny, c.hold, c.server
		c.mu.Unlock()
		switch {
		case asked > 1 && hold:
		case asked == 1:
			c.b.Emit(opened) // the request of the opening dialog
		case deny:
			c.b.Emit(bus.PermissionDenied{})
		default:
			c.b.Emit(now)
		}
	}))
	onMain(func() {
		c.e, c.d = newChannelEditor(c.b, bus.ChannelInfo{ID: opened.ChannelID, Name: "Lobby"}, PagePermissions)
		c.d.Present(win)
	})
	waitFor(t, "the ACL to load", func() bool { return c.e.work != nil })
	t.Cleanup(func() {
		onMain(func() {
			if c.e.conflict != nil {
				c.e.conflict.ForceClose()
			}
			if c.d.Parent() != nil {
				c.d.ForceClose()
			}
		})
	})
	return c
}

// sent waits for what the bus delivers and returns the writes and edits.
func (c *conflictEditor) sent(t *testing.T) ([]bus.ACLSaveRequested, []bus.ChannelEditRequested, int) {
	t.Helper()
	waitFor(t, "the check before writing", func() bool { return !c.e.checking })
	time.Sleep(200 * time.Millisecond)
	onMain(func() {})
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.saves), slices.Clone(c.edits), c.asked
}

// peek returns what was sent so far, without waiting.
func (c *conflictEditor) peek() ([]bus.ACLSaveRequested, []bus.ChannelEditRequested, int) {
	onMain(func() {})
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.saves), slices.Clone(c.edits), c.asked
}

// change edits a permission and the name, as on the pages, and clicks Save.
func (c *conflictEditor) changeAndSave() {
	onMain(func() {
		c.e.work.ownRules[0].Granted |= permListen
		c.e.work.dirty = true
		c.e.name.SetText("Lobby 2")
		c.e.saveBtn.Emit("clicked")
	})
}

func (c *conflictEditor) open() bool {
	var open bool
	onMain(func() { open = c.d.Parent() != nil })
	return open
}

var openedACL = bus.ACLFetched{ChannelID: 5, Inherits: true, Rules: []bus.ACLRuleInfo{ownRule}}

// Unchanged on the server: saving asks it once more and then writes, with
// no question, and closes.
func TestGTKSaveUnchangedPermissions(t *testing.T) {
	needGTK(t)
	c := newConflictEditor(t, openedACL)
	c.changeAndSave()
	waitFor(t, "the dialog to close", func() bool { return c.d.Parent() == nil })
	saves, edits, asked := c.sent(t)
	if asked != 2 || len(saves) != 1 || len(edits) != 1 {
		t.Fatalf("asked %d times, %d writes, %d edits; want 2, 1, 1", asked, len(saves), len(edits))
	}
	if c.e.conflict != nil {
		t.Error("a question was shown")
	}
}

// Without a change to the permissions nothing is asked and no ACL written.
func TestGTKSaveWithoutPermissionChangeAsksNothing(t *testing.T) {
	needGTK(t)
	c := newConflictEditor(t, openedACL)
	onMain(func() {
		c.e.name.SetText("Lobby 2")
		c.e.saveBtn.Emit("clicked")
	})
	saves, edits, asked := c.sent(t)
	if asked != 1 || len(saves) != 0 || len(edits) != 1 || c.open() {
		t.Fatalf("asked %d times, %d writes, %d edits, open %v; want 1, 0, 1, closed", asked, len(saves), len(edits), c.open())
	}
}

// otherWrote is the server's ACL after someone else added a rule.
func otherWrote() bus.ACLFetched {
	now := openedACL
	now.Rules = []bus.ACLRuleInfo{ownRule, denySubs}
	return now
}

// waitQuestion waits for the question and returns it.
func (c *conflictEditor) waitQuestion(t *testing.T) *adw.AlertDialog {
	t.Helper()
	var q *adw.AlertDialog
	waitFor(t, "the question", func() bool {
		q = c.e.conflict
		return q != nil && q.Parent() != nil
	})
	return q
}

// Changed elsewhere: the question offers Keep Editing (default and
// Escape), Reload and Save Anyway (destructive); nothing is sent while it
// is open, and Save is usable again.
func TestGTKChangedElsewhereAsks(t *testing.T) {
	needGTK(t)
	c := newConflictEditor(t, openedACL)
	c.mu.Lock()
	c.server = otherWrote()
	c.mu.Unlock()
	c.changeAndSave()
	q := c.waitQuestion(t)
	onMain(func() {
		if q.Heading() != "The Permissions Were Changed Elsewhere Meanwhile" {
			t.Errorf("heading %q", q.Heading())
		}
		for id, label := range map[string]string{"keep": "_Keep Editing", "reload": "_Reload", "save": "_Save Anyway"} {
			if got := q.ResponseLabel(id); got != label {
				t.Errorf("response %s: %q, want %q", id, got, label)
			}
		}
		if q.DefaultResponse() != "keep" || q.CloseResponse() != "keep" {
			t.Errorf("default %q, close %q; want keep for both", q.DefaultResponse(), q.CloseResponse())
		}
		if q.ResponseAppearance("save") != adw.ResponseDestructive {
			t.Error("Save Anyway is not marked destructive")
		}
		if !c.e.saveBtn.Sensitive() {
			t.Error("Save stays greyed out")
		}
	})
	saves, edits, _ := c.sent(t)
	if len(saves) != 0 || len(edits) != 0 {
		t.Fatalf("sent %d writes, %d edits before an answer", len(saves), len(edits))
	}
}

// Keep Editing (Escape) closes only the question: every input stays,
// nothing is sent; saving again asks again.
func TestGTKKeepEditingKeepsTheInput(t *testing.T) {
	needGTK(t)
	c := newConflictEditor(t, openedACL)
	c.mu.Lock()
	c.server = otherWrote()
	c.mu.Unlock()
	c.changeAndSave()
	q := c.waitQuestion(t)
	onMain(func() {
		c.e.password.SetText("")
		q.Close() // what Escape does
	})
	waitFor(t, "the question to close", func() bool { return q.Parent() == nil })
	onMain(func() {
		if c.e.name.Text() != "Lobby 2" || c.e.password.Text() != "" || c.e.work.ownRules[0].Granted&permListen == 0 || !c.e.work.dirty {
			t.Errorf("input lost: name %q, password %q, rule %+v, dirty %v", c.e.name.Text(), c.e.password.Text(), c.e.work.ownRules[0], c.e.work.dirty)
		}
	})
	saves, edits, _ := c.sent(t)
	if len(saves) != 0 || len(edits) != 0 || !c.open() {
		t.Fatalf("%d writes, %d edits, open %v; want nothing sent and the dialog open", len(saves), len(edits), c.open())
	}
	onMain(func() { c.e.saveBtn.Emit("clicked") })
	c.waitQuestion(t)
}

// Save Anyway writes the own state over the other change and closes.
func TestGTKSaveAnywayWrites(t *testing.T) {
	needGTK(t)
	c := newConflictEditor(t, openedACL)
	c.mu.Lock()
	c.server = otherWrote()
	c.mu.Unlock()
	c.changeAndSave()
	q := c.waitQuestion(t)
	onMain(func() {
		if b := findButton(q, "_Save Anyway"); b != nil {
			b.Emit("clicked")
		} else {
			t.Error("no Save Anyway button")
		}
	})
	waitFor(t, "the dialog to close", func() bool { return c.d.Parent() == nil })
	saves, edits, _ := c.sent(t)
	mine := ownRule
	mine.Granted |= permListen
	if len(saves) != 1 || !slices.Equal(saves[0].Rules, []bus.ACLRuleInfo{mine}) || len(edits) != 1 {
		t.Fatalf("writes %+v, %d edits; want the own rules once and the name", saves, len(edits))
	}
}

// Reload shows the new state and drops the changes to the permissions
// (the password field and a pending "Protect" too, with the hint about
// the older password form), keeps the rest and the dialog; saving then
// writes no ACL.
func TestGTKReloadShowsTheNewState(t *testing.T) {
	needGTK(t)
	opened := openedACL
	opened.Rules = append([]bus.ACLRuleInfo{ownRule}, pair("alt", permEnter)...) // Murmel's oldest form: hint
	c := newConflictEditor(t, opened)
	now := opened
	now.Rules = append([]bus.ACLRuleInfo{ownRule, denySubs}, pair("neu", permPassword)...)
	c.mu.Lock()
	c.server = now
	c.mu.Unlock()
	onMain(func() {
		if !c.e.pwHint.Visible() {
			t.Error("no hint for the older password form")
		}
		c.e.pwProtect.Emit("clicked")
		c.e.password.SetText("mein")
	})
	c.changeAndSave()
	q := c.waitQuestion(t)
	onMain(func() {
		if b := findButton(q, "_Reload"); b != nil {
			b.Emit("clicked")
		} else {
			t.Error("no Reload button")
		}
	})
	waitFor(t, "the question to close", func() bool { return q.Parent() == nil })
	onMain(func() {
		if c.e.work.dirty || !slices.Equal(c.e.work.ownRules, now.Rules) {
			t.Errorf("after reload: dirty %v, rules %+v", c.e.work.dirty, c.e.work.ownRules)
		}
		if c.e.password.Text() != "neu" || c.e.name.Text() != "Lobby 2" {
			t.Errorf("password %q, name %q; want the new password and the own name", c.e.password.Text(), c.e.name.Text())
		}
		if c.e.pwHint.Visible() || c.e.pwDone.Visible() || c.e.protectPW {
			t.Errorf("after reload: hint %v, note %v, protect %v; the new state needs none", c.e.pwHint.Visible(), c.e.pwDone.Visible(), c.e.protectPW)
		}
		if gtk.TestAccessibleHasProperty(c.e.password, gtk.AccessiblePropertyDescription) {
			t.Error("the password field still describes the old hint")
		}
		c.e.saveBtn.Emit("clicked")
	})
	waitFor(t, "the dialog to close", func() bool { return c.d.Parent() == nil })
	saves, edits, _ := c.sent(t)
	if len(saves) != 0 || len(edits) != 1 {
		t.Fatalf("%d writes, %d edits after reload; want only the name", len(saves), len(edits))
	}
}

// When the server no longer shows the ACL, saving goes ahead as before.
func TestGTKSaveWhenTheCheckIsRefused(t *testing.T) {
	needGTK(t)
	c := newConflictEditor(t, openedACL)
	c.mu.Lock()
	c.deny = true
	c.mu.Unlock()
	c.changeAndSave()
	waitFor(t, "the dialog to close", func() bool { return c.d.Parent() == nil })
	saves, edits, _ := c.sent(t)
	if len(saves) != 1 || len(edits) != 1 || c.e.conflict != nil {
		t.Fatalf("%d writes, %d edits, question %v; want both sent, no question", len(saves), len(edits), c.e.conflict != nil)
	}
}

// While the server has not answered, Save is greyed out and nothing is
// sent; the answer saves.
func TestGTKSaveWaitsForTheServer(t *testing.T) {
	needGTK(t)
	c := newConflictEditor(t, openedACL)
	c.mu.Lock()
	c.hold = true
	c.mu.Unlock()
	c.changeAndSave()
	waitFor(t, "the request", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.asked == 2 })
	onMain(func() {
		if c.e.saveBtn.Sensitive() {
			t.Error("Save can be clicked again while the server is asked")
		}
	})
	if saves, edits, _ := c.peek(); len(saves) != 0 || len(edits) != 0 {
		t.Fatalf("sent %d writes, %d edits before the answer", len(saves), len(edits))
	}
	c.b.Emit(openedACL)
	waitFor(t, "the dialog to close", func() bool { return c.d.Parent() == nil })
	if saves, edits, _ := c.sent(t); len(saves) != 1 || len(edits) != 1 {
		t.Fatalf("%d writes, %d edits after the answer; want 1, 1", len(saves), len(edits))
	}
}

// After a reload the hint about Murmel's oldest password form follows
// the new state: gone when the server now has the official form.
func TestGTKReloadHidesTheOldHint(t *testing.T) {
	needGTK(t)
	opened := openedACL
	opened.Rules = append([]bus.ACLRuleInfo{ownRule}, pair("alt", permEnter)...)
	c := newConflictEditor(t, opened)
	now := opened
	now.Rules = append([]bus.ACLRuleInfo{ownRule}, pair("neu", permPassword)...)
	c.mu.Lock()
	c.server = now
	c.mu.Unlock()
	onMain(func() {
		if !c.e.pwHint.Visible() {
			t.Error("no hint for the older password form")
		}
	})
	c.changeAndSave()
	q := c.waitQuestion(t)
	onMain(func() {
		if b := findButton(q, "_Reload"); b != nil {
			b.Emit("clicked")
		} else {
			t.Error("no Reload button")
		}
	})
	waitFor(t, "the question to close", func() bool { return q.Parent() == nil })
	onMain(func() {
		if c.e.pwHint.Visible() {
			t.Error("the hint stays although the server has the official form now")
		}
	})
}
