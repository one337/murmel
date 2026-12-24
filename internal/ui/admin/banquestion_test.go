package admin

import (
	"slices"
	"sync"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/closeguard"
)

// topAlert is the question on top of win, or nil. Main loop only.
func topAlert(win *adw.Window) *adw.AlertDialog {
	if d := win.VisibleDialog(); d != nil {
		if q, ok := coreglib.BaseObject(d).Cast().(*adw.AlertDialog); ok {
			return q
		}
	}
	return nil
}

// Closing the ban list with bans marked for removal asks first, and the
// window learns once how that ended; with none marked it just closes.
func TestGTKBanListClosingAsks(t *testing.T) {
	needGTK(t)
	const (
		one = "1 ban is marked for removal. Without saving it stays."
		two = "2 bans are marked for removal. Without saving they stay."
	)
	a, z := testBan(1, "a"), testBan(2, "z")
	changed := a
	changed.Reason = "changed"
	fetched := bus.BanListFetched{Entries: []bus.BanEntry{a, z}}
	for _, tc := range []struct {
		name   string
		marks  int
		body   string // "": no question
		before bus.Event
		answer string
		server bus.Event // the server's answer to saving
		wrote  []string
		closed bool
	}{
		{name: "nothing marked", closed: true},
		{name: "Continue Editing", marks: 1, body: one, answer: "_Continue Editing"},
		{name: "Discard", marks: 2, body: two, answer: "_Discard", closed: true},
		{name: "Save", marks: 1, body: one, answer: "_Save", server: fetched, wrote: []string{"z"}, closed: true},
		{name: "Save both", marks: 2, body: two, answer: "_Save", server: fetched, wrote: []string{""}, closed: true},
		{name: "Save, changed elsewhere", marks: 1, body: one, answer: "_Save", server: bus.BanListFetched{Entries: []bus.BanEntry{changed, z}}},
		{name: "Save, refused", marks: 1, body: one, answer: "_Save", server: bus.PermissionDenied{}},
		{name: "Save, the connection ends", marks: 1, body: one, answer: "_Save", server: bus.Disconnected{}},
		{name: "Discard while offline", marks: 1, body: one, before: bus.Disconnected{}, answer: "_Discard", closed: true},
	} {
		win, b := listDialog(t, ShowBanList)
		var mu sync.Mutex
		var wrote []string
		asked := 0
		t.Cleanup(bus.Subscribe(b, func(ev bus.BanListWriteRequested) { mu.Lock(); wrote = append(wrote, reasons(ev.Entries)); mu.Unlock() }))
		t.Cleanup(bus.Subscribe(b, func(bus.BanListRequested) { mu.Lock(); asked++; mu.Unlock() }))
		b.Emit(fetched)
		waitFor(t, "the list", func() bool { return len(buttonsWithTip(win, "Remove ban")) == 2 })
		var list *adw.Dialog
		var told []bool
		onMain(func() {
			list = win.VisibleDialog()
			for _, btn := range buttonsWithTip(win, "Remove ban")[:tc.marks] {
				btn.Emit("clicked")
			}
			if got := closeguard.Unsaved(list); got != (tc.marks > 0) {
				t.Errorf("%s: unsaved %v", tc.name, got)
			}
			findButton(win, "Close").Emit("clicked")
			// The window closes as well: one question for both.
			if tc.marks > 0 {
				closeguard.Settle(list, func(closed bool) { told = append(told, closed) })
			}
		})
		if tc.body != "" {
			var q *adw.AlertDialog
			waitFor(t, tc.name+": the question", func() bool { q = topAlert(win); return q != nil && q.Mapped() })
			if tc.before != nil {
				b.Emit(tc.before)
				delivered(b)
			}
			onMain(func() {
				if n := win.Dialogs().NItems(); n != 2 {
					t.Errorf("%s: %d dialogs open, want the list and one question", tc.name, n)
				}
				if q.Heading() != "Save Changes?" || q.Body() != tc.body {
					t.Errorf("%s: asked %q, %q", tc.name, q.Heading(), q.Body())
				}
				if got := q.ResponseEnabled("save"); got != (tc.before == nil) {
					t.Errorf("%s: Save can be chosen: %v", tc.name, got)
				}
				clickResponse(t, q, tc.answer)
			})
			if tc.server != nil {
				waitFor(t, tc.name+": the list to be asked for", func() bool { mu.Lock(); defer mu.Unlock(); return asked == 1 })
				b.Emit(tc.server)
			}
			waitFor(t, tc.name+": the outcome", func() bool { return len(told) > 0 })
		}
		delivered(b)
		delivered(b) // what the answer brought about
		onMain(func() {
			if tc.body != "" && !slices.Equal(told, []bool{tc.closed}) {
				t.Errorf("%s: the window learned %v, want once %v", tc.name, told, tc.closed)
			}
			if !tc.closed && list.Parent() == nil {
				t.Errorf("%s: the dialog closed", tc.name)
			}
		})
		if tc.closed {
			waitFor(t, tc.name+": the dialog to close", func() bool { return list.Parent() == nil })
		}
		mu.Lock()
		if !slices.Equal(wrote, tc.wrote) {
			t.Errorf("%s: wrote %q, want %q", tc.name, wrote, tc.wrote)
		}
		mu.Unlock()
	}
}

// A ban list closed through the question goes with it.
func TestGTKBanListClosedByDiscardIsFreed(t *testing.T) {
	needGTK(t)
	win, b := testWindow(t), bus.New(nil)
	t.Cleanup(b.Close)
	var w leakWatch
	for range cycles {
		onMain(func() {
			ShowBanList(win, b)
			w.object(win.VisibleDialog())
		})
		b.Emit(bus.BanListFetched{Entries: []bus.BanEntry{testBan(1, "a")}})
		waitFor(t, "the list", func() bool { return len(buttonsWithTip(win, "Remove ban")) == 1 })
		onMain(func() {
			buttonsWithTip(win, "Remove ban")[0].Emit("clicked")
			win.VisibleDialog().Close()
			q := topAlert(win)
			if q == nil {
				t.Error("no question")
				return
			}
			w.object(q)
			clickResponse(t, q, "_Discard")
		})
		// Gone, not only closing: its button would be found again.
		waitFor(t, "the dialog to close", func() bool { return len(buttonsWithTip(win, "Remove ban")) == 0 })
	}
	w.check(t, "ban list closed by Discard")
}
