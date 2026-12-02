package audiotest

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/one337/murmel/internal/audio/device"
)

// childEnv selects what a re-run of this test program does instead of
// the tests (see TestMain).
const childEnv = "MURMEL_AUDIOTEST_CHILD"

func TestMain(m *testing.M) {
	if what := os.Getenv(childEnv); what != "" {
		child(what)
		os.Exit(0) // the guard did not stop the child
	}
	Install()
	os.Exit(Done(m.Run()))
}

func child(what string) {
	Install()
	switch what {
	case "open":
		probeOpen("/dev/snd/murmel-guard-check")
	case "pulse":
		probeConnect("/nonexistent/pulse/native")
	case "pipewire":
		probeConnect("/nonexistent/pipewire-0")
	case "system":
		// Should the guard fail, ALSA only knows the null device and
		// the fence keeps the sound servers out of reach.
		if err := os.Setenv("ALSA_CONFIG_PATH", os.Getenv("MURMEL_AUDIOTEST_ALSA")); err != nil {
			panic(err)
		}
		s, err := device.System{}.Open(device.Request{CaptureOnly: true})
		if err == nil {
			_ = s.Close()
		}
		fmt.Println("not stopped:", errString(err))
	}
}

func errString(err error) string {
	if err == nil {
		return "opened"
	}
	return err.Error()
}

// runChild runs this test program as a child doing what, and returns its
// exit code and output.
func runChild(t *testing.T, what string, env ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$") //nolint:gosec // runs this test program itself again
	cmd.Env = append(append(os.Environ(), childEnv+"="+what), env...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, string(out)
	case errors.As(err, &exit):
		return exit.ExitCode(), string(out)
	default:
		t.Fatal(err)
		return 0, ""
	}
}

func TestGuardIsInEffect(t *testing.T) {
	if name := inactive(); name != "" {
		t.Fatalf("the guard does not replace %s", name)
	}
	for k, v := range fence {
		if got := os.Getenv(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestGuardStopsSoundSystemAccess(t *testing.T) {
	for what, want := range map[string]string{
		"open":     "open /dev/snd/murmel-guard-check",
		"pulse":    "connect to /nonexistent/pulse/native",
		"pipewire": "connect to /nonexistent/pipewire-0",
	} {
		t.Run(what, func(t *testing.T) {
			code, out := runChild(t, what)
			if code != ExitCode || !strings.Contains(out, "tried to "+want) {
				t.Fatalf("exit code %d, output %q; want %d and %q", code, out, ExitCode, want)
			}
		})
	}
}

// The real sound system fails a test: opening the default microphone is
// stopped at the first sound server it would reach.
func TestRealOpenerIsStopped(t *testing.T) {
	if !canLoad("libpulse.so.0") {
		t.Skip("PulseAudio's client library is not installed: miniaudio cannot try a sound server here")
	}
	conf := filepath.Join(t.TempDir(), "asound.conf")
	if err := os.WriteFile(conf, []byte("pcm.!default { type null }\nctl.!default { type null }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := runChild(t, "system", "MURMEL_AUDIOTEST_ALSA="+conf, "XDG_RUNTIME_DIR="+t.TempDir())
	if code != ExitCode || !strings.Contains(out, "tried to connect to /nonexistent/murmel-test-no-pulse/native") {
		t.Fatalf("exit code %d, output %q; want %d and the fenced PulseAudio socket", code, out, ExitCode)
	}
}

func TestOpenerHearsTheTone(t *testing.T) {
	list, err := Opener{}.Devices()
	if err != nil || len(list.Capture) != 1 || list.Capture[0].Name != MicName || len(list.Playback) != 1 {
		t.Fatalf("devices %+v, %v", list, err)
	}
	s, err := Opener{}.Open(device.Request{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for range 3 {
		f, err := s.Read()
		if err != nil {
			t.Fatal(err)
		}
		if len(f) != len(tone) || f[0] != tone[0] || f[10] != tone[10] {
			t.Fatalf("frame starts %v, want the tone", f[:12])
		}
		clear(f) // a reader may change the frame
	}
	if d := time.Since(start); d < 25*time.Millisecond {
		t.Errorf("3 frames in %v, want about 30 ms", d)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(); err == nil {
		t.Fatal("read after close succeeded")
	}
}

// Product code never links the guard.
func TestProductDoesNotLinkGuard(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", "github.com/one337/murmel/cmd/murmel").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.HasSuffix(p, "/internal/audio/audiotest") {
			t.Fatalf("the application links %s", p)
		}
	}
}
