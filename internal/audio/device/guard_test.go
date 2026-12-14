package device_test

import (
	"os"
	"testing"

	"github.com/one337/murmel/internal/audio/audiotest"
)

// No test may reach the computer's sound system. (audiotest imports this
// package, so only its external tests can link the guard; it covers the
// whole test program.)
func TestMain(m *testing.M) {
	audiotest.Install()
	os.Exit(audiotest.Done(m.Run()))
}
