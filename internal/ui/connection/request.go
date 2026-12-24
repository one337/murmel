package connection

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// Whatever the user asks of the server goes through request: it is sent
// only in the connection it was asked in, and only while the user or the
// channel it is about is still there (see bus.ServerRequest). A dialog or a
// menu may stay open longer than that: over a change of the server, or
// until somebody else has the number of a user who left.

// request runs send with the live client if that is the connection to
// means, with the channel or user to means; it reports whether it did. No
// other function hands a client to what the user asked for.
func (c *Controller) request(to bus.Addressee, send func(client *gumble.Client)) bool {
	sent := false
	c.withClient(func(client *gumble.Client) {
		if sent = to.In(client); sent {
			send(client)
		}
	})
	return sent
}

// onQuery sends the requests of type T, which only ask for something to
// show: when one is not sent, nobody needs to know.
func onQuery[T bus.ServerRequest](c *Controller, send func(client *gumble.Client, ev T)) {
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev T) {
		c.request(ev, func(client *gumble.Client) { send(client, ev) })
	})
}

// onAction is onQuery for what changes something: when it is not sent, the
// user is told.
func onAction[T bus.ServerRequest](c *Controller, send func(client *gumble.Client, ev T)) {
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev T) {
		if !c.request(ev, func(client *gumble.Client) { send(client, ev) }) {
			c.notSent(ev)
		}
	})
}

// notSent tells the user that something they asked for was not sent: the
// connection, user or channel it was for is gone.
func (c *Controller) notSent(ev bus.Event) {
	slog.Info("not sent: the connection, user or channel is gone", "request", fmt.Sprintf("%T", ev))
	// TRANSLATORS: One-line notification; keep it under about 40 characters.
	c.appBus.Emit(bus.NotSent{Text: i18n.Tr("Nothing sent: no longer up to date")})
}

func (c *Controller) subscribeRequests() {
	c.subscribeUserRequests()
	c.subscribeChannelRequests()

	onQuery(c, func(client *gumble.Client, _ bus.BanListRequested) { client.RequestBanList() })
	onQuery(c, func(client *gumble.Client, _ bus.UserListRequested) { client.RequestUserList() })
	onAction(c, func(client *gumble.Client, ev bus.BanListWriteRequested) {
		var list gumble.BanList
		for _, e := range ev.Entries {
			list.Add(e.Address, e.Mask, e.Reason, e.Duration)
		}
		client.Send(list)
	})
	c.subscribeUnregister()
}

func (c *Controller) subscribeUserRequests() {
	onAction(c, func(client *gumble.Client, ev bus.UserMoveRequested) {
		target := client.Users[ev.Session]
		if client.Self == nil || target.Channel == nil {
			return
		}
		to := client.Self.Channel
		if ev.ToChannel {
			to = client.Channels[ev.ChannelID]
		}
		if to == nil || to == target.Channel {
			return
		}
		target.Move(to)
	})
	onAction(c, func(client *gumble.Client, ev bus.UserMuteRequested) { client.Users[ev.Session].SetMuted(ev.Muted) })
	onAction(c, func(client *gumble.Client, ev bus.UserUnsuppressRequested) {
		client.Users[ev.Session].SetSuppressed(false)
	})
	onAction(c, func(client *gumble.Client, ev bus.UserDeafenRequested) {
		client.Users[ev.Session].SetDeafened(ev.Deafened)
	})
	onAction(c, func(client *gumble.Client, ev bus.UserPriorityRequested) {
		client.Users[ev.Session].SetPrioritySpeaker(ev.Priority)
	})
	onAction(c, func(client *gumble.Client, ev bus.UserRegisterRequested) { client.Users[ev.Session].Register() })
	onAction(c, func(client *gumble.Client, ev bus.UserKickRequested) { client.Users[ev.Session].Kick(ev.Reason) })
	onAction(c, func(client *gumble.Client, ev bus.UserBanRequested) { client.Users[ev.Session].Ban(ev.Reason) })
	onQuery(c, func(client *gumble.Client, ev bus.UserStatsRequested) { client.Users[ev.Session].RequestStats() })
	onQuery(c, func(client *gumble.Client, ev bus.UserTextureRequested) {
		if u := client.Users[ev.Session]; len(u.Texture) == 0 && len(u.TextureHash) > 0 {
			u.RequestTexture()
		}
	})
}

func (c *Controller) subscribeChannelRequests() {
	onAction(c, func(client *gumble.Client, ev bus.ChannelJoinRequested) {
		if client.Self != nil {
			client.Self.Move(client.Channels[ev.ChannelID])
		}
	})
	onAction(c, func(client *gumble.Client, ev bus.ListeningStartRequested) {
		if client.Self != nil {
			client.Self.Listen(client.Channels[ev.ChannelID])
		}
	})
	onAction(c, func(client *gumble.Client, ev bus.ListeningStopRequested) {
		if client.Self == nil {
			return
		}
		var chs []*gumble.Channel
		for _, ref := range ev.Channels {
			if ref.In(client) {
				chs = append(chs, client.Channels[ref.ChannelID])
			}
		}
		client.Self.StopListening(chs...)
	})
	onAction(c, func(client *gumble.Client, ev bus.ChannelCreateRequested) {
		client.Channels[ev.ChannelID].Add(ev.Name, ev.Temporary)
	})
	onAction(c, func(client *gumble.Client, ev bus.ChannelDeleteRequested) { client.Channels[ev.ChannelID].Remove() })
	onAction(c, func(client *gumble.Client, ev bus.ChannelEditRequested) {
		ch := client.Channels[ev.ChannelID]
		if ev.Name != nil {
			ch.SetName(*ev.Name)
		}
		if ev.Description != nil {
			ch.SetDescription(*ev.Description)
		}
		if ev.Position != nil {
			ch.SetPosition(*ev.Position)
		}
		if ev.MaxUsers != nil {
			ch.SetMaxUsers(*ev.MaxUsers)
		}
	})
	onAction(c, sendACL)
	onQuery(c, func(client *gumble.Client, ev bus.ACLRequested) { client.Channels[ev.ChannelID].RequestACL() })
	onQuery(c, func(client *gumble.Client, ev bus.ChannelPermissionRequested) {
		if ch := client.Channels[ev.ChannelID]; ch.Permission() == nil {
			ch.RequestPermission()
		}
	})
	onQuery(c, func(client *gumble.Client, ev bus.ChannelDescriptionRequested) {
		if ch := client.Channels[ev.ChannelID]; ch.Description == "" && len(ch.DescriptionHash) > 0 {
			ch.RequestDescription()
		}
	})
}

// sendACL writes a channel's rules and groups.
func sendACL(client *gumble.Client, ev bus.ACLSaveRequested) {
	acl := &gumble.ACL{
		Channel:  client.Channels[ev.ChannelID],
		Inherits: ev.Inherits,
	}
	for _, gi := range ev.Groups {
		g := &gumble.ACLGroup{
			Name:         gi.Name,
			InheritUsers: gi.InheritUsers,
			Inheritable:  gi.Inheritable,
			UsersAdd:     make(map[uint32]*gumble.ACLUser, len(gi.UsersAdd)),
			UsersRemove:  make(map[uint32]*gumble.ACLUser, len(gi.UsersRemove)),
		}
		for _, u := range gi.UsersAdd {
			g.UsersAdd[u.UserID] = &gumble.ACLUser{UserID: u.UserID, Name: u.Name}
		}
		for _, u := range gi.UsersRemove {
			g.UsersRemove[u.UserID] = &gumble.ACLUser{UserID: u.UserID, Name: u.Name}
		}
		acl.Groups = append(acl.Groups, g)
	}
	for _, ri := range ev.Rules {
		r := &gumble.ACLRule{
			AppliesCurrent:  ri.AppliesCurrent,
			AppliesChildren: ri.AppliesChildren,
			Granted:         gumble.Permission(ri.Granted),
			Denied:          gumble.Permission(ri.Denied),
		}
		if ri.GroupName != "" {
			r.Group = &gumble.ACLGroup{Name: ri.GroupName}
		} else if ri.UserID != 0 {
			r.User = &gumble.ACLUser{UserID: ri.UserID, Name: ri.UserName}
		}
		acl.Rules = append(acl.Rules, r)
	}
	client.Send(acl)
}

// unregisterWait is how long deregistering waits for the server's list.
const unregisterWait = 5 * time.Second

// subscribeUnregister deregisters users. The server gives the ID of a
// deregistered user to the next one it registers and does not report
// either, so its list is asked for first: only an ID that still has the
// same name is deregistered.
func (c *Controller) subscribeUnregister() {
	var waiting []bus.UserUnregisterRequested
	var timer glib.SourceHandle
	end := func() {
		waiting = nil
		removeSource(&timer)
	}
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev bus.UserUnregisterRequested) {
		if !c.request(ev, func(client *gumble.Client) {
			if len(waiting) == 0 {
				client.RequestUserList()
			}
		}) {
			c.notSent(ev)
			return
		}
		waiting = append(waiting, ev)
		if timer == 0 {
			timer = glib.TimeoutAdd(uint(unregisterWait/time.Millisecond), func() bool {
				timer = 0
				ev := waiting[0]
				end()
				c.notSent(ev)
				return false
			})
		}
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, func(ev bus.UserListFetched) {
		names := make(map[uint32]string, len(ev.Users))
		for _, u := range ev.Users {
			names[u.UserID] = u.Name
		}
		asked := waiting
		end()
		for _, r := range asked {
			if names[r.UserID] != r.Name || !c.request(r, func(client *gumble.Client) {
				u := &gumble.RegisteredUser{UserID: r.UserID}
				u.Deregister()
				client.Send(gumble.RegisteredUsers{u})
			}) {
				c.notSent(r)
			}
		}
	})
	bus.SubscribeCtx(c.appCtx, c.appBus, func(bus.Disconnected) {
		if len(waiting) > 0 {
			ev := waiting[0]
			end()
			c.notSent(ev)
		}
	})
}

// SendText implements chat.Sender. Called on the main loop.
func (c *Controller) SendText(channel bus.ChannelRef, user bus.UserRef, message string) error {
	if user.Session != 0 {
		if !c.request(user, func(client *gumble.Client) { client.Users[user.Session].Send(message) }) {
			return errors.New(i18n.Tr("the user is offline"))
		}
		return nil
	}
	if !c.request(channel, func(client *gumble.Client) { client.Channels[channel.ChannelID].Send(message, false) }) {
		return errors.New("not connected")
	}
	return nil
}
