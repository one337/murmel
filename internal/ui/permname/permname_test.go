package permname

import (
	"testing"

	"github.com/one337/murmel/internal/protocol/gumble"
)

// Listen has Mumble's name, so a refusal can say which permission is
// missing.
func TestListenName(t *testing.T) {
	if got := Name(gumble.PermissionListen); got != "Listen" {
		t.Errorf("Name(Listen) = %q, want %q", got, "Listen")
	}
}
