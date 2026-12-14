package connection

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// logBuffer collects log lines from every goroutine.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The log of a connection tells the server's address and the numbers of
// session and channel, but no names: neither the user's, nor the
// channel's, nor those of the channels in a link.
func TestGTKConnectionLogCarriesNoNames(t *testing.T) {
	needGTK(t)
	var log logBuffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })

	m := startMurmur(t)
	s := newSession(t)
	s.fast()
	s.trust(t, m)
	onMain(func() {
		s.ctrl.startDial(&dialParams{addr: m.addr(), username: "Zaphod", password: "geheim", channelPath: []string{"Quiet Corner", "Back"}})
	})
	m.next(t).waitSynced(t)
	s.waitConnected(t)
	eventually(t, "no log line about the channel of the link", func() bool { return strings.Contains(log.String(), "link channel not found") })

	got := log.String()
	var channels []string
	onMain(func() {
		for _, ch := range s.b.State().Channels {
			channels = append(channels, ch.Name)
		}
	})
	if len(channels) == 0 {
		t.Fatal("the test server has no channel")
	}
	for _, secret := range append(channels, "Zaphod", "geheim", "Quiet Corner") {
		if secret != "" && strings.Contains(got, secret) {
			t.Errorf("the log names %q:\n%s", secret, got)
		}
	}
	for _, want := range []string{"addr=" + m.addr(), "session=", "channel=0", "depth=2"} {
		if !strings.Contains(got, want) {
			t.Errorf("the log lacks %q:\n%s", want, got)
		}
	}
}
