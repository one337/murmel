package chat

import (
	"slices"
	"testing"
	"time"

	"github.com/one337/murmel/internal/bus"
)

// logTexts is the texts of the channel chat's log lines (main loop only).
func logTexts(v *View) []string {
	var out []string
	for _, r := range v.channel.hist.items {
		if r.st.kind == rowLog {
			out = append(out, r.st.content)
		}
	}
	return out
}

// The channel chat tells once when voice has settled on TCP and once when
// it is back on UDP; a new connection starts afresh, and after the line
// about a faulty packet none about TCP follows.
func TestGTKVoiceDelayInTheChat(t *testing.T) {
	needGTK(t)
	const (
		tcp    = "UDP does not get through. Voice goes over TCP and may be delayed."
		udp    = "Voice goes over UDP again."
		faulty = "Voice now goes over TCP because a UDP packet from the server was faulty."
	)
	v, b, _, _ := lockWindow(t, 600, perms(textAllowed), nil)
	report := func(delayed ...bool) {
		for _, d := range delayed {
			b.Emit(bus.ConnectionInfo{Address: "example.test:1", VoiceDelayed: d})
		}
	}
	expect := func(step string, want ...string) {
		t.Helper()
		waitUntil(t, step, func() bool { return len(logTexts(v)) >= len(want) })
		time.Sleep(100 * time.Millisecond)
		var got []string
		onMain(func() { got = logTexts(v) })
		if !slices.Equal(got, want) {
			t.Fatalf("%s: lines %q, want %q", step, got, want)
		}
	}
	report(false, false)
	expect("on UDP")
	report(true, true)
	expect("on TCP", tcp)
	report(false, false)
	expect("on UDP again", tcp, udp)
	report(true)
	expect("on TCP once more", tcp, udp, tcp)
	b.Emit(bus.Disconnected{Reason: bus.DisconnectUser})
	report(false)
	expect("a new connection", tcp, udp, tcp)
	b.Emit(bus.VoiceFallback{})
	report(true, true)
	expect("a faulty packet", tcp, udp, tcp, faulty)
}
