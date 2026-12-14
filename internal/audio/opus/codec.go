package opus

import (
	"fmt"
	"sync"

	hrabanopus "gopkg.in/hraban/opus.v2"
)

// Encoder encodes mono 48 kHz PCM to Opus packets (VOIP application).
// It satisfies gumble.AudioEncoder.
//
// Encode, Reset and the setters are serialized: the encoder runs on
// gumble's stream goroutine while the bitrate may change from the voice
// engine.
type Encoder struct {
	mu      sync.Mutex
	enc     *hrabanopus.Encoder
	bitrate int
}

// NewEncoder returns an Opus VOIP encoder: 48 kHz mono, BitrateDefault
// target bitrate.
func NewEncoder() (*Encoder, error) {
	enc, err := hrabanopus.NewEncoder(SampleRate, Channels, hrabanopus.AppVoIP)
	if err != nil {
		return nil, fmt.Errorf("opus: new encoder: %w", err)
	}
	if err := enc.SetBitrate(BitrateDefault); err != nil {
		return nil, fmt.Errorf("opus: set default bitrate: %w", err)
	}
	return &Encoder{enc: enc, bitrate: BitrateDefault}, nil
}

// ID implements gumble.AudioEncoder.ID: Mumble codec type 4 (Opus).
func (*Encoder) ID() int { return CodecID }

// Encode implements gumble.AudioEncoder.Encode. pcm must hold a whole
// number of frameSize-sample frames (mono); the returned packet is at most
// maxDataBytes long.
func (e *Encoder) Encode(pcm []int16, frameSize, maxDataBytes int) ([]byte, error) {
	if frameSize <= 0 {
		return nil, fmt.Errorf("opus: frameSize %d must be > 0", frameSize)
	}
	if maxDataBytes <= 0 {
		return nil, fmt.Errorf("opus: maxDataBytes %d must be > 0", maxDataBytes)
	}
	if len(pcm) == 0 {
		return nil, fmt.Errorf("opus: no pcm data")
	}
	if len(pcm)%(frameSize*Channels) != 0 {
		return nil, fmt.Errorf("opus: pcm length %d not a multiple of frame size %d", len(pcm), frameSize*Channels)
	}
	data := make([]byte, maxDataBytes)
	e.mu.Lock()
	n, err := e.enc.Encode(pcm, data)
	e.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("opus: encode: %w", err)
	}
	return data[:n], nil
}

// Reset implements gumble.AudioEncoder.Reset: returns the encoder to a
// freshly initialized state, keeping the configured bitrate.
func (e *Encoder) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.enc.Reset(); err == nil {
		return
	}
	ne, nerr := hrabanopus.NewEncoder(SampleRate, Channels, hrabanopus.AppVoIP)
	if nerr != nil {
		return
	}
	if err := ne.SetBitrate(e.bitrate); err == nil {
		e.enc = ne
	}
}

// SetBitrate sets the target bitrate in bits per second, within
// [BitrateMin, BitrateMax].
func (e *Encoder) SetBitrate(bitsPerSecond int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if bitsPerSecond < BitrateMin || bitsPerSecond > BitrateMax {
		return fmt.Errorf("opus: bitrate %d outside [%d, %d] bps", bitsPerSecond, BitrateMin, BitrateMax)
	}
	if err := e.enc.SetBitrate(bitsPerSecond); err != nil {
		return fmt.Errorf("opus: set bitrate: %w", err)
	}
	e.bitrate = bitsPerSecond
	return nil
}

// Bitrate returns the configured target bitrate in bits per second.
func (e *Encoder) Bitrate() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.bitrate
}

// SetInBandFEC enables in-band forward error correction in future packets
// (costs bitrate; makes DecodeFEC able to recover the frame before a lost
// one).
func (e *Encoder) SetInBandFEC(enabled bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.enc.SetInBandFEC(enabled); err != nil {
		return fmt.Errorf("opus: set in-band FEC: %w", err)
	}
	return nil
}

// SetPacketLossPerc tells the encoder the expected packet loss percentage so
// it can size FEC redundancy accordingly.
func (e *Encoder) SetPacketLossPct(lossPerc int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.enc.SetPacketLossPerc(lossPerc); err != nil {
		return fmt.Errorf("opus: set packet loss percentage: %w", err)
	}
	return nil
}

// Decoder decodes Opus packets to mono 48 kHz PCM. It satisfies
// gumble.AudioDecoder.
type Decoder struct {
	dec *hrabanopus.Decoder
}

// NewDecoder returns an Opus decoder: 48 kHz mono.
func NewDecoder() (*Decoder, error) {
	dec, err := hrabanopus.NewDecoder(SampleRate, Channels)
	if err != nil {
		return nil, fmt.Errorf("opus: new decoder: %w", err)
	}
	return &Decoder{dec: dec}, nil
}

// ID implements gumble.AudioDecoder.ID: Mumble codec type 4 (Opus).
func (*Decoder) ID() int { return CodecID }

// Decode implements gumble.AudioDecoder.Decode. A nil or empty data slice
// triggers Packet Loss Concealment: instead of failing, the decoder
// synthesizes a full frame of audio from its internal state, which is how
// gumble callers paper over lost voice packets.
func (d *Decoder) Decode(data []byte, frameSize int) ([]int16, error) {
	if frameSize <= 0 {
		return nil, fmt.Errorf("opus: frameSize %d must be > 0", frameSize)
	}
	pcm := make([]int16, frameSize*Channels)
	if len(data) == 0 {
		if err := d.dec.DecodePLC(pcm); err != nil {
			return nil, fmt.Errorf("opus: PLC: %w", err)
		}
		return pcm, nil
	}
	n, err := d.dec.Decode(data, pcm)
	if err != nil {
		return nil, fmt.Errorf("opus: decode: %w", err)
	}
	if n <= 0 {
		return nil, fmt.Errorf("opus: decoder produced %d samples", n)
	}
	return pcm[:n*Channels], nil
}

// DecodeFEC is the extended decode: with fec=true it requests in-band FEC
// recovery from the packet (libopus falls back to concealment when the
// packet carries no FEC data); with fec=false it is identical to Decode.
// Empty data performs PLC regardless of fec.
func (d *Decoder) DecodeFEC(data []byte, frameSize int, fec bool) ([]int16, error) {
	if !fec || len(data) == 0 {
		return d.Decode(data, frameSize)
	}
	if frameSize <= 0 {
		return nil, fmt.Errorf("opus: frameSize %d must be > 0", frameSize)
	}
	pcm := make([]int16, frameSize*Channels)
	if err := d.dec.DecodeFEC(data, pcm); err != nil {
		return nil, fmt.Errorf("opus: FEC decode: %w", err)
	}
	return pcm, nil
}

// PacketFrames returns the length of an Opus packet in frames of 10 ms, as
// its first bytes tell (RFC 6716, section 3.1 and 3.2); 0 if the packet is
// faulty, longer than 120 ms or not made of whole frames.
func PacketFrames(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	// The length of one Opus frame in units of 2.5 ms.
	var unit int
	switch config := data[0] >> 3; {
	case config < 12: // SILK
		unit = []int{4, 8, 16, 24}[config&3]
	case config < 16: // hybrid
		unit = []int{4, 8}[config&1]
	default: // CELT
		unit = []int{1, 2, 4, 8}[config&3]
	}
	var count int
	switch data[0] & 3 {
	case 0:
		count = 1
	case 1, 2:
		count = 2
	default:
		if len(data) < 2 {
			return 0
		}
		count = int(data[1] & 0x3F)
	}
	if n := unit * count; n%4 == 0 && n <= 48 {
		return n / 4
	}
	return 0
}

// Reset implements gumble.AudioDecoder.Reset: returns the decoder to a
// freshly initialized state. hraban/opus does not expose
// opus_decoder_resetctl, so this re-creates the underlying decoder.
func (d *Decoder) Reset() {
	if nd, err := hrabanopus.NewDecoder(SampleRate, Channels); err == nil {
		d.dec = nd
	}
}
