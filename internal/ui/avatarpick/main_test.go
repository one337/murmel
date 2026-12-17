package avatarpick

import (
	"os"
	"testing"

	"github.com/one337/murmel/internal/testguard"
)

// TestMain keeps the tests off the desktop session (testguard).
func TestMain(m *testing.M) {
	testguard.Check()
	os.Exit(m.Run())
}
