package chat

import (
	"slices"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/presence"
)

// listenLog feeds a connect and bus events through a presence tracker and
// returns the channel chat's log lines with the stored log switches. The
// local user is session 1 ("me").
func listenLog(stored map[string]bool, users []bus.UserInfo, events ...bus.Event) string {
	tracker := presence.NewTracker()
	var out []string
	enabled := func(e LogEvent) bool { return LogEnabled(stored, e) }
	names := map[uint32]string{1: "Lobby", 2: "Games", 3: "Quiet"}
	tracker.Listen(func(ev presence.Event) {
		out = append(out, logLines(ev, enabled, 1, func(id uint32) string { return names[id] })...)
	})
	tracker.OnConnected(bus.Connected{SelfSession: 1, Users: users})
	for _, ev := range events {
		switch ev := ev.(type) {
		case bus.UserAdded:
			tracker.OnUserAdded(ev)
		case bus.UserUpdated:
			tracker.OnUserUpdated(ev)
		case bus.UserRemoved:
			tracker.OnUserRemoved(ev)
		}
	}
	return strings.Join(out, " | ")
}

var (
	me   = bus.UserInfo{Session: 1, Name: "me", Channel: 1}
	anna = bus.UserInfo{Session: 7, Name: "anna", Channel: 2}
	bob  = bus.UserInfo{Session: 8, Name: "bob", Channel: 3}
)

func listening(u bus.UserInfo, channels ...uint32) bus.UserInfo {
	u.Listening = channels
	return u
}

func listenUpdate(u bus.UserInfo) bus.Event {
	return bus.UserUpdated{User: u, Changed: bus.UserChangeListening}
}

// Someone starting or stopping to listen to one's own channel is told;
// to another channel, or leaving the server while listening, is not.
func TestLogOthersListening(t *testing.T) {
	for _, tt := range []struct {
		name   string
		events []bus.Event
		want   string
	}{
		{"starts listening to my channel", []bus.Event{listenUpdate(listening(anna, 1))},
			"anna is now listening in on your channel"},
		{"stops listening to my channel", []bus.Event{listenUpdate(listening(anna, 1)), listenUpdate(anna)},
			"anna is now listening in on your channel | anna stopped listening in on your channel"},
		{"listens to another channel", []bus.Event{listenUpdate(listening(anna, 3))}, ""},
		{"adds another channel while listening", []bus.Event{listenUpdate(listening(anna, 1)), listenUpdate(listening(anna, 1, 3))},
			"anna is now listening in on your channel"},
		{"leaves the server while listening", []bus.Event{listenUpdate(listening(anna, 1)), bus.UserRemoved{Session: 7}},
			"anna is now listening in on your channel | anna disconnected from the server"},
	} {
		on := map[string]bool{string(LogServerDisconnect): true}
		if got := listenLog(on, []bus.UserInfo{me, anna}, tt.events...); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Connecting into, or moving to, a channel others listen to tells who
// they are; a channel nobody listens to says nothing.
func TestLogListenersOfMyChannel(t *testing.T) {
	users := []bus.UserInfo{me, listening(anna, 1), listening(bob, 1, 2)}
	if got := listenLog(nil, users); got != "Listening in on this channel: anna, bob" {
		t.Errorf("connected into Lobby: %q", got)
	}
	toGames := bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 2}, Changed: bus.UserChangeChannel}
	if got := listenLog(nil, users, toGames); got != "Listening in on this channel: anna, bob | You moved to Games | Listening in on this channel: bob" {
		t.Errorf("moved to Games: %q", got)
	}
	toQuiet := bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 3}, Changed: bus.UserChangeChannel}
	if got := listenLog(nil, []bus.UserInfo{me, anna}, toQuiet); got != "You moved to Quiet" {
		t.Errorf("moved to a channel nobody listens to: %q", got)
	}
}

// One's own listening is always told, also with every log switch off:
// when the server restores it after connecting, when it starts and when
// it stops.
func TestLogOwnListening(t *testing.T) {
	off := map[string]bool{}
	for _, e := range LogEvents {
		off[string(e)] = false
	}
	if got := listenLog(off, []bus.UserInfo{me}, listenUpdate(listening(me, 2, 3))); got != "You are listening in on Games | You are listening in on Quiet" {
		t.Errorf("restored after connecting: %q", got)
	}
	if got := listenLog(off, []bus.UserInfo{listening(me, 2)}); got != "You are listening in on Games" {
		t.Errorf("listening already when connecting: %q", got)
	}
	if got := listenLog(off, []bus.UserInfo{listening(me, 2)}, listenUpdate(listening(me, 2, 3))); got != "You are listening in on Games | You are listening in on Quiet" {
		t.Errorf("a second channel: %q", got)
	}
	if got := listenLog(off, []bus.UserInfo{listening(me, 2)}, listenUpdate(me)); got != "You are listening in on Games | You stopped listening in on Games" {
		t.Errorf("stopping: %q", got)
	}
	if got := listenLog(off, []bus.UserInfo{listening(me, 2, 3)}, listenUpdate(listening(me, 3))); got != "You are listening in on Games | You are listening in on Quiet | You stopped listening in on Games" {
		t.Errorf("stopping one of two: %q", got)
	}
	if got := listenLog(off, []bus.UserInfo{listening(me, 2), listening(anna, 2)}, listenUpdate(listening(anna))); got != "You are listening in on Games" {
		t.Errorf("another user stopping told: %q", got)
	}
}

// The switch "User listens in on your channel" is listed in the
// preferences, on by default, and turns off every line about others
// listening.
func TestLogListeningSwitch(t *testing.T) {
	if !slices.Contains(LogEvents, LogListening) {
		t.Error("the preferences do not list the switch")
	}
	if !LogDefault(LogListening) {
		t.Error("lines about listening are off by default")
	}
	if got := LogLabel(LogListening); got != "User listens in on your channel" {
		t.Errorf("label %q", got)
	}
	off := map[string]bool{string(LogListening): false}
	users := []bus.UserInfo{me, listening(anna, 1)}
	if got := listenLog(off, users, listenUpdate(anna), listenUpdate(listening(anna, 1))); got != "" {
		t.Errorf("with the switch off: %q", got)
	}
}
