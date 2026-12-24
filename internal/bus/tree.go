package bus

// UI-originated tree events. These are the outbound half of the
// channel-tree contract: the tree widget renders state from the events in
// events.go and, when the user acts, emits the events below. A controller
// (internal/ui/channeltree/controller.go) translates the *Requested commands
// into protocol calls; other views consume the selection events.
//
// Like every bus event they are value-typed snapshots; handlers run on the
// GLib main loop in emit order.

// ChannelJoinRequested is emitted when the user activates a channel row
// (double-click or Enter in the wide tree, the Join button in the narrow
// drill-down). A controller moves the local user into the channel.
type ChannelJoinRequested struct {
	ChannelRef
}

// ChatTargetSelected is emitted when the tree selection changes. Exactly one
// of ChannelID / Session is non-zero: selecting a channel row targets the
// channel, selecting a user row targets a private conversation with that
// user. The chat composer binds its target to this event.
type ChatTargetSelected struct {
	// ChannelID is the selected channel ID (0 when a user is selected).
	ChannelID uint32
	// Session is the selected user's session ID (0 when a channel is
	// selected).
	Session uint32
	// Name is the target's display name at selection time (may go stale).
	Name string
}

// SelfMuteToggle is emitted when the user clicks the status-bar mute button
// or a self-mute menu action. The controller translates it into
// client.Self.SetSelfMuted(Muted).
type SelfMuteToggle struct {
	Muted bool
}

// SelfDeafenToggle is the same for the deafen button/action.
type SelfDeafenToggle struct {
	Deafened bool
}

// UserMoveRequested asks the controller to move Session into ChannelID
// when ToChannel is set (the root channel is ID 0), otherwise into the
// local user's current channel.
type UserMoveRequested struct {
	UserRef
	ChannelRef
	ToChannel bool
}

// UserMuteRequested asks the controller to server-mute or un-mute a user.
type UserMuteRequested struct {
	UserRef
	Muted bool
}

// UserUnsuppressRequested asks the controller to let a user speak who is
// suppressed in their channel. The server suppresses again on the next
// channel change.
type UserUnsuppressRequested struct {
	UserRef
}

// UserDeafenRequested asks the controller to server-deafen or un-deafen.
type UserDeafenRequested struct {
	UserRef
	Deafened bool
}

// UserPriorityRequested toggles a user's priority-speaker status.
type UserPriorityRequested struct {
	UserRef
	Priority bool
}

// ListeningStartRequested asks the controller to listen in on a channel
// oneself.
type ListeningStartRequested struct {
	ChannelRef
}

// ListeningStopRequested asks the controller to stop listening to
// channels oneself (all in one request).
type ListeningStopRequested struct {
	Channels []ChannelRef
}

// UserRegisterRequested asks the controller to register an unregistered user.
type UserRegisterRequested struct {
	UserRef
}

// UserStatsRequested asks the controller to fetch and display stats for a user.
type UserStatsRequested struct {
	UserRef
}

// UserVolumeChanged carries a local (client-side) volume adjustment for one
// remote user. The audio pipeline scales decoded PCM for that session.
// Volume is in [0.0, 2.0], where 1.0 = 100%.
type UserVolumeChanged struct {
	Session uint32
	Volume  float64
}

// ListeningVolumeRequested asks to play the channel one listens in on at
// Volume (1.0 = 100%): servers since Mumble 1.5 are told, with older ones
// it applies for this connection.
type ListeningVolumeRequested struct {
	ChannelRef
	Volume float64
}

// ListeningVolumesChanged carries the volume of each channel one listens
// in on that does not play at 1.0 (100%), by channel ID; each event
// replaces the previous one.
type ListeningVolumesChanged struct {
	Volumes map[uint32]float64
}

// ListenVolumesChanged carries the volume of voice that reaches oneself
// only through listening in on a channel, by speaking user's session, for
// servers before Mumble 1.5 (newer servers apply it themselves). The audio
// pipeline scales such voice (context "listen") by it; a session missing
// from Volumes plays at 1.0 (100%). Each event replaces the previous one.
type ListenVolumesChanged struct {
	Volumes map[uint32]float64
}

// ChannelStepRequested asks to join the channel Delta places away from
// the local user's in the channel tree's order (-1 previous, +1 next),
// skipping channels the user may not enter.
type ChannelStepRequested struct {
	Delta int
}

// UserLocalAudioRequested asks to set the local volume (0..2, 1 = 100 %)
// and the local mute of one remote user, for oneself only; the setting is
// remembered for that user on this server.
type UserLocalAudioRequested struct {
	UserRef
	Volume float64
	Muted  bool
}

// UserLocalAudioChanged reports a user's local volume and mute, after a
// request or when a remembered setting is applied to a user who appeared.
type UserLocalAudioChanged struct {
	Session uint32
	Volume  float64
	Muted   bool
}

// UserKickRequested asks the controller to kick a user from the server.
type UserKickRequested struct {
	UserRef
	Reason string
}

// UserBanRequested asks the controller to ban a user from the server.
type UserBanRequested struct {
	UserRef
	Reason string
}

// ChannelCreateRequested asks the controller to create a sub-channel.
type ChannelCreateRequested struct {
	ChannelRef // the parent
	Name       string
	Temporary  bool
}

// ChannelDeleteRequested asks the controller to remove a channel and its
// sub-channels from the server tree.
type ChannelDeleteRequested struct {
	ChannelRef
}

// ChannelEditRequested asks the controller to change a channel's
// properties. Nil fields stay unchanged.
type ChannelEditRequested struct {
	ChannelRef
	Name        *string
	Description *string
	Position    *int32
	MaxUsers    *uint32
}

// AccessTokenAdded gives the server an access token (a channel password)
// the user typed for the channel, and retries joining that channel with it,
// or with Listen listening in on it. With Remember the token is kept for the
// account once the server lets the user in with it; KeepFor names the
// channel to note for it when that is another one.
type AccessTokenAdded struct {
	ChannelRef
	Token    string
	Listen   bool
	Remember bool
	KeepFor  string
}

// ACLRequested asks the controller to fetch a channel's ACL from the server.
type ACLRequested struct {
	ChannelRef
}

// ACLSaveRequested asks the controller to write a modified ACL to the server.
type ACLSaveRequested struct {
	ChannelRef
	Inherits bool
	Groups   []ACLGroupInfo
	Rules    []ACLRuleInfo
}

// DisconnectRequested asks the controller to leave the server (user action).
// It also ends an automatic reconnect.
type DisconnectRequested struct{}

// ReconnectNowRequested asks a waiting automatic reconnect to try at once
// (user action).
type ReconnectNowRequested struct{}

// ChannelPermissionRequested asks the controller to query the local user's
// permissions in a channel; the answer arrives as ChannelUpdated.
type ChannelPermissionRequested struct {
	ChannelRef
}

// UserTextureRequested asks the controller to fetch a user's avatar (the
// server sent only its hash).
type UserTextureRequested struct {
	UserRef
}

// ChannelDescriptionRequested asks the controller to fetch a channel's
// long description (the server sent only its hash).
type ChannelDescriptionRequested struct {
	ChannelRef
}

// BanListRequested asks the controller to request the server ban list.
type BanListRequested struct {
	ConnRef
}

// UserListRequested asks the controller to request the registered user list.
type UserListRequested struct {
	ConnRef
}

// BanListWriteRequested asks the controller to write the given entries back to
// the server as the new ban list (replaces the full list).
type BanListWriteRequested struct {
	ConnRef
	Entries []BanEntry
}

// UserUnregisterRequested asks the controller to deregister the registered
// user UserID, if the server still knows them as Name: it gives the IDs of
// deregistered users to others.
type UserUnregisterRequested struct {
	ConnRef
	UserID uint32
	Name   string
}

func (ChannelJoinRequested) isBusEvent()        {}
func (ChatTargetSelected) isBusEvent()          {}
func (SelfMuteToggle) isBusEvent()              {}
func (SelfDeafenToggle) isBusEvent()            {}
func (UserMoveRequested) isBusEvent()           {}
func (UserMuteRequested) isBusEvent()           {}
func (UserUnsuppressRequested) isBusEvent()     {}
func (UserDeafenRequested) isBusEvent()         {}
func (UserPriorityRequested) isBusEvent()       {}
func (UserRegisterRequested) isBusEvent()       {}
func (ListeningStartRequested) isBusEvent()     {}
func (ListeningStopRequested) isBusEvent()      {}
func (UserStatsRequested) isBusEvent()          {}
func (UserVolumeChanged) isBusEvent()           {}
func (ListenVolumesChanged) isBusEvent()        {}
func (ListeningVolumeRequested) isBusEvent()    {}
func (ListeningVolumesChanged) isBusEvent()     {}
func (UserKickRequested) isBusEvent()           {}
func (UserBanRequested) isBusEvent()            {}
func (ChannelCreateRequested) isBusEvent()      {}
func (ChannelDeleteRequested) isBusEvent()      {}
func (ChannelEditRequested) isBusEvent()        {}
func (AccessTokenAdded) isBusEvent()            {}
func (ACLRequested) isBusEvent()                {}
func (ACLSaveRequested) isBusEvent()            {}
func (BanListRequested) isBusEvent()            {}
func (DisconnectRequested) isBusEvent()         {}
func (ReconnectNowRequested) isBusEvent()       {}
func (ChannelDescriptionRequested) isBusEvent() {}
func (UserTextureRequested) isBusEvent()        {}
func (ChannelPermissionRequested) isBusEvent()  {}
func (UserListRequested) isBusEvent()           {}
func (BanListWriteRequested) isBusEvent()       {}
func (UserUnregisterRequested) isBusEvent()     {}
func (UserLocalAudioRequested) isBusEvent()     {}
func (ChannelStepRequested) isBusEvent()        {}
func (UserLocalAudioChanged) isBusEvent()       {}
