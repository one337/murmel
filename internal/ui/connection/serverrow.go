package connection

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
)

// Servers are pinged (Mumble's UDP ping, which also reports the user
// count) while their rows are on screen.
const (
	savedPingEvery    = 15 * time.Second
	savedPingTimeout  = 2 * time.Second
	savedPingInterval = 500 * time.Millisecond // resend within the timeout
	// savedPingLimit is how many servers are pinged at once, by all lists
	// of saved connections together (the start page may list them all).
	savedPingLimit = 4
)

// serverRow shows a saved connection: its name and address, and the
// server's answer to pings (users online and a status dot like the
// connection dot of the main window; version and round trip in the
// tooltip). Every list of saved connections builds its rows from it and
// adds its own prefixes and suffixes after the status.
type serverRow struct {
	entry  settings.ServerEntry
	row    *adw.ActionRow
	users  *gtk.Label // "5/100" from the server's ping answer
	dot    *gtk.Box   // green: answers, red: no answer, grey: checking
	marks  *gtk.Box   // the dot and what a list adds beside it
	status *gtk.Box   // the users and the marks
	// version is the server version the last ping answer reported (0
	// before one): the next ping takes that version's format.
	version atomic.Uint64
}

func newServerRow(e settings.ServerEntry) *serverRow {
	r := &serverRow{row: adw.NewActionRow()}
	r.row.SetUseMarkup(false) // the name and host are the user's text
	// Long names and addresses wrap to a second line before they are cut.
	r.row.SetTitleLines(2)
	r.row.SetSubtitleLines(2)
	r.setEntry(e)

	r.users = gtk.NewLabel("")
	r.users.AddCSSClass("caption")
	r.users.AddCSSClass("numeric")
	r.users.AddCSSClass("dimmed")
	r.users.SetVisible(false)
	r.dot = gtk.NewBox(gtk.OrientationHorizontal, 0)
	r.dot.AddCSSClass("status-dot")
	r.dot.AddCSSClass("checking")
	r.dot.SetVAlign(gtk.AlignCenter)
	r.status = gtk.NewBox(gtk.OrientationHorizontal, 10)
	r.status.AddCSSClass("server-status")
	r.status.SetVAlign(gtk.AlignCenter)
	r.status.Append(r.users)
	r.marks = gtk.NewBox(gtk.OrientationHorizontal, 10)
	r.marks.Append(r.dot)
	r.status.Append(r.marks)
	r.status.SetTooltipText(i18n.Tr("Checking the server…"))
	r.row.AddSuffix(r.status)
	return r
}

// setEntry shows the name and address of the saved connection e.
func (r *serverRow) setEntry(e settings.ServerEntry) {
	r.entry = e
	title, subtitle := rowTitles(e)
	r.row.SetTitle(title)
	r.row.SetSubtitle(subtitle)
}

// setNarrow puts the users above the marks (narrow) or beside them.
func (r *serverRow) setNarrow(narrow bool) {
	if narrow {
		r.status.SetOrientation(gtk.OrientationVertical)
		r.status.SetSpacing(4)
		r.users.SetHAlign(gtk.AlignEnd)
		r.marks.SetHAlign(gtk.AlignEnd)
		return
	}
	r.status.SetOrientation(gtk.OrientationHorizontal)
	r.status.SetSpacing(10)
	r.users.SetHAlign(gtk.AlignFill)
	r.marks.SetHAlign(gtk.AlignFill)
}

// rowTitles is what the row of a saved connection shows: its label, or
// without one its host, over username@address (nothing when that only
// repeats the title).
func rowTitles(e settings.ServerEntry) (title, subtitle string) {
	title, subtitle = e.Label, savedName(e.Username, e.Host, e.Port)
	if title == "" {
		title = e.Host
	}
	if subtitle == title {
		subtitle = ""
	}
	return title, subtitle
}

// checking shows that the server is being checked (no answer yet).
func (r *serverRow) checking() {
	r.dot.RemoveCSSClass("connected")
	r.dot.RemoveCSSClass("disconnected")
	r.dot.AddCSSClass("checking")
	r.users.SetVisible(false)
	r.status.SetTooltipText(i18n.Tr("Checking the server…"))
}

// pingSlots is a free place for one ping each; a ping takes one for its
// whole time.
type pingSlots chan struct{}

// pingSlots returns the controller's places for pings, shared by every
// list of saved connections.
func (c *Controller) pingSlots() pingSlots {
	c.pingOnce.Do(func() { c.pings = make(pingSlots, savedPingLimit) })
	return c.pings
}

// pinger pings the servers of a list of saved connections while the list
// is on screen. Main loop only.
type pinger struct {
	slots pingSlots
	rows  func() []*serverRow
	ctx   context.Context // while the list is on screen, nil otherwise
	stop  context.CancelFunc
}

// pingWhileShown pings the servers of rows while list is on screen. The
// signals of list hold rows, so rows must not hold list.
func (c *Controller) pingWhileShown(list gtk.Widgetter, rows func() []*serverRow) *pinger {
	p := &pinger{slots: c.pingSlots(), rows: rows}
	w := gtk.BaseWidget(list)
	w.ConnectMap(p.start)
	w.ConnectUnmap(p.end)
	return p
}

func (p *pinger) start() {
	p.ctx, p.stop = context.WithCancel(context.Background())
	go pingLoop(p.ctx, p.slots, p.rows)
}

func (p *pinger) end() {
	if p.stop != nil {
		p.stop()
	}
	p.ctx, p.stop = nil, nil
}

// ping pings the server of r, new in the list or with a new address, if
// the list is on screen.
func (p *pinger) ping(r *serverRow) {
	if p.ctx != nil {
		go pingRow(p.ctx, p.slots, r)
	}
}

// pingLoop pings the servers of the rows that rows returns (called on the
// main loop) now and then every savedPingEvery until ctx ends, at most
// savedPingLimit at once with the other lists.
func pingLoop(ctx context.Context, slots pingSlots, rows func() []*serverRow) {
	for {
		next := make(chan []*serverRow, 1)
		glib.IdleAdd(func() bool {
			next <- rows()
			return false
		})
		var list []*serverRow
		select {
		case list = <-next:
		case <-ctx.Done():
			return
		}
		for _, r := range list {
			go pingRow(ctx, slots, r)
		}
		select {
		case <-time.After(savedPingEvery):
		case <-ctx.Done():
			return
		}
	}
}

// pingRow pings the server of r once a place is free and shows the answer
// while ctx lasts; the ping ends with ctx, so a list that is gone does not
// wait for its timeout.
func pingRow(ctx context.Context, slots pingSlots, r *serverRow) {
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	resp, err := r.ping(ctx)
	<-slots
	glib.IdleAdd(func() bool {
		if ctx.Err() == nil {
			r.showPing(resp, err)
		}
		return false
	})
}

// ping pings the server of r in the format of the version its last answer
// reported, and keeps the version of this answer.
func (r *serverRow) ping(ctx context.Context) (*gumble.PingResponse, error) {
	addr := net.JoinHostPort(r.entry.Host, strconv.Itoa(r.entry.Port))
	resp, err := gumble.PingVersion(ctx, addr, r.version.Load(), savedPingInterval, savedPingTimeout)
	if err == nil {
		r.version.Store(resp.Version.Full())
	}
	return resp, err
}

// showPing shows a ping answer: users and round trip, or that the server
// did not answer.
func (r *serverRow) showPing(resp *gumble.PingResponse, err error) {
	r.dot.RemoveCSSClass("checking")
	if err != nil || resp == nil {
		r.dot.RemoveCSSClass("connected")
		r.dot.AddCSSClass("disconnected")
		r.users.SetVisible(false)
		r.status.SetTooltipText(i18n.Tr("The server did not answer. It may be offline, or it does not answer pings."))
		return
	}
	r.dot.RemoveCSSClass("disconnected")
	r.dot.AddCSSClass("connected")
	ms := max(int(resp.Ping.Round(time.Millisecond)/time.Millisecond), 1)
	r.users.SetVisible(true)
	r.users.SetText(fmt.Sprintf("%d/%d", resp.ConnectedUsers, resp.MaximumUsers))
	major, minor, _ := resp.Version.SemanticVersion()
	r.status.SetTooltipText(fmt.Sprintf(i18n.Tr("Mumble %d.%d · %d of %d users · %d ms"),
		major, minor, resp.ConnectedUsers, resp.MaximumUsers, ms))
}
