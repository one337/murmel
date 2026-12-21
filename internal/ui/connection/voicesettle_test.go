package connection

import (
	"testing"
	"time"
)

// Voice counts as settled on TCP, or on UDP again, only after ten seconds
// without a break there: seen every five seconds, short changes and the
// start of a connection stay quiet.
func TestVoiceSettlesAfterTenSeconds(t *testing.T) {
	for _, c := range []struct{ name, seen, want string }{
		// One letter per report: t over TCP, u over UDP.
		{"UDP set up at the start", "tuuuu", "uuuuu"},
		{"never any UDP", "tttt", "uutt"},
		{"a short outage", "uuttuuu", "uuuuuuu"},
		{"an outage", "uutttt", "uuuutt"},
		{"back and forth", "uttuttuttu", "uuuuuuuuuu"},
		{"UDP comes back", "ttttuuuu", "uuttttuu"},
		{"UDP comes back for a moment", "ttttuuttt", "uuttttttt"},
	} {
		var s voiceSettle
		now := time.Unix(1000, 0)
		got := ""
		for _, way := range c.seen {
			if s.see(way == 't', now) {
				got += "t"
			} else {
				got += "u"
			}
			now = now.Add(connectionInfoInterval)
		}
		if got != c.want {
			t.Errorf("%s: %s settled as %s, want %s", c.name, c.seen, got, c.want)
		}
	}
}
