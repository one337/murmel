package gumble

import (
	"encoding/binary"
	"math"

	"github.com/one337/murmel/internal/protocol/gumble/MumbleUDP"
	"google.golang.org/protobuf/proto"
)

// protobufUDPVersion is the first server version that sends voice and UDP
// pings as MumbleUDP messages (MumbleProtocol.h
// PROTOBUF_INTRODUCTION_VERSION).
const protobufUDPVersion = 1<<48 | 5<<32 // 1.5.0

// Header bytes of MumbleUDP messages (MumbleProtocol.h UDPMessageType). In
// the legacy format a header byte carries the type in its top three bits
// (udpMessageTypePing, udpMessageTypeOpus).
const (
	udpProtobufAudio = 0
	udpProtobufPing  = 1
)

// protobufUDP reports whether voice and UDP pings take the MumbleUDP
// format: once the server announced 1.5 or newer. Until its Version
// message arrives the legacy format applies, as in the official client
// (ServerHandler::setProtocolVersion, Version::UNKNOWN).
func (c *Client) protobufUDP() bool {
	return c.ServerVersion().Full() >= protobufUDPVersion
}

// ServerAppliesListeningVolume reports whether the server applies the
// volume of channels the client listens to (User.SetListeningVolume) and
// sends it along with the voice (AudioPacket.VolumeAdjustment): servers
// since Mumble 1.5, the version that brought the MumbleUDP format
// (ListenerVolumeSlider.cpp). With older servers the client applies it
// itself to voice it receives in the listen context.
func (c *Client) ServerAppliesListeningVolume() bool {
	return c.protobufUDP()
}

// voicePacket frames one outgoing Opus voice packet in the format the
// server expects. UDP and the TCP tunnel carry the same bytes.
func (c *Client) voicePacket(format, target byte, sequence int64, final bool, data []byte, X, Y, Z *float32) ([]byte, error) {
	if c.protobufUDP() {
		return buildVoicePacketProtobuf(target, sequence, final, data, X, Y, Z)
	}
	return buildVoicePacket(format, target, sequence, final, data, X, Y, Z)
}

// buildVoicePacketProtobuf frames one Opus voice packet as a MumbleUDP
// Audio message behind its header byte, with the fields the official
// client sends (MumbleProtocol.cpp UDPAudioEncoder, role client).
func buildVoicePacketProtobuf(target byte, sequence int64, final bool, data []byte, X, Y, Z *float32) ([]byte, error) {
	msg := MumbleUDP.Audio{
		Header:       &MumbleUDP.Audio_Target{Target: uint32(target)},
		FrameNumber:  uint64(sequence),
		OpusData:     data,
		IsTerminator: final,
	}
	if X != nil {
		msg.PositionalData = []float32{*X, *Y, *Z}
	}
	return proto.MarshalOptions{}.MarshalAppend([]byte{udpProtobufAudio}, &msg)
}

// handleVoicePacketProtobuf parses one MumbleUDP voice packet from the
// server, as UDPDecoder::decodeAudio_protobuf does: a packet without Opus
// data or with positional data other than three values is invalid.
func (c *Client) handleVoicePacketProtobuf(buffer []byte) error {
	if len(buffer) <= 1 {
		return errInvalidProtobuf
	}
	if buffer[0] != udpProtobufAudio {
		return errUnsupportedAudio
	}
	var msg MumbleUDP.Audio
	if err := proto.Unmarshal(buffer[1:], &msg); err != nil {
		return errInvalidProtobuf
	}
	opus := msg.GetOpusData()
	position := msg.GetPositionalData()
	if len(opus) == 0 || (len(position) != 0 && len(position) != 3) {
		return errInvalidProtobuf
	}
	user := c.voiceSender(msg.GetSenderSession())
	if user == nil {
		return errInvalidProtobuf
	}

	// The job carries the Opus frame followed by the position, laid out
	// as in the legacy format.
	payload := make([]byte, len(opus), len(opus)+3*4)
	copy(payload, opus)
	for _, v := range position {
		payload = binary.LittleEndian.AppendUint32(payload, math.Float32bits(v))
	}
	c.queueAudio(&audioJob{
		user:        user,
		target:      msg.GetContext(),
		audioLength: len(opus),
		payload:     payload,
		volume:      volumeAdjustment(msg.GetVolumeAdjustment()),
		number:      int64(msg.GetFrameNumber()), // unchecked; a huge one turns negative
		final:       msg.GetIsTerminator(),
	})
	return nil
}

// volumeAdjustment is the factor of a volume_adjustment field: 0 means
// the server set none (MumbleUDP.proto), and a factor that is not a
// positive finite number counts as none as well.
func volumeAdjustment(v float32) float32 {
	if !(v > 0) || math.IsInf(float64(v), 0) {
		return 1
	}
	return v
}

// pingPacket frames a UDP connectivity ping in the format the server
// expects.
func (c *Client) pingPacket(timestamp uint64) []byte {
	if c.protobufUDP() {
		return buildPingPacketProtobuf(timestamp, false)
	}
	return buildPingPacket(timestamp)
}

// buildPingPacketProtobuf frames a MumbleUDP Ping behind its header byte
// (MumbleProtocol.cpp UDPPingEncoder::encodePingPacket_protobuf).
func buildPingPacketProtobuf(timestamp uint64, extended bool) []byte {
	packet, _ := proto.MarshalOptions{}.MarshalAppend([]byte{udpProtobufPing}, &MumbleUDP.Ping{
		Timestamp:                  timestamp,
		RequestExtendedInformation: extended,
	})
	return packet
}

// datagramKind tells voice and pings apart in a decrypted datagram, as
// UDPDecoder::decode does: in the MumbleUDP format by the header byte; in
// the legacy format by its top three bits, where header byte 1 is a ping
// in the MumbleUDP format (from a peer whose version is not known yet).
// A datagram of one byte is no MumbleUDP message.
func datagramKind(packet []byte, protobuf bool) (voice, ping bool) {
	if len(packet) == 0 {
		return false, false
	}
	if protobuf || packet[0] == udpProtobufPing {
		if len(packet) == 1 {
			return false, false
		}
		return protobuf && packet[0] == udpProtobufAudio, packet[0] == udpProtobufPing
	}
	t := (packet[0] >> 5) & 0x7
	return t == udpMessageTypeOpus, t == udpMessageTypePing
}
