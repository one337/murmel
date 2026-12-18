package richedit

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// warningLog is a log the test reads while GTK writes.
type warningLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *warningLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// catchWarnings collects the log lines of level warning and above until
// the test ends; GTK's warnings come through slog.
func catchWarnings(t *testing.T) func() []string {
	t.Helper()
	l := &warningLog{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(before) })
	return func() []string {
		l.mu.Lock()
		defer l.mu.Unlock()
		return strings.FieldsFunc(l.buf.String(), func(r rune) bool { return r == '\n' })
	}
}
