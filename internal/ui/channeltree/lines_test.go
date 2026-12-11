package channeltree

import (
	"slices"
	"testing"
)

// The lines left of a row: one per level above it; the last is its own
// channel's line (a branch that goes on below the row, or ends at it as
// the channel's last child), the ones before it the lines of channels
// further up that still have children below the row.
func TestLinesOf(t *testing.T) {
	const (
		N = lineNone
		P = linePass
		T = lineTee
		E = lineEnd
	)
	walk := []struct {
		name string
		e    entry
		want []line
	}{
		{"Root", entry{kind: entryChannel, depth: 0}, nil},
		{"Lobby", entry{kind: entryChannel, depth: 1}, []line{T}},
		{"al", entry{kind: entryUser, depth: 2}, []line{P, T}},
		{"bob", entry{kind: entryUser, depth: 2}, []line{P, E}},
		{"Games", entry{kind: entryChannel, depth: 1}, []line{T}},
		{"cy (listening)", entry{kind: entryListener, depth: 2}, []line{P, T}},
		{"Team", entry{kind: entryChannel, depth: 2}, []line{P, T}},
		{"dee", entry{kind: entryUser, depth: 3}, []line{P, P, T}},
		{"Sprint", entry{kind: entryChannel, depth: 3}, []line{P, P, E}},
		{"Deep", entry{kind: entryChannel, depth: 4}, []line{P, P, N, E}},
		{"Beta", entry{kind: entryChannel, depth: 2}, []line{P, E}},
		{"Music", entry{kind: entryChannel, depth: 1}, []line{E}},
		{"vi", entry{kind: entryUser, depth: 2}, []line{N, E}},
	}
	entries := make([]entry, len(walk))
	for i, w := range walk {
		entries[i] = w.e
	}
	got := linesOf(entries)
	if len(got) != len(walk) {
		t.Fatalf("%d rows of lines, want %d", len(got), len(walk))
	}
	for i, w := range walk {
		if !slices.Equal(got[i], w.want) {
			t.Errorf("%s: lines %v, want %v", w.name, got[i], w.want)
		}
	}

	// A single row and an empty list.
	if got := linesOf([]entry{{kind: entryChannel}}); len(got) != 1 || got[0] != nil {
		t.Errorf("Root alone: %v, want no lines", got)
	}
	if got := linesOf(nil); len(got) != 0 {
		t.Errorf("no rows: %v", got)
	}
}
