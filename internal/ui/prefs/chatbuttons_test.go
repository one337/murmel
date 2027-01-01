package prefs

import (
	"maps"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
)

// switchRows are the switch rows under w, in order.
func switchRows(w gtk.Widgetter) []*adw.SwitchRow {
	if r, ok := coreglib.BaseObject(w).Cast().(*adw.SwitchRow); ok {
		return []*adw.SwitchRow{r}
	}
	var out []*adw.SwitchRow
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, switchRows(c)...)
	}
	return out
}

// The last row of the chat's appearance folds out a switch for each button
// of the message field, in the field's order; only what differs from the
// default is stored.
func TestGTKChatButtonsRow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	onMain(func() {
		group := chatAppearanceGroup(st)
		var last gtk.Widgetter
		for i := uint(0); group.Row(i) != nil; i++ {
			last = group.Row(i)
		}
		exp, ok := coreglib.BaseObject(last).Cast().(*adw.ExpanderRow)
		if !ok || exp.Title() != "Buttons in the Message Field" || exp.Expanded() {
			t.Error("the last row is not the closed one for the buttons")
			return
		}
		rows := switchRows(exp)
		want := []struct {
			title, key string
			on         bool
		}{
			{"Bold", "bold", true}, {"Italic", "italic", true}, {"Underline", "underline", false}, {"Lists", "lists", false},
			{"Emoji", "emoji", true}, {"Image", "image", true}, {"Table", "table", false},
		}
		if len(rows) != len(want) {
			t.Errorf("%d switches, want %d", len(rows), len(want))
			return
		}
		for i, w := range want {
			if rows[i].Title() != w.title || rows[i].Active() != w.on {
				t.Errorf("switch %d is %q, on %v; want %q, %v", i, rows[i].Title(), rows[i].Active(), w.title, w.on)
			}
			rows[i].SetActive(!w.on)
			if got := st.ChatButtons(); !maps.Equal(got, map[string]bool{w.key: !w.on}) {
				t.Errorf("%s switched: stored %v", w.title, got)
			}
			if again := switchRows(chatButtonsRow(st)); again[i].Active() == w.on {
				t.Errorf("%s: a new row does not show the stored choice", w.title)
			}
			rows[i].SetActive(w.on)
			if got := st.ChatButtons(); len(got) != 0 {
				t.Errorf("%s back at its default: stored %v", w.title, got)
			}
		}
	})
}
