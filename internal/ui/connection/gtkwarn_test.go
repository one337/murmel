package connection

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
)

// warningCatcher collects the log messages (GTK's warnings come through
// slog) that contain one of its texts.
type warningCatcher struct {
	next  slog.Handler
	texts []string
	mu    sync.Mutex
	seen  []string
}

func (w *warningCatcher) Enabled(ctx context.Context, l slog.Level) bool { return true }
func (w *warningCatcher) WithAttrs([]slog.Attr) slog.Handler             { return w }
func (w *warningCatcher) WithGroup(string) slog.Handler                  { return w }
func (w *warningCatcher) Handle(ctx context.Context, r slog.Record) error {
	for _, text := range w.texts {
		if strings.Contains(r.Message, text) {
			w.mu.Lock()
			w.seen = append(w.seen, r.Message)
			w.mu.Unlock()
		}
	}
	if w.next.Enabled(ctx, r.Level) {
		return w.next.Handle(ctx, r)
	}
	return nil
}

// catchWarnings fails the test at its end if a log message containing one
// of texts came while it ran.
func catchWarnings(t *testing.T, texts ...string) {
	t.Helper()
	before := slog.Default()
	// Not before's handler: slog's default one writes through the log
	// package, which SetDefault sends back here.
	w := &warningCatcher{next: slog.NewTextHandler(os.Stderr, nil), texts: texts}
	slog.SetDefault(slog.New(w))
	t.Cleanup(func() {
		slog.SetDefault(before)
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, m := range w.seen {
			t.Errorf("GTK warned: %s", m)
		}
	})
}
