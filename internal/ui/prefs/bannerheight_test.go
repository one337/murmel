package prefs

import (
	"testing"

	"github.com/one337/murmel/internal/settings"
)

// Choosing in the row changes the banner-height setting; the row starts at
// the stored value (medium by default) and offers the four heights in
// order; it sits in the chat's Appearance group.
func TestGTKBannerHeightRow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	onMain(func() {
		row := bannerHeightRow(st)
		if got := row.Selected(); got != 2 {
			t.Errorf("starts at %d, want 2 (medium, the default)", got)
		}
		if n := row.Model().NItems(); n != 4 {
			t.Errorf("%d choices, want 4", n)
		}
		if row.Title() != "Channel Description Height" || !row.UseSubtitle() {
			t.Errorf("title %q, value below %v", row.Title(), row.UseSubtitle())
		}
		for i, want := range []string{"off", "small", "medium", "tall"} {
			row.SetSelected(uint(i))
			if got := st.BannerHeight(); got != want {
				t.Errorf("choice %d stored as %q, want %q", i, got, want)
			}
		}
		st.SetBannerHeight("tall")
		if got := bannerHeightRow(st).Selected(); got != 3 {
			t.Errorf("a new row starts at %d for the stored tall, want 3", got)
		}
		group := chatAppearanceGroup(st)
		found := false
		for i := uint(0); group.Row(i) != nil; i++ {
			if r, ok := group.Row(i).(interface{ Title() string }); ok && r.Title() == "Channel Description Height" {
				found = true
			}
		}
		if !found {
			t.Error("the row is not in the Appearance group")
		}
	})
}
