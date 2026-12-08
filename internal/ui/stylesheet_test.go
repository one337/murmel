package ui

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/resources"
)

// GTK reads the whole style sheet: a rule it does not know (a property
// GTK's CSS lacks, a typo) would be dropped with only a warning, which
// reaches the log.
func TestGTKStyleSheetHasNoErrors(t *testing.T) {
	needGTK(t)
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	onMain(func() {
		resources.Register()
		gtk.NewCSSProvider().LoadFromResource("/io/github/one337/murmel/style.css")
	})
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "Theme parser error") {
			t.Errorf("style.css: %s", l)
		}
	}
}
