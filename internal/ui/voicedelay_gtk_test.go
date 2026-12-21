package ui

import (
	"strings"
	"testing"

	"github.com/one337/murmel/internal/bus"
)

// Once voice has settled on TCP, the status dot turns yellow and its
// tooltip says why; a moment over TCP changes neither, and UDP or the end
// of the connection takes both back.
func TestGTKStatusDotShowsDelayedVoice(t *testing.T) {
	needGTK(t)
	const text = "UDP does not get through. Voice goes over TCP and may be delayed."
	app, b := testApp(t)
	b.Emit(bus.Connected{SelfSession: 5})
	info := func(transport string, delayed bool) bus.ConnectionInfo {
		return bus.ConnectionInfo{Address: demoAddress, Transport: transport, VoiceDelayed: delayed}
	}
	check := func(step, transport string, delayed bool) {
		t.Helper()
		waitMain(t, step, func() bool {
			return strings.Contains(app.window.status.dotHolder.TooltipText(), "Voice: "+transport)
		})
		onMain(func() {
			s := app.window.status
			if got := s.dot.HasCSSClass("delayed"); got != delayed || !s.dot.HasCSSClass("connected") {
				t.Errorf("%s: yellow %v, connected %v; want %v, true", step, got, s.dot.HasCSSClass("connected"), delayed)
			}
			if got := strings.Contains(s.dotHolder.TooltipText(), text); got != delayed {
				t.Errorf("%s: tooltip %q", step, s.dotHolder.TooltipText())
			}
		})
	}
	b.Emit(info("tcp", false))
	check("a moment over TCP", "TCP", false)
	b.Emit(info("tcp", true))
	waitMain(t, "the yellow dot", func() bool { return app.window.status.dot.HasCSSClass("delayed") })
	check("settled on TCP", "TCP", true)
	b.Emit(info("udp", false))
	check("back on UDP", "UDP", false)
	b.Emit(info("tcp", true))
	waitMain(t, "the yellow dot again", func() bool { return app.window.status.dot.HasCSSClass("delayed") })
	b.Emit(bus.Disconnected{Reason: bus.DisconnectUser})
	waitMain(t, "the red dot", func() bool { return app.window.status.dot.HasCSSClass("disconnected") })
	onMain(func() {
		if app.window.status.dot.HasCSSClass("delayed") {
			t.Error("the dot stays yellow without a connection")
		}
	})
}
