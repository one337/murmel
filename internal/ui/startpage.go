package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
)

// startPage is the content page shown while not connected: how to connect
// (with the saved connections to connect to at once, see quick), how the
// last connection ended, and an automatic reconnect while it runs.
type startPage struct {
	page *adw.StatusPage
	// quick holds the quick connections (filled by whoever knows the
	// saved connections); shown while it has rows and no reconnect runs.
	quick        *Slot
	quickRows    int
	reconnecting bool
	// main is Server Manager…, or Try Now during a reconnect: one button, so the
	// keyboard focus stays on it when the page changes.
	main *gtk.Button
	// cancel ends a reconnect; hidden otherwise.
	cancel *gtk.Button
	server string // the server a reconnect tries

	clock countdownClock
	// next is when the waiting attempt starts; stopTick ends the
	// countdown to it (nil while none runs).
	next     time.Time
	stopTick func()
	closed   bool // the window is gone: no more countdowns
}

// countdownClock tells the time and runs f once after d on the main loop; stop
// cancels f unless it ran.
type countdownClock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) (stop func())
}

// mainLoopClock is the real time, with timeouts of the GLib main loop.
type mainLoopClock struct{}

func (mainLoopClock) Now() time.Time { return time.Now() }

func (mainLoopClock) AfterFunc(d time.Duration, f func()) func() {
	ms := (d + time.Millisecond - 1) / time.Millisecond
	ran := false
	h := glib.TimeoutAdd(uint(max(ms, 0)), func() bool {
		ran = true
		f()
		return false
	})
	return func() {
		if !ran {
			glib.SourceRemove(h)
		}
	}
}

func newStartPage() *startPage {
	s := &startPage{page: adw.NewStatusPage(), clock: mainLoopClock{}}
	s.main = gtk.NewButton()
	s.main.AddCSSClass("suggested-action")
	s.main.AddCSSClass("pill")
	s.cancel = gtk.NewButtonWithLabel(i18n.Tr("Cancel"))
	s.cancel.AddCSSClass("pill")
	s.cancel.SetActionName("app.disconnect")

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 12)
	buttons.SetHAlign(gtk.AlignCenter)
	buttons.Append(s.main)
	buttons.Append(s.cancel)

	s.quick = newSlot()
	s.quick.holder.SetVExpand(false)
	s.quick.holder.SetVisible(false)
	content := gtk.NewBox(gtk.OrientationVertical, 36)
	content.Append(s.quick.holder)
	content.Append(buttons)

	s.page.SetIconName(settings.SchemaID)
	s.page.SetChild(content)
	s.notConnected()
	return s
}

// notConnected shows how to connect.
func (s *startPage) notConnected() {
	s.stopCountdown()
	s.page.SetTitle(i18n.Tr("Not connected"))
	s.page.SetDescription(i18n.Tr("Join a Mumble server to start talking."))
	s.setReconnecting(false)
}

// removal is how an operator removed the user from the server.
type removal struct {
	actor  string // "" if unknown
	reason string // "" if none given
}

// removed tells the user that an operator kicked or banned them. The
// operator's name and the reason come from the server and are shown as
// plain text.
func (s *startPage) removed(banned bool, r removal) {
	s.stopCountdown()
	if banned {
		s.page.SetTitle(i18n.Tr("Banned From the Server"))
	} else {
		s.page.SetTitle(i18n.Tr("Kicked From the Server"))
	}
	var lines []string
	if r.actor != "" {
		// TRANSLATORS: %s is the name of the operator who kicked or banned the user.
		lines = append(lines, fmt.Sprintf(i18n.Tr("By %s"), r.actor))
	}
	if r.reason != "" {
		// TRANSLATORS: %s is the reason the operator gave, as they typed it.
		lines = append(lines, fmt.Sprintf(i18n.Tr("Reason: %s"), r.reason))
	}
	s.page.SetDescription(glib.MarkupEscapeText(strings.Join(lines, "\n")))
	s.setReconnecting(false)
}

// serverDataError tells the user that Murmel closed the connection because
// data from the server could not be handled.
func (s *startPage) serverDataError() {
	s.stopCountdown()
	s.page.SetTitle(i18n.Tr("Connection Closed"))
	s.page.SetDescription(i18n.Tr("The connection was closed because of an error in the data from the server."))
	s.setReconnecting(false)
}

// waiting shows a reconnect to server (its label or address) whose next attempt starts at next,
// counting down the seconds until then. The countdown changes only the
// visible text: it is not announced, so a screen reader is not interrupted
// every second, and the focus stays where it is.
func (s *startPage) waiting(server string, next time.Time) {
	s.stopCountdown()
	s.server = server
	s.next = next
	s.page.SetTitle(i18n.Tr("Connection Lost"))
	s.setReconnecting(true)
	s.tick()
}

// tick shows the seconds left until the next attempt and plans the next
// change, or shows the attempt once no time is left.
func (s *startPage) tick() {
	s.stopTick = nil
	left := s.next.Sub(s.clock.Now())
	secs := int(math.Ceil(left.Seconds()))
	if secs < 1 || s.closed {
		s.attempting()
		return
	}
	s.page.SetDescription(fmt.Sprintf(i18n.TrN("Trying again in %d second.", "Trying again in %d seconds.", secs), secs))
	s.stopTick = s.clock.AfterFunc(left-time.Duration(secs-1)*time.Second, s.tick)
}

// stopCountdown ends the countdown to the next attempt, if one runs.
func (s *startPage) stopCountdown() {
	if s.stopTick != nil {
		s.stopTick()
		s.stopTick = nil
	}
}

// close ends the countdown for good: the window is gone.
func (s *startPage) close() {
	s.closed = true
	s.stopCountdown()
}

// attempting shows a reconnect attempt that is under way.
func (s *startPage) attempting() {
	s.stopCountdown()
	s.page.SetTitle(i18n.Tr("Connection Lost"))
	// TRANSLATORS: %s is the server's address or the user's own name for it.
	s.page.SetDescription(glib.MarkupEscapeText(fmt.Sprintf(i18n.Tr("Reconnecting to %s…"), s.server)))
	s.setReconnecting(true)
}

// setReconnecting switches the buttons between Server Manager… and Try Now with
// Cancel. The focus stays where it was, or moves from a hidden Cancel to
// the main button.
func (s *startPage) setReconnecting(on bool) {
	s.reconnecting = on
	s.showQuick()
	if on {
		s.main.SetLabel(i18n.Tr("Try Now"))
		s.main.SetActionName("app.reconnect-now")
	} else {
		s.main.SetLabel(i18n.Tr("Server Manager…"))
		s.main.SetActionName("app.connect")
		if s.cancel.IsFocus() {
			s.main.GrabFocus()
		}
	}
	s.cancel.SetVisible(on)
}

// setQuickRows says how many quick connections the slot shows.
func (s *startPage) setQuickRows(n int) {
	s.quickRows = n
	s.showQuick()
}

// showQuick shows the quick connections unless there are none or a
// reconnect runs. Server Manager… is the suggested action only without
// them; Try Now always is.
func (s *startPage) showQuick() {
	shown := s.quickRows > 0 && !s.reconnecting
	s.quick.holder.SetVisible(shown)
	if shown {
		s.main.RemoveCSSClass("suggested-action")
	} else {
		s.main.AddCSSClass("suggested-action")
	}
}
