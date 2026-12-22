package movebar

import (
	"strings"
	"testing"
)

// A narrow bar wraps its hint between the parts, never inside one.
func TestHintBreaksBetweenParts(t *testing.T) {
	hints := []string{"Arrow keys pick the channel", "Enter moves", "Escape cancels"}
	parts := strings.Split(hintText(hints), " · ")
	if len(parts) != len(hints) {
		t.Fatalf("%d parts, want %d", len(parts), len(hints))
	}
	for i, p := range parts {
		if strings.Contains(p, " ") {
			t.Errorf("part %q can break inside", p)
		}
		if strings.ReplaceAll(p, "\u00a0", " ") != hints[i] {
			t.Errorf("part %q, want %q", p, hints[i])
		}
	}
}
