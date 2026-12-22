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
func Click(x, y int) error { return send(x, y, y) }

// Drag presses the first button at x, y, moves the pointer straight down to
// toY and releases the button there.
func Drag(x, y, toY int) error { return send(x, y, toY) }

// send presses the first button at x, y and releases it at x, toY.
func send(x, y, toY int) error {
	c, err := dial(os.Getenv("DISPLAY"))
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	opcode, err := xtest(c)
	if err != nil {
		return err
	}
	const press, release, motion = 4, 5, 6
	type event struct {
		kind, button byte
		y            int
	}
	events := []event{{motion, 0, y}, {press, 1, y}}
	for at, step := y, 5; at != toY; {
		if at += step; at > toY {
			at = toY
		}
		events = append(events, event{motion, 0, at})
	}
	for _, ev := range append(events, event{release, 1, toY}) {
		if _, err := c.Write(fakeInput(opcode, ev.kind, ev.button, x, ev.y)); err != nil {
			return err
		}
		if toY != y {
			time.Sleep(20 * time.Millisecond) // a drag takes its time
		}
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

// reply reads one answer without further data.
func reply(c net.Conn) ([]byte, error) {
	r := make([]byte, 32)
	if _, err := io.ReadFull(c, r); err != nil {
		return nil, err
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
