package secrets

import (
	"encoding/json"
	"slices"
	"strings"
)

// ChannelPassword is a channel password (an access token) kept for a server
// account. The server takes it for every channel that has it, so Channels
// is only a note of the channels it was entered for, by name. Note is the
// user's own, shown in the place of that.
type ChannelPassword struct {
	Password string   `json:"password"`
	Channels []string `json:"channels,omitempty"`
	Note     string   `json:"note,omitempty"`
}

// NotedFor reports whether p was entered for channel, or is noted for it by
// the user.
func (p ChannelPassword) NotedFor(channel string) bool {
	return p.Note == channel || slices.Contains(p.Channels, channel)
}

// MergeChannels returns the passwords of a followed by those only b has;
// one in both keeps the channels of both, and the note of a if it has one.
// Passwords that differ only in case are the same to the server, and so
// here.
func MergeChannels(a, b []ChannelPassword) []ChannelPassword {
	out := cloneChannels(a)
	for _, p := range b {
		i := slices.IndexFunc(out, func(o ChannelPassword) bool { return strings.EqualFold(o.Password, p.Password) })
		if i < 0 {
			out = append(out, cloneChannels([]ChannelPassword{p})...)
			continue
		}
		out[i].join(p)
	}
	return out
}

// join adds the channels of the same password o to p, and its note if p has
// none.
func (p *ChannelPassword) join(o ChannelPassword) {
	for _, ch := range o.Channels {
		if !slices.Contains(p.Channels, ch) {
			p.Channels = append(p.Channels, ch)
		}
	}
	if p.Note == "" {
		p.Note = o.Note
	}
}

// ChangeChannel returns list with p in the place of the password old, or at
// the end without it. Another one in list that is the same as p's joins p.
func ChangeChannel(list []ChannelPassword, old string, p ChannelPassword) []ChannelPassword {
	out := cloneChannels(list)
	p.Channels = slices.Clone(p.Channels)
	at := slices.IndexFunc(out, func(o ChannelPassword) bool { return o.Password == old })
	if at < 0 {
		at = len(out)
		out = append(out, p)
	}
	for i, o := range out {
		if i != at && strings.EqualFold(o.Password, p.Password) {
			p.join(o)
		}
	}
	out[at] = p
	kept := out[:0]
	for i, o := range out {
		if i == at || !strings.EqualFold(o.Password, p.Password) {
			kept = append(kept, o)
		}
	}
	return kept
}

// RemoveChannel returns list without password.
func RemoveChannel(list []ChannelPassword, password string) []ChannelPassword {
	return slices.DeleteFunc(cloneChannels(list), func(p ChannelPassword) bool { return p.Password == password })
}

// withChannels returns those of list whose password is also in other.
func withChannels(list, other []ChannelPassword) []ChannelPassword {
	return slices.DeleteFunc(cloneChannels(list), func(p ChannelPassword) bool {
		return !slices.ContainsFunc(other, func(o ChannelPassword) bool { return strings.EqualFold(o.Password, p.Password) })
	})
}

// NoteChannel returns list with password noted for channel. With replace
// another password noted for channel loses that note, and goes when it was
// its only one: channel has a new password. Without it (other channels have
// the name too) the others stay as they are.
func NoteChannel(list []ChannelPassword, password, channel string, replace bool) []ChannelPassword {
	var out []ChannelPassword
	for _, p := range cloneChannels(list) {
		if replace && p.NotedFor(channel) && !strings.EqualFold(p.Password, password) {
			p.Channels = slices.DeleteFunc(p.Channels, func(ch string) bool { return ch == channel })
			if p.Note == channel {
				p.Note = ""
			}
			if len(p.Channels) == 0 && p.Note == "" {
				continue
			}
		}
		out = append(out, p)
	}
	return MergeChannels(out, []ChannelPassword{{Password: password, Channels: []string{channel}}})
}

func cloneChannels(list []ChannelPassword) []ChannelPassword {
	out := slices.Clone(list)
	for i := range out {
		out[i].Channels = slices.Clone(out[i].Channels)
	}
	return out
}

func sameChannels(a, b []ChannelPassword) bool {
	return slices.EqualFunc(a, b, func(x, y ChannelPassword) bool {
		return x.Password == y.Password && x.Note == y.Note && slices.Equal(x.Channels, y.Channels)
	})
}

// channelSecret is how the keyring holds an account's channel passwords:
// all in one secret, so that they change together.
type channelSecret struct {
	Version   int               `json:"version"`
	Passwords []ChannelPassword `json:"passwords"`
}

func encodeChannels(list []ChannelPassword) (string, error) {
	out, err := json.Marshal(channelSecret{Version: 1, Passwords: list})
	if err != nil {
		return "", &Error{Kind: Other, msg: "channel passwords not encoded"}
	}
	return string(out), nil
}

// decodeChannels reads what encodeChannels wrote. The error does not repeat
// the secret.
func decodeChannels(secret string) ([]ChannelPassword, error) {
	if secret == "" {
		return nil, nil
	}
	var s channelSecret
	if err := json.Unmarshal([]byte(secret), &s); err != nil || s.Version < 1 {
		return nil, &Error{Kind: Damaged, msg: "the keyring returned unreadable channel passwords"}
	}
	return s.Passwords, nil
}
