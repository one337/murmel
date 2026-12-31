// Package clicktest lets tests press the pointer's buttons for real:
// through the XTEST extension of the test's own X server, so that GTK
// sorts out which gestures get the click, as for a user's.
package clicktest

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Center is the middle of w on the screen of a test's X server, which has
// no window manager and so puts every window into its top left corner; ok
// is false until w has its place there. Main loop only.
func Center(w gtk.Widgetter) (x, y int, ok bool) {
	b := gtk.BaseWidget(w)
	n := b.Native()
	if n == nil || !b.Mapped() || b.Width() == 0 {
		return 0, 0, false
	}
	p, ok := b.ComputePoint(n, graphene.NewPointAlloc().Init(float32(b.Width())/2, float32(b.Height())/2))
	if !ok {
		return 0, 0, false
	}
	dx, dy := n.SurfaceTransform()
	return int(float64(p.X()) + dx), int(float64(p.Y()) + dy), true
}

// Click moves the pointer to x, y on the screen and presses and releases
// its first button there.
func Click(x, y int) error { return send(1, x, y, y) }

// MiddleClick is Click with the middle button.
func MiddleClick(x, y int) error { return send(2, x, y, y) }

// Drag presses the first button at x, y, moves the pointer straight down to
// toY and releases the button there.
func Drag(x, y, toY int) error { return send(1, x, y, toY) }

// Keys of the X server of a test, which has the default US keyboard.
const (
	KeyEscape = 9
	KeyReturn = 36
	KeyR      = 27
	KeyA      = 38
	KeyUp     = 111
	KeyDown   = 116
	KeyMenu   = 135
	KeyF      = 41
	keyCtrl   = 37
	KeyShift  = 50
)

// Press presses and releases keys, one after the other; the window with
// the input focus gets them.
func Press(keys ...byte) error { return fake(presses(keys), 0) }

// PressCtrl is Press with Ctrl held.
func PressCtrl(keys ...byte) error { return pressHolding(keys, keyCtrl) }

// PressCtrlShift is Press with Ctrl and Shift held.
func PressCtrlShift(keys ...byte) error { return pressHolding(keys, keyCtrl, KeyShift) }

func pressHolding(keys []byte, held ...byte) error {
	const press, release = 2, 3
	var events []event
	for _, k := range held {
		events = append(events, event{press, k, 0, 0})
	}
	events = append(events, presses(keys)...)
	for _, k := range held {
		events = append(events, event{release, k, 0, 0})
	}
	return fake(events, 0)
}

func presses(keys []byte) (events []event) {
	const press, release = 2, 3
	for _, k := range keys {
		events = append(events, event{press, k, 0, 0}, event{release, k, 0, 0})
	}
	return events
}

// send presses button at x, y and releases it at x, toY.
func send(button byte, x, y, toY int) error {
	const press, release, motion = 4, 5, 6
	events := []event{{motion, 0, x, y}, {press, button, x, y}}
	for at, step := y, 5; at != toY; {
		if at += step; at > toY {
			at = toY
		}
		events = append(events, event{motion, 0, x, at})
	}
	wait := time.Duration(0)
	if toY != y {
		wait = 20 * time.Millisecond // a drag takes its time
	}
	return fake(append(events, event{release, button, x, toY}), wait)
}

// event is a key or button pressed or released, or the pointer moved.
type event struct {
	kind, detail byte
	x, y         int
}

// fake sends events with a pause after each.
func fake(events []event, wait time.Duration) error {
	c, err := dial(os.Getenv("DISPLAY"))
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	opcode, err := xtest(c)
	if err != nil {
		return err
	}
	for _, ev := range events {
		if _, err := c.Write(fakeInput(opcode, ev.kind, ev.detail, ev.x, ev.y)); err != nil {
			return err
		}
		time.Sleep(wait)
	}
	// The answer to a request comes after everything before it is done.
	if _, err := c.Write([]byte{43, 0, 1, 0}); err != nil { // GetInputFocus
		return err
	}
	_, err = reply(c)
	return err
}

// dial connects to the X server display, a local one without a password
// or with the one in XAUTHORITY.
func dial(display string) (net.Conn, error) {
	num, _, _ := strings.Cut(strings.TrimPrefix(display, ":"), ".")
	if num == "" || !strings.HasPrefix(display, ":") {
		return nil, fmt.Errorf("no local X server in DISPLAY %q", display)
	}
	c, err := net.Dial("unix", "/tmp/.X11-unix/X"+num) //nolint:gosec // the test's own X server
	if err != nil {
		return nil, err
	}
	name, key := cookie(os.Getenv("XAUTHORITY"), num)
	hello := []byte{'l', 0, 11, 0, 0, 0}
	hello = binary.LittleEndian.AppendUint16(hello, u16(len(name)))
	hello = binary.LittleEndian.AppendUint16(hello, u16(len(key)))
	hello = append(hello, 0, 0)
	hello = append(append(hello, pad(name)...), pad(key)...)
	head := make([]byte, 8)
	if _, err = c.Write(hello); err == nil {
		_, err = io.ReadFull(c, head)
	}
	if err == nil {
		_, err = io.CopyN(io.Discard, c, 4*int64(binary.LittleEndian.Uint16(head[6:])))
	}
	if err == nil && head[0] != 1 {
		err = errors.New("the X server refused the connection")
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// cookie is the entry for the display num in the X authority file.
func cookie(file, num string) (name, key []byte) {
	data, _ := os.ReadFile(file) //nolint:gosec // the test's own X authority file
	next := func() []byte {
		if len(data) < 2 {
			data = nil
			return nil
		}
		n := int(binary.BigEndian.Uint16(data))
		data = data[2:]
		n = min(n, len(data))
		f := data[:n]
		data = data[n:]
		return f
	}
	for len(data) > 4 {
		data = data[2:] // the address family
		next()          // the address
		display := string(next())
		name, key = next(), next()
		if display == num || display == "" {
			return name, key
		}
	}
	return nil, nil
}

// xtest is the opcode of the server's XTEST extension.
func xtest(c net.Conn) (byte, error) {
	if _, err := c.Write([]byte{98, 0, 4, 0, 5, 0, 0, 0, 'X', 'T', 'E', 'S', 'T', 0, 0, 0}); err != nil {
		return 0, err
	}
	r, err := reply(c)
	if err != nil {
		return 0, err
	}
	if r[8] == 0 {
		return 0, errors.New("the X server has no XTEST extension")
	}
	return r[9], nil
}

func fakeInput(opcode, kind, detail byte, x, y int) []byte {
	r := make([]byte, 36)
	r[0], r[1], r[2] = opcode, 2, 9
	r[4], r[5] = kind, detail
	binary.LittleEndian.PutUint16(r[24:], u16(x))
	binary.LittleEndian.PutUint16(r[26:], u16(y))
	return r
}

// u16 is n as the protocol sends it.
func u16(n int) uint16 {
	return uint16(n) //nolint:gosec // lengths of a key and places on a screen fit
}

// reply reads one answer without further data, past the events the server
// tells every client (a changed keyboard).
func reply(c net.Conn) ([]byte, error) {
	r := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c, r); err != nil {
			return nil, err
		}
		if r[0] <= 1 {
			break
		}
	}
	if r[0] != 1 {
		return nil, fmt.Errorf("the X server answered with error %d", r[1])
	}
	return r, nil
}

func pad(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b[:len(b):len(b)], 0)
	}
	return b
}
