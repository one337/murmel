package searchprovider

import (
	"slices"
	"testing"

	"github.com/one337/murmel/internal/settings"
)

var (
	gameNight = settings.ServerEntry{Label: "Spieleabend", Host: "voice.example.org", Port: 64738, Username: "anna"}
	north     = settings.ServerEntry{Label: "Spielgruppe Nord", Host: "mumble.example.net", Port: 64740, Username: "anna"}
	bare      = settings.ServerEntry{Host: "192.0.2.10", Port: 64738, Username: "anna"}
	long      = settings.ServerEntry{Label: "Donnerstagsrunde Brettspiele und Rollenspiele", Host: "sprachserver.example.org", Port: 64738, Username: "anna"}
	list      = []settings.ServerEntry{gameNight, north, bare, long}
)

func names(t *testing.T, ids []string) []string {
	t.Helper()
	var out []string
	for _, rid := range ids {
		e, ok := lookup(list, rid)
		if !ok {
			t.Fatalf("id %q names no saved connection", rid)
		}
		out = append(out, name(e))
	}
	return out
}

func TestMatch(t *testing.T) {
	for _, tc := range []struct {
		terms []string
		want  []string
	}{
		// Part of a word counts: "spiel" is in "Brettspiele".
		{[]string{"spiel"}, []string{"Spieleabend", "Spielgruppe Nord", "Donnerstagsrunde Brettspiele und Rollenspiele"}},
		{[]string{"SPIEL", "nord"}, []string{"Spielgruppe Nord"}},
		{[]string{"example"}, []string{"Spieleabend", "Spielgruppe Nord", "Donnerstagsrunde Brettspiele und Rollenspiele"}},
		{[]string{"192.0.2"}, []string{"192.0.2.10"}},
		{[]string{"64740"}, []string{"Spielgruppe Nord"}},
		// The default port is not part of the address.
		{[]string{"64738"}, nil},
		// The username is not searched.
		{[]string{"anna"}, nil},
		{[]string{"spiel", "anna"}, nil},
		{nil, nil},
	} {
		got := names(t, match(list, tc.terms))
		if !slices.Equal(got, tc.want) {
			t.Errorf("match(%q) = %q, want %q", tc.terms, got, tc.want)
		}
	}
}

// Every saved connection has an id of its own, also when only the case of
// the host or the username tells them apart, and the id finds it again.
func TestIDsAreDistinctAndFoundAgain(t *testing.T) {
	entries := []settings.ServerEntry{
		{Host: "a.example", Port: 1, Username: "x y"},
		{Host: "a.example", Port: 1, Username: "x"},
		{Host: "a.example", Port: 2, Username: "x"},
		{Host: "a.example 1", Port: 1, Username: "x"},
		{Host: "a.example", Port: 1, Username: "X"},
	}
	seen := map[string]bool{}
	for _, e := range entries {
		rid := id(e)
		if seen[rid] {
			t.Errorf("two connections share the id %q", rid)
		}
		seen[rid] = true
		if got, ok := lookup(entries, rid); !ok || got != e {
			t.Errorf("lookup(%q) = %+v, %v; want %+v", rid, got, ok, e)
		}
	}
	if _, ok := lookup(entries, id(settings.ServerEntry{Host: "gone.example"})); ok {
		t.Error("an id of a connection that is not saved found one")
	}
}

func TestDescription(t *testing.T) {
	shown := Shown{Host: "VOICE.example.org", Port: 64738, Username: "anna", Name: "Spieleabend"}
	for _, tc := range []struct {
		e         settings.ServerEntry
		connected bool
		want      string
	}{
		{gameNight, false, "Connect as anna · voice.example.org"},
		{north, false, "Connect as anna · mumble.example.net:64740"},
		{settings.ServerEntry{Host: "h.example", Port: 64738}, false, "Connect · h.example"},
		// The host's case does not make it another server.
		{gameNight, true, "Connected · Show window"},
		{north, true, "Switch, disconnects “Spieleabend” · mumble.example.net:64740"},
		// Another account on the shown server is another connection.
		{settings.ServerEntry{Host: "voice.example.org", Port: 64738, Username: "ben"}, true, "Switch, disconnects “Spieleabend” · voice.example.org"},
	} {
		if got := description(tc.e, shown, tc.connected); got != tc.want {
			t.Errorf("description(%+v, connected %v) = %q, want %q", tc.e, tc.connected, got, tc.want)
		}
	}
}

func TestName(t *testing.T) {
	if got := name(bare); got != "192.0.2.10" {
		t.Errorf("name without label = %q, want the address", got)
	}
	if got := name(north); got != "Spielgruppe Nord" {
		t.Errorf("name = %q, want the label", got)
	}
}
