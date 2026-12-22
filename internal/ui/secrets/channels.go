package secrets

import (
	"encoding/json"
	"slices"
	"strings"
)

// ChannelPassword is a channel password (an access token) kept for a server
// account. The server takes it for every channel that has it, so Channels
// is only a note of the channels it was entered for, by name.
type ChannelPassword struct {
	Password string   `json:"password"`
	Channels []string `json:"channels,omitempty"`
}

// MergeChannels returns the passwords of a followed by those only b has;
// one in both keeps the channels of both. Passwords that differ only in
// case are the same to the server, and so here.
func MergeChannels(a, b []ChannelPassword) []ChannelPassword {
	out := cloneChannels(a)
	for _, p := range b {
		i := slices.IndexFunc(out, func(o ChannelPassword) bool { return strings.EqualFold(o.Password, p.Password) })
		if i < 0 {
			out = append(out, cloneChannels([]ChannelPassword{p})...)
			continue
		}
		for _, ch := range p.Channels {
			if !slices.Contains(out[i].Channels, ch) {
				out[i].Channels = append(out[i].Channels, ch)
			}
		}
	}
	return out
}

// NoteChannel returns list with password noted for channel. With replace
// another password noted for channel loses that note, and goes when it was
// its only one: channel has a new password. Without it (other channels have
// the name too) the others stay as they are.
func NoteChannel(list []ChannelPassword, password, channel string, replace bool) []ChannelPassword {
	var out []ChannelPassword
	for _, p := range cloneChannels(list) {
		if i := slices.Index(p.Channels, channel); replace && i >= 0 && !strings.EqualFold(p.Password, password) {
			if p.Channels = slices.Delete(p.Channels, i, i+1); len(p.Channels) == 0 {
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
		return x.Password == y.Password && slices.Equal(x.Channels, y.Channels)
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
		return nil, &Error{Kind: Other, msg: "the keyring returned unreadable channel passwords"}
	}
	return s.Passwords, nil
}
