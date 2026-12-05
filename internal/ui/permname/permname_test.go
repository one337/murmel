package permname

import (
	"testing"

	"github.com/one337/murmel/internal/protocol/gumble"
)

// Listen and Reset User Content have Mumble's names, so the editor lists
// them and a refusal can say which permission is missing.
func TestListenName(t *testing.T) {
	if got := Name(gumble.PermissionListen); got != "Listen" {
		t.Errorf("Name(Listen) = %q, want %q", got, "Listen")
	}
	if got := Name(gumble.PermissionResetUserContent); got != "Reset User Content" {
		t.Errorf("Name(ResetUserContent) = %q, want %q", got, "Reset User Content")
	}
}
