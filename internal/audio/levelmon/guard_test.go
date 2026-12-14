package levelmon

import (
	"os"
	"testing"

	"github.com/one337/murmel/internal/audio/audiotest"
)

// No test may reach the computer's sound system.
func TestMain(m *testing.M) {
	audiotest.Install()
	os.Exit(audiotest.Done(m.Run()))
}
