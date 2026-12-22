package ui

import (
	"slices"
	"testing"
)

// The main menu opens the saved passwords.
func TestGTKMainMenuOpensTheSavedPasswords(t *testing.T) {
	needGTK(t)
	app, _ := testApp(t)
	opened := 0
	onMain(func() {
		app.ActivateAction("saved-passwords", nil) // nobody there yet
		app.OnSavedPasswords(func() { opened++ })
		if got := menuEntries(newPrimaryMenuButton().MenuModel()); !slices.Contains(got, "Saved Passwords → app.saved-passwords") {
			t.Errorf("the menu has %q", got)
		}
		app.ActivateAction("saved-passwords", nil)
	})
	if opened != 1 {
		t.Errorf("opened %d times", opened)
	}
}
