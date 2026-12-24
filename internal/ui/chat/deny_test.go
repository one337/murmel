package chat

import (
	"strings"
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

func denyState() bus.State {
	return bus.State{
		SelfSession: 1,
		Channels: map[uint32]bus.ChannelInfo{
			0: {ID: 0, Name: "Root"},
			4: {ID: 4, Name: "Quiet"},
			5: {ID: 5, Name: "Locked", PasswordNeeded: true},
			6: {ID: 6, ParentID: 5, Name: "Below"},
		},
		Users: map[uint32]bus.UserInfo{
			1: {Session: 1, Name: "me"},
			7: {Session: 7, Name: "anna"},
		},
	}
}

// Every kind of refusal from the server has its own line, except those
// answered elsewhere: one's own Enter, one's own Listen where the channel
// password is missing, and a missing certificate.
func TestDenialText(t *testing.T) {
	enter, muteDeafen, listen := int(gumble.PermissionEnter), int(gumble.PermissionMuteDeafen), int(gumble.PermissionListen)
	unnamed := 0x1000 // no Mumble permission
	for _, tt := range []struct {
		name string
		ev   bus.PermissionDenied
		want string // "" = no line
	}{
		{"own permission", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 4, Permission: muteDeafen},
			"You do not have the “Mute/Deafen” permission in Quiet."},
		{"own permission, no session", bus.PermissionDenied{Reason: bus.DenyPermission, ChannelID: 0, Permission: muteDeafen},
			"You do not have the “Mute/Deafen” permission in Root."},
		{"own permission without a name", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 4, Permission: unnamed},
			"You are not allowed to do that in Quiet."},
		{"own Listen", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 4, Permission: listen},
			"You do not have the “Listen” permission in Quiet."},
		{"own Enter", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 4, Permission: enter}, ""},
		{"own Listen, password missing", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 5, Permission: listen}, ""},
		{"own Listen, password of the channel above missing", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 6, Permission: listen}, ""},
		{"another user's Listen, password missing", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 7, ChannelID: 5, Permission: listen},
			"anna does not have the “Listen” permission in Locked."},
		{"another user's Enter", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 7, ChannelID: 4, Permission: enter},
			"anna does not have the “Enter” permission in Quiet."},
		{"another user, unnamed permission", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 7, ChannelID: 4, Permission: unnamed},
			"anna is not allowed to do that in Quiet."},
		{"a user who left", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 9, ChannelID: 4, Permission: enter},
			"Another user does not have the “Enter” permission in Quiet."},
		{"a user who left, unnamed permission", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 9, ChannelID: 4, Permission: unnamed},
			"Another user is not allowed to do that in Quiet."},
		{"unknown channel", bus.PermissionDenied{Reason: bus.DenyPermission, Session: 1, ChannelID: 99, Permission: muteDeafen},
			"You do not have the “Mute/Deafen” permission in another channel."},
		{"missing certificate", bus.PermissionDenied{Reason: bus.DenyMissingCertificate}, ""},
		{"text too long", bus.PermissionDenied{Reason: bus.DenyTextTooLong}, "Message not delivered: message too long"},
		{"SuperUser", bus.PermissionDenied{Reason: bus.DenySuperUser}, "The SuperUser cannot be changed."},
		{"channel name", bus.PermissionDenied{Reason: bus.DenyInvalidChannelName}, "Invalid channel name."},
		{"user name", bus.PermissionDenied{Reason: bus.DenyInvalidUserName, Text: "a b"}, "Invalid user name: a b"},
		{"user name not given", bus.PermissionDenied{Reason: bus.DenyInvalidUserName}, "Invalid user name."},
		{"temporary channel", bus.PermissionDenied{Reason: bus.DenyTemporaryChannel}, "Not allowed in a temporary channel."},
		{"channel full", bus.PermissionDenied{Reason: bus.DenyChannelFull}, "The channel is full."},
		{"nesting limit", bus.PermissionDenied{Reason: bus.DenyNestingLimit}, "Channels cannot be nested any deeper on this server."},
		{"channel count", bus.PermissionDenied{Reason: bus.DenyChannelCountLimit}, "This server allows no more channels."},
		{"channel listeners", bus.PermissionDenied{Reason: bus.DenyChannelListenerLimit}, "This channel allows no more listeners."},
		{"own listeners", bus.PermissionDenied{Reason: bus.DenyUserListenerLimit}, "You cannot listen to any more channels."},
		{"H9K", bus.PermissionDenied{Reason: bus.DenyH9K}, "I'm sorry, Dave. I'm afraid I can't do that."},
		{"text", bus.PermissionDenied{Reason: bus.DenyText, Text: "Not in this channel"}, "Refused by the server: Not in this channel"},
		{"text without text", bus.PermissionDenied{Reason: bus.DenyText}, "Refused by the server."},
		{"unknown kind", bus.PermissionDenied{Reason: bus.DenyUnknown, Text: "Try later"}, "Refused by the server: Try later"},
		{"unknown kind without text", bus.PermissionDenied{Reason: bus.DenyUnknown}, "Refused by the server."},
	} {
		got, ok := denialText(tt.ev, denyState())
		if !ok {
			got = ""
		}
		if got != tt.want || ok != (tt.want != "") {
			t.Errorf("%s: got %q (line %v), want %q", tt.name, got, ok, tt.want)
		}
	}
}

// The second wrong channel password is told in a quiet line, for joining
// and for listening in.
func TestWrongPasswordText(t *testing.T) {
	for _, tt := range []struct {
		ev   bus.ChannelPasswordWrong
		want string
	}{
		{bus.ChannelPasswordWrong{ChannelID: 5}, "Entering Locked was refused: password not accepted."},
		{bus.ChannelPasswordWrong{ChannelID: 5, Listen: true}, "Listening in on Locked was refused: password not accepted."},
		{bus.ChannelPasswordWrong{ChannelID: 99, Listen: true}, "Listening in on another channel was refused: password not accepted."},
	} {
		if got := wrongPasswordText(tt.ev, denyState()); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.ev, got, tt.want)
		}
	}
}

// A link's channel is named with those around it, on one line and not
// endlessly.
func TestRegisteredNameText(t *testing.T) {
	want := "This server knows you as Alex: your certificate is registered here under that name. The username 100% Simon of the connection does not apply here."
	if got := registeredNameText(bus.RegisteredNameUsed{Name: "Alex", Username: "100% Simon"}); got != want {
		t.Errorf("got %q", got)
	}
}

func TestMissingChannelText(t *testing.T) {
	for _, tt := range []struct {
		path []string
		want string
	}{
		{[]string{"Games"}, "The channel “Games” from the link does not exist on this server."},
		{[]string{"Games", "Chess"}, "The channel “Games / Chess” from the link does not exist on this server."},
		{[]string{"a\n\n b", "c\t"}, "The channel “a b / c” from the link does not exist on this server."},
		{[]string{strings.Repeat("ä", 81)}, "The channel “" + strings.Repeat("ä", 79) + "…” from the link does not exist on this server."},
		{[]string{strings.Repeat("ä", 80)}, "The channel “" + strings.Repeat("ä", 80) + "” from the link does not exist on this server."},
	} {
		if got := missingChannelText(tt.path); got != tt.want {
			t.Errorf("%q: %q, want %q", tt.path, got, tt.want)
		}
	}
}
