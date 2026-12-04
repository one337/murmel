package settings

import "log/slog"

// The values of self-mute-state.
const (
	selfUnmuted       = "unmuted"
	selfMuted         = "muted"
	selfDeafened      = "deafened"
	selfMutedDeafened = "muted-deafened"
)

// SelfMute is the own mute and deafen choice. Deafened implies Muted.
type SelfMute struct {
	Muted, Deafened bool
	// UnmuteOnUndeaf: deafening was what muted, so undeafening unmutes.
	UnmuteOnUndeaf bool
}

// ParseSelfMute reads a self-mute-state value. Anything unknown counts as
// muted, so Murmel never starts open by mistake.
func ParseSelfMute(v string) SelfMute {
	switch v {
	case selfUnmuted:
		return SelfMute{}
	case selfMuted:
		return SelfMute{Muted: true}
	case selfDeafened:
		return SelfMute{Muted: true, Deafened: true, UnmuteOnUndeaf: true}
	case selfMutedDeafened:
		return SelfMute{Muted: true, Deafened: true}
	}
	slog.Warn("settings: unknown own mute state, starting muted", "state", v)
	return SelfMute{Muted: true}
}

// String is the self-mute-state value of m.
func (m SelfMute) String() string {
	switch {
	case m.Deafened && m.UnmuteOnUndeaf:
		return selfDeafened
	case m.Deafened:
		return selfMutedDeafened
	case m.Muted:
		return selfMuted
	}
	return selfUnmuted
}
