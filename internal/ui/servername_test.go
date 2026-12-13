package ui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/atspitest"
)

const (
	demoAddress = "a-rather-long-name.voice.example:64750"
	demoHost    = "a-rather-long-name.voice.example"
)

// serverShown is how the window names the connected server.
type serverShown struct{ title, page, tooltip string }

func waitServerShown(t *testing.T, app *App, what string, want serverShown) {
	t.Helper()
	waitMain(t, what, func() bool {
		w := app.window
		return want == serverShown{w.serverTitle.Title(), w.sidebarPage.Title(), w.serverTitle.TooltipText()}
	})
}

// The sidebar header calls the server by its label, or by its host without
// one; the whole address is in the tooltip. It follows a changed label and
// says "Murmel" once the connection ended.
func TestGTKHeaderNamesTheServer(t *testing.T) {
	needGTK(t)
	for _, end := range []bus.Event{bus.Disconnected{Reason: bus.DisconnectUser}, bus.ConnectError{}} {
		app, b := testApp(t)
		none := serverShown{i18n.Tr("Murmel"), i18n.Tr("Murmel"), ""}
		waitServerShown(t, app, "not connected", none)
		b.Emit(bus.Connected{SelfSession: 5})
		b.Emit(bus.ConnectionInfo{Address: demoAddress, Label: "Demo <b>&"})
		waitServerShown(t, app, "the label", serverShown{"Demo <b>&", "Demo <b>&", demoAddress})
		b.Emit(bus.ConnectionInfo{Address: demoAddress, Label: "Renamed"})
		waitServerShown(t, app, "the new label", serverShown{"Renamed", "Renamed", demoAddress})
		b.Emit(bus.ConnectionInfo{Address: demoAddress})
		waitServerShown(t, app, "the host", serverShown{demoHost, demoHost, demoAddress})
		b.Emit(bus.ConnectionInfo{Address: demoAddress, Label: "Renamed"})
		waitServerShown(t, app, "the label again", serverShown{"Renamed", "Renamed", demoAddress})
		b.Emit(end)
		waitServerShown(t, app, "after the end", none)
	}
}

// The status dot's tooltip calls the server by its label, with the address
// on a line of its own, or by its address alone.
func TestGTKStatusTooltipNamesTheServer(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	b.Emit(bus.Connected{SelfSession: 5})
	for _, tt := range []struct{ label, want string }{
		{"Demo", "Connected to Demo\nAddress: " + demoAddress + "\nUser: Alex\nVoice: UDP"},
		{"", "Connected to " + demoAddress + "\nUser: Alex\nVoice: UDP"},
	} {
		b.Emit(bus.ConnectionInfo{Address: demoAddress, Label: tt.label, Username: "Alex", Transport: "udp"})
		waitMain(t, "the tooltip "+tt.want, func() bool {
			return app.window.status.dotHolder.TooltipText() == tt.want
		})
	}
}

// A reconnect calls the server by its label, as plain text, or by its
// address without one.
func TestGTKReconnectNamesTheServer(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	for _, tt := range []struct{ label, want string }{
		{"<b>a&b</b>", "Reconnecting to <b>a&b</b>…"},
		{"", "Reconnecting to " + demoAddress + "…"},
	} {
		b.Emit(bus.Reconnecting{Server: demoAddress, Label: tt.label, Next: time.Now()})
		waitMain(t, tt.want, func() bool {
			return app.window.empty.page.Description() == glib.MarkupEscapeText(tt.want)
		})
	}
}

// Screen readers get the server's label as the title of the sidebar and as
// the connection dot's name, both described by the address; without a label
// the title is the host. Nothing is left once the connection
// ended. Asked over AT-SPI.
func TestGTKServerNameOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKServerNameOverATSPI") {
		return
	}
	_, b := testApp(t)
	root := atspitest.Root(t)
	// wait waits until exactly one showing element with role is called
	// name, and is described by desc.
	wait := func(role, name, desc string) {
		t.Helper()
		var got []string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			got = nil
			for _, n := range root.Find(role, name) {
				if n.Showing() {
					got = append(got, n.Description())
				}
			}
			if len(got) == 1 && got[0] == desc {
				return
			}
		}
		t.Errorf("descriptions of the %s %q: %q, want only %q", role, name, got, desc)
	}
	wait("image", "Not connected", "")
	b.Emit(bus.Connected{SelfSession: 5})
	b.Emit(bus.ConnectionInfo{Address: demoAddress, Label: "Demo"})
	wait("group", "Demo", "Address: "+demoAddress)
	wait("image", "Connected to Demo", "Address: "+demoAddress)
	b.Emit(bus.ConnectionInfo{Address: demoAddress})
	wait("group", demoHost, "Address: "+demoAddress)
	wait("image", "Connected to "+demoAddress, "Address: "+demoAddress)
	b.Emit(bus.ConnectionInfo{Address: demoAddress, Label: "Demo"})
	wait("image", "Connected to Demo", "Address: "+demoAddress)
	b.Emit(bus.Disconnected{Reason: bus.DisconnectUser})
	wait("image", "Not connected", "")
	for _, n := range append(root.Find("", "Demo"), root.Find("group", "Murmel")...) {
		if n.Showing() && n.Description() != "" {
			t.Errorf("after the end the %s %q is described as %q", n.Role(), n.Name(), n.Description())
		}
	}
}
