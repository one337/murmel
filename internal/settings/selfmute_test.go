package settings

import "testing"

func TestSelfMuteValues(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  SelfMute
	}{
		{"unmuted", SelfMute{}},
		{"muted", SelfMute{Muted: true}},
		{"deafened", SelfMute{Muted: true, Deafened: true, UnmuteOnUndeaf: true}},
		{"muted-deafened", SelfMute{Muted: true, Deafened: true}},
	} {
		got := ParseSelfMute(tc.value)
		if got != tc.want {
			t.Errorf("ParseSelfMute(%q) = %+v, want %+v", tc.value, got, tc.want)
		}
		if s := got.String(); s != tc.value {
			t.Errorf("%+v.String() = %q, want %q", got, s, tc.value)
		}
	}
}

// Anything that is not a known value starts muted, never open.
func TestSelfMuteUnknownIsMuted(t *testing.T) {
	for _, v := range []string{"", "open", "Unmuted", "unmuted ", "deaf", "true"} {
		if got := ParseSelfMute(v); got != (SelfMute{Muted: true}) {
			t.Errorf("ParseSelfMute(%q) = %+v, want muted", v, got)
		}
	}
}

// Deafened always implies muted, also when the caller passes a state
// without Muted.
func TestSelfMuteDeafenedImpliesMuted(t *testing.T) {
	for _, m := range []SelfMute{{Deafened: true}, {Deafened: true, UnmuteOnUndeaf: true}} {
		if got := ParseSelfMute(m.String()); !got.Muted || !got.Deafened {
			t.Errorf("%+v stored as %q reads back as %+v", m, m.String(), got)
		}
	}
	// The flag only matters while deafened.
	if s := (SelfMute{Muted: true, UnmuteOnUndeaf: true}).String(); s != "muted" {
		t.Errorf("muted with a stale flag stored as %q, want muted", s)
	}
}

func TestSelfMuteStateDefaultIsUnmuted(t *testing.T) {
	if got := ParseSelfMute(NewMemory().SelfMuteState()); got != (SelfMute{}) {
		t.Errorf("default state %+v, want unmuted", got)
	}
}
