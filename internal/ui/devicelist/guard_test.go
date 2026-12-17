package devicelist

import (
	"os"
	"testing"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/testguard"
)

// No test may reach the computer's sound system.
func TestMain(m *testing.M) {
	testguard.Check()
	audiotest.Install()
	os.Exit(audiotest.Done(m.Run()))
}
