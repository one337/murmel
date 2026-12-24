package gumble

import (
	"net"
	"slices"
	"time"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleProto"
	"google.golang.org/protobuf/proto"
)

// BanList is a list of server ban entries.
//
// Whenever a ban is changed, it does not come into effect until the ban list
// is sent back to the server.
type BanList []*Ban

// Add creates a new ban list entry with the given parameters.
func (b *BanList) Add(address net.IP, mask net.IPMask, reason string, duration time.Duration) *Ban {
	ban := &Ban{
		Address:  address,
		Mask:     mask,
		Reason:   reason,
		Duration: duration,
	}
	*b = append(*b, ban)
	return ban
}

// Ban represents an entry in the server ban list.
//
// This type should not be initialized manually. Instead, create new ban
// entries using BanList.Add().
type Ban struct {
	// The banned IP address.
	Address net.IP
	// The IP mask that the ban applies to.
	Mask net.IPMask
	// The name of the banned user.
	Name string
	// The certificate hash of the banned user.
	Hash string
	// The reason for the ban.
	Reason string
	// The start time from which the ban applies.
	Start time.Time
	// How long the ban is for.
	Duration time.Duration

	unban bool
	// The entry as the server sent it, nil for a new ban.
	received *MumbleProto.BanList_BanEntry
}

func banFromEntry(entry *MumbleProto.BanList_BanEntry) *Ban {
	ban := &Ban{
		Address:  net.IP(entry.Address),
		Name:     entry.GetName(),
		Hash:     entry.GetHash(),
		Reason:   entry.GetReason(),
		Duration: time.Duration(entry.GetDuration()) * time.Second,
		received: entry,
	}
	if entry.Mask != nil {
		size := net.IPv4len * 8
		if len(ban.Address) == net.IPv6len {
			size = net.IPv6len * 8
		}
		ban.Mask = net.CIDRMask(int(*entry.Mask), size)
	}
	if entry.Start != nil {
		ban.Start, _ = time.Parse(time.RFC3339, *entry.Start)
	}
	return ban
}

// entry returns the ban for the server. One that is as the server sent it
// goes back exactly so, with what Ban has no field for.
func (b *Ban) entry() *MumbleProto.BanList_BanEntry {
	if b.received != nil {
		was := banFromEntry(b.received)
		if b.Address.Equal(was.Address) && slices.Equal(b.Mask, was.Mask) && b.Name == was.Name && b.Hash == was.Hash &&
			b.Reason == was.Reason && b.Start.Equal(was.Start) && b.Duration == was.Duration {
			return b.received
		}
	}
	maskSize, _ := b.Mask.Size()
	entry := &MumbleProto.BanList_BanEntry{
		Address:  b.Address,
		Mask:     proto.Uint32(uint32(maskSize)),
		Reason:   &b.Reason,
		Duration: proto.Uint32(uint32(b.Duration / time.Second)),
	}
	if b.Name != "" {
		entry.Name = &b.Name
	}
	if b.Hash != "" {
		entry.Hash = &b.Hash
	}
	if !b.Start.IsZero() {
		entry.Start = proto.String(b.Start.UTC().Format(time.RFC3339))
	}
	return entry
}

// SetAddress sets the banned IP address.
func (b *Ban) SetAddress(address net.IP) {
	b.Address = address
}

// SetMask sets the IP mask that the ban applies to.
func (b *Ban) SetMask(mask net.IPMask) {
	b.Mask = mask
}

// SetReason changes the reason for the ban.
func (b *Ban) SetReason(reason string) {
	b.Reason = reason
}

// SetDuration changes the duration of the ban.
func (b *Ban) SetDuration(duration time.Duration) {
	b.Duration = duration
}

// Unban will unban the user from the server.
func (b *Ban) Unban() {
	b.unban = true
}

// Ban will ban the user from the server. This is only useful if Unban() was
// called on the ban entry.
func (b *Ban) Ban() {
	b.unban = false
}

func (b BanList) writeMessage(client *Client) error {
	packet := MumbleProto.BanList{
		Query: proto.Bool(false),
	}

	for _, ban := range b {
		if !ban.unban {
			packet.Bans = append(packet.Bans, ban.entry())
		}
	}

	return client.Conn.WriteProto(&packet)
}
