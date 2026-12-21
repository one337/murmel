package connection

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/searchprovider"
)

// SearchShown is the connection the user interface shows, for the GNOME
// Shell search (ok false: none). Main loop only.
func (c *Controller) SearchShown() (searchprovider.Shown, bool) {
	host, port, user, ok := c.shownConnection()
	if !ok {
		return searchprovider.Shown{}, false
	}
	return searchprovider.Shown{Host: host, Port: port, Username: user, Name: c.shownName(host, port, user)}, true
}

// ConnectFromSearch connects to the saved connection e, chosen in the GNOME
// Shell search; front tells whether the window was active once the
// overview closed. The connection already shown stays as it is (show
// true: the window comes forward), and behind another window a
// notification tells so; a click there brings the window. While connected
// to another server it asks first: Enter in the overview chooses the first
// result, which must not end a conversation unasked. With the window behind another one it
// asks by notification instead, and a connection it starts tells its
// outcome by notification.
func (c *Controller) ConnectFromSearch(e settings.ServerEntry, front bool) (show bool) {
	host, port, user, ok := c.shownConnection()
	c.switchOffer, c.searchWatch = nil, nil
	switch {
	case !ok:
		c.withdrawSearchNotice()
		if !front {
			c.watchSearch(e)
		}
		c.connectSaved(e)
	case sameAccount(e, host, port, user):
		if name, _ := rowTitles(e); !front && c.sendSearchNotice(alreadyConnectedTo(name)) {
			return false
		}
		c.withdrawSearchNotice()
		return true
	default:
		shown := c.shownName(host, port, user)
		if !front && c.offerSwitch(e, shown) {
			return false
		}
		c.withdrawSearchNotice()
		c.confirmSwitch(e, shown)
	}
	return false
}

// UseSearchNotices sends the search notices with send and withdraws them
// with withdraw (the application's). Without them a search result asks
// in the window.
func (c *Controller) UseSearchNotices(send func(ui.SearchNotice) bool, withdraw func()) {
	c.notices = searchNotices{send: send, withdraw: withdraw}
}

// searchNotices sends and withdraws the search notice; send reports
// whether it went out.
type searchNotices struct {
	send     func(ui.SearchNotice) bool
	withdraw func()
}

// searchWatch is a connection chosen in the search while the window
// stayed behind: its outcome is told by notification until it is known.
type searchWatch struct {
	addr, username string
	name           string // the saved connection's title
}

// sendSearchNotice sends n in place of the search notice showing and
// reports whether it went out.
func (c *Controller) sendSearchNotice(n ui.SearchNotice) bool {
	if c.notices.send == nil || !c.notices.send(n) {
		return false
	}
	c.noticeShown = true
	return true
}

// withdrawSearchNotice takes back the search notice that may be showing.
func (c *Controller) withdrawSearchNotice() {
	if !c.noticeShown {
		return
	}
	c.noticeShown = false
	if c.notices.withdraw != nil {
		c.notices.withdraw()
	}
}

// offerSwitch asks by notification whether to leave the server called
// shown for the saved connection e; false when it could not be sent. A
// question in the window about an earlier result is closed.
func (c *Controller) offerSwitch(e settings.ServerEntry, shown string) bool {
	target, _ := rowTitles(e)
	if !c.sendSearchNotice(ui.SearchNotice{
		// TRANSLATORS: Notification title; %s is the server chosen in the
		// GNOME search.
		Title: fmt.Sprintf(i18n.Tr("Switch to “%s”?"), target),
		// TRANSLATORS: %s is the server Murmel is connected to.
		Body:   fmt.Sprintf(i18n.Tr("Disconnects “%s”."), shown),
		Switch: true,
	}) {
		return false
	}
	if c.switchAlert != nil {
		c.switchAlert.ForceClose()
	}
	c.switchOffer = &e
	return true
}

// offered is the saved connection the switch offer names, as long as the
// offer holds: Murmel still shows the connection it would end and the
// saved connection still exists.
func (c *Controller) offered() (settings.ServerEntry, bool) {
	o := c.switchOffer
	if o == nil {
		return settings.ServerEntry{}, false
	}
	host, port, user, ok := c.shownConnection()
	if !ok || sameAccount(*o, host, port, user) || !c.stillSaved(*o) {
		return settings.ServerEntry{}, false
	}
	return *o, true
}

// stillSaved reports whether e is among the saved connections.
func (c *Controller) stillSaved(e settings.ServerEntry) bool {
	for _, s := range c.settings.Servers() {
		if sameAccount(s, e.Host, e.Port, e.Username) {
			return true
		}
	}
	return false
}

// ShowSwitch asks in the window whether to switch to the server the
// switch offer names (a click on the offer).
func (c *Controller) ShowSwitch() {
	e, ok := c.offered()
	c.switchOffer = nil
	c.withdrawSearchNotice()
	if !ok {
		return
	}
	host, port, user, _ := c.shownConnection()
	c.confirmSwitch(e, c.shownName(host, port, user))
}

// SwitchNow switches to the server the switch offer names without asking
// again (the offer's button); the window stays where it is. It reports
// false when the offer no longer holds.
func (c *Controller) SwitchNow() bool {
	e, ok := c.offered()
	c.switchOffer = nil
	c.withdrawSearchNotice()
	if !ok {
		return false
	}
	c.watchSearch(e)
	c.connectSaved(e)
	return true
}

// dropStaleOffer withdraws a switch offer that no longer holds: the shown
// connection ended or the chosen one was removed.
func (c *Controller) dropStaleOffer() {
	if c.switchOffer == nil {
		return
	}
	if _, ok := c.offered(); ok {
		return
	}
	c.switchOffer = nil
	c.withdrawSearchNotice()
}

// searchConnectionEnded withdraws, once the shown connection ends, the
// switch offer that would have ended it and the notice that told it was
// there. A connection the search is still starting keeps its notice.
func (c *Controller) searchConnectionEnded(bus.Disconnected) {
	if c.switchOffer != nil {
		c.dropStaleOffer()
		return
	}
	if c.searchWatch == nil {
		c.withdrawSearchNotice()
	}
}

// watchSearch tells the outcome of the connection to e by notification.
func (c *Controller) watchSearch(e settings.ServerEntry) {
	name, _ := rowTitles(e)
	c.searchWatch = &searchWatch{addr: net.JoinHostPort(e.Host, strconv.Itoa(e.Port)), username: e.Username, name: name}
}

// watched is the watch of the connection to addr as username, nil when
// that is not a connection the search started.
func (c *Controller) watched(addr, username string) *searchWatch {
	w := c.searchWatch
	if w == nil || !strings.EqualFold(w.addr, addr) || w.username != username {
		return nil
	}
	return w
}

// searchConnected tells that the connection the search started is there.
func (c *Controller) searchConnected(addr, username string) {
	w := c.watched(addr, username)
	if w == nil {
		return
	}
	c.searchWatch = nil
	c.sendSearchNotice(connectedTo(w.name))
}

// connectedTo tells that the connection to the server called name is
// there; a click brings the window forward.
func connectedTo(name string) ui.SearchNotice {
	// TRANSLATORS: Notification title; %s is the server chosen in the
	// GNOME search.
	return ui.SearchNotice{Title: fmt.Sprintf(i18n.Tr("Connected to “%s”"), name)}
}

// alreadyConnectedTo tells that Murmel was connected to the server called
// name before it was chosen; a click brings the window forward.
func alreadyConnectedTo(name string) ui.SearchNotice {
	// TRANSLATORS: Notification title; %s is the server chosen in the
	// GNOME search, which Murmel is connected to already.
	return ui.SearchNotice{Title: fmt.Sprintf(i18n.Tr("Already connected to “%s”"), name)}
}

// searchAsks tells that the connection the search started waits for an
// answer in the window (a certificate to trust, a password, a name).
func (c *Controller) searchAsks(addr, username string) {
	w := c.watched(addr, username)
	if w == nil {
		return
	}
	c.sendSearchNotice(ui.SearchNotice{
		// TRANSLATORS: Notification title; %s is the server chosen in the
		// GNOME search.
		Title: fmt.Sprintf(i18n.Tr("Connecting to “%s”"), w.name),
		Body:  i18n.Tr("Murmel needs an answer to connect."),
	})
}

// searchFailed tells that the connection the search started failed, with
// the error dialog's text.
func (c *Controller) searchFailed(addr, username, text string) {
	w := c.watched(addr, username)
	if w == nil {
		return
	}
	c.searchWatch = nil
	c.sendSearchNotice(ui.SearchNotice{
		// TRANSLATORS: Notification title; %s is the server chosen in the
		// GNOME search.
		Title: fmt.Sprintf(i18n.Tr("Could not connect to “%s”"), w.name),
		Body:  text,
	})
}

// confirmSwitch asks whether to leave the server called shown for the
// saved connection e. A newer question replaces an open one.
func (c *Controller) confirmSwitch(e settings.ServerEntry, shown string) {
	if c.switchAlert != nil {
		c.switchAlert.ForceClose()
	}
	target, _ := rowTitles(e)
	alert := adw.NewAlertDialog(i18n.Tr("Switch Server?"),
		// TRANSLATORS: The first %s is the server chosen in the GNOME search,
		// the second the server Murmel is connected to.
		fmt.Sprintf(i18n.Tr("Connecting to “%s” ends the connection to “%s”."), target, shown))
	alert.AddResponse("cancel", i18n.Tr("_Cancel"))
	alert.AddResponse("switch", i18n.Tr("_Switch"))
	alert.SetResponseAppearance("switch", adw.ResponseDestructive)
	alert.SetDefaultResponse("cancel")
	alert.SetCloseResponse("cancel")
	alert.ConnectResponse(func(response string) {
		if c.switchAlert == alert {
			c.switchAlert = nil
		}
		if response == "switch" {
			c.connectSaved(e)
		}
	})
	c.switchAlert = alert
	alert.Present(c.win)
}
