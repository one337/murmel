package logerr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type glibError struct{}

func (glibError) Error() string  { return "Error opening file “/home/me/my secret.png”" }
func (glibError) Quark() uint32  { return 7 }
func (glibError) ErrorCode() int { return 1 }

// The name of a file never shows, what went wrong does.
func TestCauseNamesNoFile(t *testing.T) {
	dir := t.TempDir()
	_, open := os.Open(filepath.Join(dir, "my secret.png"))
	rename := os.Rename(filepath.Join(dir, "my secret.png"), filepath.Join(dir, "other secret.png"))
	for _, tt := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{errors.New("not an image"), "not an image"},
		{open, "open: no such file or directory"},
		{fmt.Errorf("reading my secret.png: %w", open), "open: no such file or directory"},
		{rename, "rename: no such file or directory"},
		{glibError{}, "GLib error, code 1"},
		{fmt.Errorf("image: %w", glibError{}), "GLib error, code 1"},
	} {
		if got := Cause(tt.err); got != tt.want || strings.Contains(got, "secret") {
			t.Errorf("Cause(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}
