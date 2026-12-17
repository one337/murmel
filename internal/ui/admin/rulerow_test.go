package admin

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/leonelquinteros/gotext"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// german switches the texts to the German catalogue (the longest
// translation) for the rest of the test.
func german(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("msgfmt"); err != nil {
		t.Skip("msgfmt not installed")
	}
	lib, lang, dom := gotext.GetLibrary(), gotext.GetLanguage(), gotext.GetDomain()
	t.Cleanup(func() { gotext.Configure(lib, lang, dom) })
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "de", "LC_MESSAGES"), 0o755); err != nil {
		t.Fatal(err)
	}
	mo := filepath.Join(dir, "de", "LC_MESSAGES", "murmel.mo")
	if out, err := exec.Command("msgfmt", "--check", "-o", mo, "../../../po/de.po").CombinedOutput(); err != nil {
		t.Fatalf("msgfmt: %v\n%s", err, out)
	}
	gotext.Configure(dir, "de", "murmel")
}

// withOwnRules opens the channel editor in a window of the given width
// with two rules of the channel itself, the first one expanded, on a
// server that knows listening in (so Listen shows, with its subtitle).
func withOwnRules(t *testing.T, width int) (*channelEditor, *adw.Dialog, *adw.ExpanderRow) {
	t.Helper()
	e, d := editorOn(t, width, PagePermissions)
	e.b.Emit(bus.Connected{SelfSession: 1, ChannelListeners: true})
	for deadline := time.Now().Add(2 * time.Second); !e.b.State().ChannelListeners; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
	}
	onMain(func() {
		e.acl = &bus.ACLFetched{ChannelID: 5, Rules: []bus.ACLRuleInfo{
			{AppliesCurrent: true, AppliesChildren: true, GroupName: "all", Denied: int(gumble.PermissionListen)},
			{AppliesCurrent: true, GroupName: "auth", Granted: int(gumble.PermissionEnter)},
		}}
		e.aclLoaded()
	})
	var exp *adw.ExpanderRow
	waitFor(t, "the rules shown", func() bool {
		exp, _ = findType(e.permsBox, "AdwExpanderRow").(*adw.ExpanderRow)
		return exp != nil && exp.Mapped()
	})
	onMain(func() { exp.SetExpanded(true) })
	return e, d, exp
}

// buttonsIn returns the buttons below w with their tooltip as key.
func buttonsIn(w gtk.Widgetter) map[string]*gtk.Button {
	found := map[string]*gtk.Button{}
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if b, ok := c.(*gtk.Button); ok && b.TooltipText() != "" {
				found[b.TooltipText()] = b
			}
			walk(c)
		}
	}
	walk(w)
	return found
}

// In the narrowest window with German texts, the channel editor with an
// expanded rule is no wider than the dialog on any page, Save stays inside
// it, and every permission's name fits on one line above its three states.
func TestGTKChannelEditorRulesFitNarrow(t *testing.T) {
	needGTK(t)
	german(t)
	e, d, exp := withOwnRules(t, 360)
	waitFor(t, "the permission rows in their narrow form", func() bool {
		r, _ := permRow(exp, i18n.Tr("Enter"))
		return e.perms.narrow && r != nil && rowForm(r) == formNarrow
	})
	var rows []*adw.PreferencesRow
	waitFor(t, "the expanded rule laid out", func() bool {
		rows = nil
		var walk func(w gtk.Widgetter)
		walk = func(w gtk.Widgetter) {
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				if r, ok := c.(*adw.PreferencesRow); ok {
					rows = append(rows, r)
				}
				walk(c)
			}
		}
		walk(exp)
		return len(rows) > 5 && rows[len(rows)-1].Width() > 0
	})
	onMain(func() {
		for _, r := range rows {
			// The name stands in the title line, after the warning icon.
			texts := gtk.BaseWidget(r.Child()).FirstChild()
			titleLine := gtk.BaseWidget(texts).FirstChild()
			label, _ := gtk.BaseWidget(titleLine).LastChild().(*gtk.Label)
			if label == nil || !label.HasCSSClass("title") {
				t.Errorf("%q: no name above the states", r.Title())
				continue
			}
			if _, nat, _, _ := label.Measure(gtk.OrientationHorizontal, -1); nat > label.Width() {
				t.Errorf("%q needs %d px on one line, has %d", r.Title(), nat, label.Width())
			}
			if !gtk.TestAccessibleHasProperty(r, gtk.AccessiblePropertyLabel) {
				t.Errorf("%q: the row has no name for screen readers", r.Title())
			}
		}
	})
	for _, page := range []string{PageGeneral, PageDescription, PageGroups, PagePermissions} {
		onMain(func() { e.stack.SetVisibleChildName(page) })
		waitFor(t, page+" shown", func() bool { return e.stack.VisibleChildName() == page })
		onMain(func() {
			width := d.Width()
			if tv := findType(d, "AdwToolbarView"); tv != nil {
				if min, _, _, _ := gtk.BaseWidget(tv).Measure(gtk.OrientationHorizontal, -1); min > width {
					t.Errorf("%s: content needs %d px, the dialog is %d px", page, min, width)
				}
			}
			for _, b := range headerButtons(d) {
				if bounds, ok := b.ComputeBounds(d); !ok || int(bounds.X()+bounds.Width()) > width {
					t.Errorf("%s: header button %q %q not inside the dialog", page, b.Label(), b.IconName())
				}
			}
		})
	}
}

// A rule moves up and down with arrow buttons and is deleted with the
// trash button in its header; the buttons are named for screen readers.
func TestGTKRuleButtons(t *testing.T) {
	needGTK(t)
	e, _, exp := withOwnRules(t, 360)
	var up, down, del *gtk.Button
	waitFor(t, "the rule's buttons", func() bool {
		b := buttonsIn(exp)
		up, down, del = b[i18n.Tr("Move Up")], b[i18n.Tr("Move Down")], b[i18n.Tr("Delete rule")]
		return up != nil && down != nil && del != nil
	})
	onMain(func() {
		for _, c := range []struct {
			b    *gtk.Button
			icon string
		}{{up, "go-up-symbolic"}, {down, "go-down-symbolic"}, {del, "user-trash-symbolic"}} {
			if c.b.IconName() != c.icon || c.b.Label() != "" || !gtk.TestAccessibleHasProperty(c.b, gtk.AccessiblePropertyLabel) {
				t.Errorf("%q: icon %q, label %q, named %v", c.b.TooltipText(), c.b.IconName(), c.b.Label(),
					gtk.TestAccessibleHasProperty(c.b, gtk.AccessiblePropertyLabel))
			}
		}
		if up.Sensitive() || !down.Sensitive() {
			t.Errorf("first rule: up %v, down %v; want only down", up.Sensitive(), down.Sensitive())
		}
		// The trash button sits in the header, the arrows in the
		// expanded part.
		if inRevealer(del) || !inRevealer(up) {
			t.Errorf("delete in the expanded part %v, arrows %v; want header and expanded part", inRevealer(del), inRevealer(up))
		}
		down.Emit("clicked")
	})
	waitFor(t, "the rule moved down", func() bool { return e.work.ownRules[1].GroupName == "all" })
	var del2 *gtk.Button
	waitFor(t, "the moved rule's delete button", func() bool {
		var first *adw.ExpanderRow
		first, _ = findType(e.permsBox, "AdwExpanderRow").(*adw.ExpanderRow)
		if first == nil || first.Title() != "@auth" {
			return false
		}
		del2 = buttonsIn(first)[i18n.Tr("Delete rule")]
		return del2 != nil
	})
	onMain(func() { del2.Emit("clicked") })
	waitFor(t, "the rule deleted", func() bool {
		return len(e.work.ownRules) == 1 && e.work.ownRules[0].GroupName == "all" && e.work.dirty
	})
}

// Forms of a permission row, see rowForm.
const (
	formWide   = "wide"
	formNarrow = "narrow"
	formMixed  = "mixed"
)

// rowForm tells a permission row's form: narrow (states below the name,
// the row's own spacing), wide (states beside the name, the style classes
// of an action row's parts) or mixed.
func rowForm(r gtk.Widgetter) string {
	header, _ := r.(*adw.PreferencesRow).Child().(*gtk.Box)
	texts := gtk.BaseWidget(header.FirstChild())
	wide := []bool{header.Orientation() == gtk.OrientationHorizontal, header.HasCSSClass("header"), texts.HasCSSClass("title")}
	if sub, ok := texts.LastChild().(*gtk.Label); ok && !sub.HasCSSClass("title") {
		wide = append(wide, sub.HasCSSClass("subtitle"), !sub.HasCSSClass("caption"))
	}
	switch {
	case !slices.Contains(wide, false):
		return formWide
	case !slices.Contains(wide, true):
		return formNarrow
	}
	return formMixed
}

// rowLaidOut reports whether the states of row r stand below its name and
// fill the row's width (narrow) or beside it, after the layout.
func rowLaidOut(r gtk.Widgetter, narrow bool) bool {
	header := gtk.BaseWidget(r.(*adw.PreferencesRow).Child())
	texts, states := header.FirstChild(), gtk.BaseWidget(header.LastChild())
	tb, ok1 := gtk.BaseWidget(texts).ComputeBounds(header)
	first, ok2 := gtk.BaseWidget(states.FirstChild()).ComputeBounds(header)
	last, ok3 := gtk.BaseWidget(states.LastChild()).ComputeBounds(header)
	if !ok1 || !ok2 || !ok3 || last.Width() == 0 {
		return false
	}
	if narrow {
		return first.Y() >= tb.Y()+tb.Height() && last.X()+last.Width()-first.X() > tb.Width()*0.9
	}
	return first.X() >= tb.X()+tb.Width() && first.Y() < tb.Y()+tb.Height()
}

// dialogSheet reports whether f is the sheet that holds d's content.
// libadwaita moves the focus there when a dialog's breakpoint switches.
func dialogSheet(d *adw.Dialog, f gtk.Widgetter) bool {
	if f == nil || coreglib.BaseObject(f).TypeFromInstance().Name() != "AdwGizmo" {
		return false
	}
	for p := gtk.BaseWidget(f).Parent(); p != nil; p = gtk.BaseWidget(p).Parent() {
		if sameObject(p, d) {
			return true
		}
	}
	return false
}

// Wide, each permission keeps its states beside its name, narrow below
// it. A window that becomes wide or narrow while the dialog is open keeps
// the same rows and only lays them out anew: the focused state stays
// focused (unless libadwaita moves the focus to the dialog's sheet), the
// expanded rule expanded and the page scrolled.
func TestGTKRuleRowsFollowWidth(t *testing.T) {
	needGTK(t)
	e, d, exp := withOwnRules(t, 360)
	// The last permission of the expanded rule lies below the fold.
	perms := editorPerms(false, true)
	last := perms[len(perms)-1].name()
	var listen gtk.Widgetter
	onMain(func() { listen = rowTitled(exp, i18n.Tr("Listen")) })
	if listen == nil {
		t.Fatal("no Listen row")
	}
	var row gtk.Widgetter
	waitFor(t, "the narrow permission rows laid out", func() bool {
		row = rowTitled(exp, last)
		rev, _ := findType(exp, "GtkRevealer").(*gtk.Revealer)
		return row != nil && rowForm(row) == formNarrow && rowLaidOut(row, true) && rev != nil && rev.ChildRevealed()
	})
	var deny *gtk.ToggleButton
	var scroll *gtk.ScrolledWindow
	onMain(func() {
		_, toggles := switchState(row)
		deny = toggles[permDeny]
		root := gtk.BaseWidget(d).Root()
		root.SetFocus(nil)
		for steps := 1; steps <= 400 && !sameObject(root.Focus(), deny); steps++ {
			gtk.BaseWidget(root).ChildFocus(gtk.DirTabForward)
		}
		if !sameObject(root.Focus(), deny) {
			t.Fatalf("Tab never reached %q's Deny", last)
		}
		for p := gtk.BaseWidget(e.permsBox).Parent(); p != nil && scroll == nil; p = gtk.BaseWidget(p).Parent() {
			scroll, _ = p.(*gtk.ScrolledWindow)
		}
	})
	// shown reports whether deny lies in the scrolled page's visible part.
	shown := func() bool {
		b, ok := deny.ComputeBounds(scroll)
		return ok && b.Y() >= 0 && b.Y()+b.Height() <= float32(scroll.Height())
	}
	// The page scrolls as with its scroll bar until the focused state is
	// in view.
	onMain(func() {
		b, _ := deny.ComputeBounds(scroll)
		adj := scroll.VAdjustment()
		adj.SetValue(adj.Value() + float64(b.Y()+b.Height()) - adj.PageSize()/2)
	})
	waitFor(t, "the page scrolled to the focused state", func() bool {
		return scroll.VAdjustment().Value() > 0 && shown()
	})
	resize := func(width int) {
		// The window's own size too: a size request alone only shrinks
		// a window the screen keeps small.
		onMain(func() {
			root := gtk.BaseWidget(d).Root()
			gtk.BaseWidget(root).SetSizeRequest(width, 700)
			if w, ok := coreglib.BaseObject(root).Cast().(*adw.Window); ok {
				w.SetDefaultSize(width, 700)
			}
		})
	}
	for _, c := range []struct {
		width  int
		narrow bool
		form   string
	}{{1000, false, formWide}, {360, true, formNarrow}} {
		resize(c.width)
		waitFor(t, fmt.Sprintf("the rows laid out at %d px", c.width), func() bool {
			return e.perms.narrow == c.narrow && rowForm(row) == c.form && rowForm(listen) == c.form && rowLaidOut(row, c.narrow)
		})
		onMain(func() {
			if now := rowTitled(e.permsBox, last); !sameObject(now, row) {
				t.Errorf("%d px: %q is a new row", c.width, last)
			}
			if now, _ := findType(e.permsBox, "AdwExpanderRow").(*adw.ExpanderRow); !sameObject(now, exp) || !exp.Expanded() {
				t.Errorf("%d px: the rule was built anew or collapsed", c.width)
			}
			if f := gtk.BaseWidget(d).Root().Focus(); !sameObject(f, deny) && !dialogSheet(d, f) {
				t.Errorf("%d px: focus left %q's Deny", c.width, last)
			}
			if scroll.VAdjustment().Value() == 0 {
				t.Errorf("%d px: the page scrolled back to the top", c.width)
			}
		})
	}
}

// inRevealer reports whether w lies in a revealer (an expander row's
// expanded part).
func inRevealer(w gtk.Widgetter) bool {
	for p := gtk.BaseWidget(w).Parent(); p != nil; p = gtk.BaseWidget(p).Parent() {
		if _, ok := p.(*gtk.Revealer); ok {
			return true
		}
	}
	return false
}

// buttonRows returns the button rows below w, in the order shown.
func buttonRows(w gtk.Widgetter) []*adw.ButtonRow {
	var found []*adw.ButtonRow
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r, ok := c.(*adw.ButtonRow); ok {
			found = append(found, r)
		}
		found = append(found, buttonRows(c)...)
	}
	return found
}

// popoverOn returns the popover attached to w, or nil.
func popoverOn(w gtk.Widgetter) *gtk.Popover {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if p, ok := c.(*gtk.Popover); ok {
			return p
		}
	}
	return nil
}

// sameObject reports whether a and b are the same GObject.
func sameObject(a, b gtk.Widgetter) bool {
	return a != nil && b != nil && coreglib.BaseObject(a).Native() == coreglib.BaseObject(b).Native()
}

// At every width, the rules of the channel end with a row that adds a
// group rule and one that adds a user rule, and the group's header holds
// no buttons. Each row opens its popover on itself (screen readers are
// told that it opens one), and the choice made there adds the rule.
func TestGTKAddRuleRows(t *testing.T) {
	needGTK(t)
	for _, width := range []int{360, 1000} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			e, _, exp := withOwnRules(t, width)
			var rows []*adw.ButtonRow
			waitFor(t, "the rows that add rules", func() bool {
				rows = buttonRows(e.permsBox)
				return len(rows) == 2 && rows[1].Mapped()
			})
			onMain(func() {
				for i, want := range []struct{ title, icon string }{
					{i18n.Tr("Add Group Rule"), "list-add-symbolic"},
					{i18n.Tr("Add User Rule"), "avatar-default-symbolic"},
				} {
					r := rows[i]
					if r.Title() != want.title || r.StartIconName() != want.icon || r.EndIconName() != "" ||
						!gtk.TestAccessibleHasProperty(r, gtk.AccessiblePropertyHasPopup) {
						t.Errorf("row %d: title %q, icons %q/%q, has popup %v; want %q with %q and no arrow",
							i, r.Title(), r.StartIconName(), r.EndIconName(),
							gtk.TestAccessibleHasProperty(r, gtk.AccessiblePropertyHasPopup), want.title, want.icon)
					}
				}
				// The last rows of the rule list, right after the last rule.
				if !sameObject(gtk.BaseWidget(rows[0]).NextSibling(), rows[1]) || gtk.BaseWidget(rows[1]).NextSibling() != nil {
					t.Error("the two rows are not the last rows of the list, in this order")
				}
				if prev := gtk.BaseWidget(rows[0]).PrevSibling(); prev == nil ||
					coreglib.BaseObject(prev).TypeFromInstance().Name() != "AdwExpanderRow" {
					t.Error("the rows do not follow the rules")
				}
				for p := gtk.BaseWidget(exp).Parent(); p != nil; p = gtk.BaseWidget(p).Parent() {
					if g, ok := p.(*adw.PreferencesGroup); ok {
						if g.HeaderSuffix() != nil {
							t.Error("the rules' group still has buttons in its header")
						}
						break
					}
				}
			})
			if width != 360 {
				return
			}

			onMain(func() {
				e.work.users[7] = "Anna"
				rows[0].Activate()
			})
			var pop *gtk.Popover
			waitFor(t, "the group popover on its row", func() bool {
				pop = popoverOn(rows[0])
				return pop != nil && pop.Mapped()
			})
			ok := false
			onMain(func() {
				dd, _ := findType(pop, "GtkDropDown").(*gtk.DropDown)
				add, _ := findType(pop, "GtkButton").(*gtk.Button)
				if ok = dd != nil && add != nil && add.Label() == i18n.Tr("Add"); ok {
					dd.SetSelected(4) // "sub"
					add.Emit("clicked")
				}
			})
			if !ok {
				t.Fatal("the group popover has no drop-down and Add button")
			}
			waitFor(t, "the group rule added", func() bool {
				return len(e.work.ownRules) == 3 && e.work.ownRules[2].GroupName == "sub"
			})
			waitFor(t, "the popover gone from the replaced row", func() bool { return popoverOn(rows[0]) == nil })

			waitFor(t, "the rows built anew", func() bool {
				rows = buttonRows(e.permsBox)
				return len(rows) == 2 && rows[1].Mapped()
			})
			onMain(func() { rows[1].Activate() })
			waitFor(t, "the user popover on its row", func() bool {
				pop = popoverOn(rows[1])
				return pop != nil && pop.Mapped()
			})
			onMain(func() {
				list, _ := findType(pop, "GtkListBox").(*gtk.ListBox)
				if ok = list != nil && list.RowAtIndex(0) != nil; ok {
					list.RowAtIndex(0).Activate()
				}
			})
			if !ok {
				t.Fatal("the user popover lists no users")
			}
			waitFor(t, "the user rule added", func() bool {
				return len(e.work.ownRules) == 4 && e.work.ownRules[3].UserID == 7
			})
			waitFor(t, "the popover gone from the replaced row", func() bool { return popoverOn(rows[1]) == nil })
		})
	}
}
