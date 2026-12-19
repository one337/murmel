// Package engine wires the audio pipeline components with the
// gumble transport and the event bus into the voice end-to-end path:
//
//   - Capture: malgo device → energy VAD → gumble AudioOutgoing channel
//     (gumble encodes Opus and routes via UDP/TCP)
//   - Playback: gumble AudioListener (Opus packets) → receive buffer and
//     decoder per speaker (package jitter) → per-packet volume (listening
//     in) → per-user gain, quieter listened voice (listened.go) → malgo
//     device Write
//   - Bus: emits VoiceActivity for self; subscribes to UserVolumeChanged for
//     per-user gain and ListenVolumesChanged for the volume of channels one
//     listens to; reads LatencyStats from UDP ping stats
//
// No GTK imports: layer boundary preserved.
package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/one337/murmel/internal/audio/apm"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/jitter"
	"github.com/one337/murmel/internal/audio/opus"
	"github.com/one337/murmel/internal/audio/pipeline"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/protocol/gumbleutil"
)

// levelEveryFrames is the InputLevel cadence: one event per 3 frames
// (30 ms), about 33 per second - smooth for the meter, light on the bus.
const levelEveryFrames = 3

// IO is the audio endpoint an Engine captures from and plays to.
// *device.Device implements it; tests substitute synthetic sources.
type IO interface {
	// Read blocks for the next captured 10 ms frame. The slice may be
	// reused by the next Read.
	Read() ([]int16, error)
	Write(frame []int16) error
	Errors() <-chan error
	Close() error
}

// Options selects the devices and the VAD calibration for an Engine.
type Options struct {
	// CaptureDevice and PlaybackDevice are device names as listed by
	// device.GetDevices; "" (or a name that is not present) selects the
	// system default.
	CaptureDevice  string
	PlaybackDevice string
	// Threshold is the activation threshold as a position on the level
	// meter in [0,1], see pipeline.ThresholdDB: speech at or above it is
	// transmitted.
	Threshold float64
	// JitterFrames is the reserve of the receive buffers in 10 ms frames,
	// on top of what the network calls for (0 keeps the default of 1).
	JitterFrames int
	// PacketFrames is the outgoing audio per packet in 10 ms frames: 1, 2,
	// 4 or 6 (0 or another value selects 2, i.e. 20 ms).
	PacketFrames int
	// NoiseSuppression is the noise-suppression setting (0 off … 4 very
	// high, see apm.ForLevel), applied to the microphone before voice
	// detection and encoding.
	NoiseSuppression int
	// EchoCancellation removes the played-back voices from the
	// microphone (speakers instead of a headset).
	EchoCancellation bool
	// Mode decides when the microphone is sent (voice activation by
	// default).
	Mode TransmitMode
	// Bitrate is the wanted Opus bitrate in bit/s (0 = opus.BitrateDefault).
	// The server's bandwidth limit may lower it, see EffectiveBitrate.
	Bitrate int
	// SelfMuted holds the voice back from the start: the user muted or
	// deafened themselves (see SetSelfMuted).
	SelfMuted bool
	// Open overrides how the audio endpoint is opened (tests and test tools);
	// nil opens the named system devices.
	Open func(device.Request) (IO, error)
	// Devices lists the sound devices (nil: none are watched). While the
	// microphone or the output is missing, the engine opens them again
	// when the list changes; when a device in use goes away, it tells.
	Devices func() (*device.List, error)
	// ListenerAttenuation and ListenerAttenuationPercent set when and by
	// how much voice heard only through listening is played quieter (see
	// SetListenerAttenuation).
	ListenerAttenuation        Attenuation
	ListenerAttenuationPercent int
	// DevicesEvery is how often Devices is asked (0: every 2 s).
	DevicesEvery time.Duration
}

// defaultDevicesEvery is how often the device list is looked at.
const defaultDevicesEvery = 2 * time.Second

// playbackPeriods is the escalation ladder for the playback buffer: start
// at the smallest safe size; when the output device stalls anyway, reopen
// with the next size.
//
// The ladder must not start lower. Through pipewire-pulse a 10 ms buffer
// requests a 256-sample graph quantum (40 ms still rounds down to 256),
// and some USB headsets (measured: EPOS GSA 70) cannot run at that: the
// ALSA device xruns into a permanent "broken pipe" state that silences
// every application on it until the device is reopened - a larger buffer
// afterwards no longer helps. 50 ms requests 600 samples, i.e. a 512
// quantum (~10.7 ms per period), which those devices handle.
var playbackPeriods = []time.Duration{
	50 * time.Millisecond,
	100 * time.Millisecond,
	200 * time.Millisecond,
}

// Engine owns the audio I/O for one server connection.
//
// Start opens the audio device and begins the capture and playback goroutines.
// Stop tears them down cleanly. Engine is not reusable: create a new one for
// each connection.
type Engine struct {
	client *gumble.Client
	b      *bus.Bus
	self   uint32

	ctx context.Context

	devMu sync.RWMutex
	dev   IO
	open  func(device.Request) (IO, error)
	// What the last opening gave (devMu): reported as bus.AudioDevices.
	inState, outState bus.AudioDeviceState
	reported          bool
	outOK             atomic.Bool // the output is open: the mixer writes to it
	devices           func() (*device.List, error)
	devicesEvery      time.Duration
	seen              string // devMu: the usable devices at the last opening
	// playStep indexes playbackPeriods for the current output device.
	playStep int
	capName  string
	outName  string

	threshold    atomic.Uint64 // math.Float64bits of the VAD calibration
	packetFrames atomic.Int32  // outgoing 10 ms frames per packet
	bitrate      atomic.Int64  // wanted Opus bitrate in bit/s
	noise        atomic.Int32  // noise-suppression setting
	echo         atomic.Bool   // echo cancellation on
	mode         atomic.Int32  // TransmitMode
	ptt          atomic.Bool   // push-to-talk held
	// serverPasses mirrors serverPasses(client.Self), kept current by the
	// client's events; selfMuted is the user's own mute or deafen here.
	serverPasses atomic.Bool
	selfMuted    atomic.Bool
	detach       gumble.Detacher
	// echoDelayMs is the playback-to-microphone delay hint for the echo
	// canceller, derived from the current playback buffer.
	echoDelayMs atomic.Int32

	// proc is the WebRTC input processing shared by capture (noise and
	// echo suppression) and playback (echo reference); nil when the
	// module is unavailable.
	proc *apm.Processor

	enc *opus.Encoder

	gainMu sync.RWMutex
	gains  map[uint32]float64 // per-user local volume (1.0 = 100%)
	// listenGains is the volume of voice heard only through listening in,
	// by speaking session (servers before Mumble 1.5).
	listenGains map[uint32]float64

	// attMode and attFactor are the listener attenuation (see
	// SetListenerAttenuation); attFactor holds float64 bits.
	attMode   atomic.Int32
	attFactor atomic.Uint64
	// peers are the other users in the own channel, kept current by the
	// client's events (see setPeers).
	peers atomic.Pointer[map[uint32]bool]

	mix *mixer
}

// New creates a voice engine for the given live gumble client. self is the
// local user's session ID (for VoiceActivity events). The engine registers
// itself as an AudioListener with cfg.AudioListeners so incoming voice
// streams are routed here.
func New(client *gumble.Client, b *bus.Bus, self uint32, opts Options) (*Engine, error) {
	enc, err := opus.NewEncoder()
	if err != nil {
		return nil, err
	}

	// Wire the encoder into the gumble client so AudioOutgoing channel
	// traffic is encoded by this exact encoder instance.
	client.AudioEncoder = enc

	e := &Engine{
		client:  client,
		b:       b,
		self:    self,
		enc:     enc,
		gains:   make(map[uint32]float64),
		mix:     newMixer(),
		capName: opts.CaptureDevice,
		outName: opts.PlaybackDevice,
		open:    opts.Open,
	}
	if e.open == nil {
		e.open = func(r device.Request) (IO, error) { return device.System{}.Open(r) }
	}
	e.devices = opts.Devices
	e.devicesEvery = opts.DevicesEvery
	if e.devicesEvery <= 0 {
		e.devicesEvery = defaultDevicesEvery
	}
	e.SetThreshold(opts.Threshold)
	e.SetPacketFrames(opts.PacketFrames)
	e.SetBitrate(opts.Bitrate)
	e.SetNoiseSuppression(opts.NoiseSuppression)
	e.SetEchoCancellation(opts.EchoCancellation)
	e.SetTransmitMode(opts.Mode)
	e.SetSelfMuted(opts.SelfMuted)
	e.SetListenerAttenuation(opts.ListenerAttenuation, opts.ListenerAttenuationPercent)
	e.mix.inChannel = e.inChannel
	if proc, err := apm.New(apm.Config{}); err != nil {
		// Without the WebRTC module voice still works, just unprocessed.
		slog.Warn("voice: input processing unavailable", "err", err)
	} else {
		e.proc = proc
	}
	if opts.JitterFrames > 0 {
		e.SetJitterFrames(opts.JitterFrames)
	}

	// gumble's audio dispatch goroutine walks the listener list under its
	// state lock; attaching outside it is a data race. The own user's
	// state is read in the same step, so no change in between is missed.
	client.Do(func() {
		client.Config.AudioListeners.Attach(e)
		e.serverPasses.Store(serverPasses(client.Self))
		e.setPeers(client.Self)
		e.detach = client.Config.Attach(gumbleutil.Listener{
			UserChange: func(ev *gumble.UserChangeEvent) {
				if ev.User == ev.Client.Self {
					e.serverPasses.Store(serverPasses(ev.User))
				}
				e.setPeers(ev.Client.Self)
			},
			Disconnect: func(*gumble.DisconnectEvent) {
				e.serverPasses.Store(false)
				e.setPeers(nil)
			},
		})
	})
	return e, nil
}

// openBegins, when set, runs as the background opening of Start begins,
// before it checks whether the engine was stopped meanwhile. Tests hold it
// there to stop the engine first.
var openBegins atomic.Pointer[func()]

// Start begins streaming and opens the audio device in the background:
// opening can take long or hang in the sound server, and Start is called
// on the GTK main loop. ctx cancellation stops the engine. If the device
// cannot be opened (headless environment), the error is logged and voice
// is silently unavailable.
func (e *Engine) Start(ctx context.Context) {
	e.devMu.Lock()
	e.ctx = ctx
	e.devMu.Unlock()
	go func() {
		if f := openBegins.Load(); f != nil {
			(*f)()
		}
		seen := e.usableDevices()
		e.devMu.Lock()
		defer e.devMu.Unlock()
		if e.ctx == nil || e.ctx.Err() != nil {
			return // stopped before it began
		}
		e.seen = seen
		e.openLocked()
		if e.devices != nil {
			go e.watchDevices(ctx)
		}
	}()
	go e.mixLoop(ctx)
	bus.SubscribeCtx(ctx, e.b, func(ev bus.PushToTalk) { e.ptt.Store(ev.Pressed) })
	bus.SubscribeCtx(ctx, e.b, func(ev bus.UserVolumeChanged) {
		e.gainMu.Lock()
		e.gains[ev.Session] = ev.Volume
		e.gainMu.Unlock()
	})
	bus.SubscribeCtx(ctx, e.b, func(ev bus.ListenVolumesChanged) {
		gains := make(map[uint32]float64, len(ev.Volumes))
		for s, v := range ev.Volumes {
			gains[s] = v
		}
		e.gainMu.Lock()
		e.listenGains = gains
		e.gainMu.Unlock()
	})
}

// openLocked opens the configured devices and starts a capture loop bound
// to that device. When the pair cannot be opened because one side fails,
// the other side is opened alone: without a microphone one can still
// listen, without an output still speak. A microphone that is not allowed
// (device.ErrCaptureNotAllowed: the opener did not try it) is reported so.
// The outcome is reported as bus.AudioDevices. e.devMu must be held for
// writing.
func (e *Engine) openLocked() {
	period := playbackPeriods[e.playStep]
	// Played audio reaches the microphone after about two playback
	// periods plus one capture period; the canceller refines the rest.
	e.echoDelayMs.Store(int32(2*period/time.Millisecond + 10)) //nolint:gosec // periods are at most a few hundred ms
	req := device.Request{Capture: e.capName, Playback: e.outName, PlaybackPeriod: period}
	in, out := bus.AudioDeviceOK, bus.AudioDeviceOK
	var (
		dev IO
		err error
	)
	if dev, err = e.open(req); err != nil {
		slog.Warn("voice engine: audio device unavailable", "err", err)
		alone := req
		switch {
		case errors.Is(err, device.ErrCaptureNotAllowed):
			in, alone.PlaybackOnly = bus.AudioDeviceNotAllowed, true
		case errors.Is(err, device.ErrCapture):
			in, alone.PlaybackOnly = bus.AudioDeviceMissing, true
		case errors.Is(err, device.ErrPlayback):
			out, alone.CaptureOnly = bus.AudioDeviceMissing, true
		default:
			in, out = bus.AudioDeviceMissing, bus.AudioDeviceMissing
		}
		if in == bus.AudioDeviceOK || out == bus.AudioDeviceOK {
			if dev, err = e.open(alone); err != nil {
				slog.Warn("voice engine: the other side alone is unavailable too", "err", err)
				out = bus.AudioDeviceMissing
				if in == bus.AudioDeviceOK {
					in = bus.AudioDeviceMissing
				}
			}
		}
	}
	if err != nil {
		dev = nil
	}
	e.report(in, out)
	if dev == nil {
		return
	}
	e.dev = dev
	go e.captureLoop(e.ctx, dev)
	go e.errLoop(e.ctx, dev)
}

// report sends bus.AudioDevices when the outcome changed (or was never
// sent). e.devMu must be held for writing.
func (e *Engine) report(in, out bus.AudioDeviceState) {
	e.outOK.Store(out == bus.AudioDeviceOK)
	if e.reported && in == e.inState && out == e.outState {
		return
	}
	e.reported, e.inState, e.outState = true, in, out
	slog.Info("voice engine: devices", "input", in, "output", out)
	e.b.Emit(bus.AudioDevices{Input: in, Output: out})
}

// AllowCapture opens the devices again (in the background) after the
// microphone was not allowed, now that it may be. Safe from any goroutine.
func (e *Engine) AllowCapture() {
	go func() {
		e.devMu.Lock()
		defer e.devMu.Unlock()
		if e.inState != bus.AudioDeviceNotAllowed {
			return
		}
		e.reopenLocked()
	}()
}

// usableDevices describes the devices that could serve as microphone or
// output ("" without a device list).
func (e *Engine) usableDevices() string {
	if e.devices == nil {
		return ""
	}
	list, err := e.devices()
	if err != nil || list == nil {
		return "error"
	}
	var b strings.Builder
	for _, d := range list.Capture {
		b.WriteString("in:" + d.Name + "\n")
	}
	for _, d := range list.Playback {
		b.WriteString("out:" + d.Name + "\n")
	}
	return b.String()
}

// watchDevices opens the devices again when the list of usable devices
// changes: a microphone or an output that was missing may have come, one
// in use may have gone.
func (e *Engine) watchDevices(ctx context.Context) {
	tick := time.NewTicker(e.devicesEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		seen := e.usableDevices()
		e.devMu.Lock()
		if seen != e.seen && e.ctx != nil && e.ctx.Err() == nil {
			e.seen = seen
			slog.Info("voice engine: sound devices changed, opening again")
			e.b.Emit(bus.SoundDevicesChanged{})
			e.reopenLocked()
		}
		e.devMu.Unlock()
	}
}

// SetDevices switches capture and playback to the named devices ("" =
// system default) by reopening the duplex stream. Safe from any goroutine;
// a no-op before Start or when nothing changed.
func (e *Engine) SetDevices(capture, playback string) {
	e.devMu.Lock()
	defer e.devMu.Unlock()
	if capture == e.capName && playback == e.outName {
		return
	}
	if playback != e.outName {
		e.playStep = 0 // new output device: try the lowest latency again
	}
	e.capName, e.outName = capture, playback
	e.reopenLocked()
}

// reopenLocked closes and reopens the audio endpoint with the current
// settings. e.devMu must be held for writing.
func (e *Engine) reopenLocked() {
	if e.ctx == nil || e.ctx.Err() != nil {
		return
	}
	if e.dev != nil {
		// The old capture loop ends on the closed device's Read error
		// and closes its own outgoing stream.
		_ = e.dev.Close()
		e.dev = nil
	}
	e.openLocked()
}

// escalatePlayback reacts to a stalled output: reopen with the next larger
// playback buffer, or report the problem once the ladder is exhausted.
// Runs on its own goroutine (reopening blocks briefly).
func (e *Engine) escalatePlayback() {
	e.devMu.Lock()
	if e.playStep+1 >= len(playbackPeriods) {
		e.devMu.Unlock()
		slog.Warn("voice engine: output device is not playing audio", "device", e.outputName())
		e.b.Emit(bus.AudioDeviceProblem{})
		return
	}
	e.playStep++
	period := playbackPeriods[e.playStep]
	e.reopenLocked()
	e.devMu.Unlock()
	slog.Info("voice engine: output stalled, reopened with a larger buffer",
		"device", e.outputName(), "buffer", period)
}

// SetTransmitMode switches between voice activation, push-to-talk and
// continuous sending; the capture loop picks it up with the next frame.
func (e *Engine) SetTransmitMode(m TransmitMode) { e.mode.Store(int32(m)) }

// SetThreshold updates the activation threshold (meter position in [0,1],
// see Options.Threshold); the capture loop picks it up with the next
// frame. Safe from any goroutine.
func (e *Engine) SetThreshold(x float64) {
	e.threshold.Store(math.Float64bits(x))
}

// SetJitterFrames sets the reserve of the receive buffers in 10 ms frames,
// on top of what the network calls for. Safe from any goroutine.
func (e *Engine) SetJitterFrames(n int) { e.mix.setReserve(n) }

// SetPacketFrames sets the outgoing audio per packet in 10 ms frames (see
// Options.PacketFrames). It applies from the next transmission on. Safe
// from any goroutine.
func (e *Engine) SetPacketFrames(n int) {
	e.packetFrames.Store(int32(validPacketFrames(n))) //nolint:gosec // 1, 2, 4 or 6
}

// validPacketFrames maps n onto the packet lengths Opus and Mumble accept
// (10, 20, 40, 60 ms), defaulting to 20 ms.
func validPacketFrames(n int) int {
	switch n {
	case 1, 2, 4, 6:
		return n
	}
	return 2
}

// SetNoiseSuppression changes the noise suppression (0 off … 4 very high)
// from the next captured frame on. Safe from any goroutine.
func (e *Engine) SetNoiseSuppression(level int) {
	e.noise.Store(int32(level)) //nolint:gosec // the setting is 0–4, apm.ForLevel clamps
}

// SetEchoCancellation turns echo cancellation on or off from the next
// captured frame on. Safe from any goroutine.
func (e *Engine) SetEchoCancellation(on bool) { e.echo.Store(on) }

// SetBitrate sets the wanted Opus bitrate in bit/s (0 = default). It
// applies from the next transmission on. Safe from any goroutine.
func (e *Engine) SetBitrate(bitsPerSecond int) {
	if bitsPerSecond <= 0 {
		bitsPerSecond = opus.BitrateDefault
	}
	e.bitrate.Store(int64(bitsPerSecond))
}

// applyBitrate configures encoder and packet budget for the next
// transmission; applied is the bitrate in effect so far (0 = none).
func (e *Engine) applyBitrate(applied, packetFrames int) int {
	want := int(e.bitrate.Load())
	server := e.client.MaxBandwidth()
	b := EffectiveBitrate(want, packetFrames, server)
	if b == applied {
		return applied
	}
	if err := e.enc.SetBitrate(b); err != nil {
		slog.Warn("voice: cannot set bitrate", "bitrate", b, "err", err)
		return applied
	}
	e.client.SetAudioBitrate(b)
	if b < want {
		slog.Info("voice: bitrate limited by the server", "wanted", want, "bitrate", b,
			"server_max_bandwidth", server)
	}
	return b
}

// Stop closes the audio device and frees the input processing. It does not
// wait for a device that is still opening: that one is closed as soon as
// it is open.
func (e *Engine) Stop() {
	e.serverPasses.Store(false)
	e.client.Do(func() {
		if e.detach != nil {
			e.detach.Detach()
			e.detach = nil
		}
	})
	go e.release()
}

// release closes the device once no opening is under way, and frees the
// input processing.
func (e *Engine) release() {
	e.devMu.Lock()
	defer e.devMu.Unlock()
	if e.dev != nil {
		_ = e.dev.Close()
		e.dev = nil
	}
	e.ctx = nil
	if e.proc != nil {
		e.proc.Close() // waits for running calls; later calls are no-ops
	}
}

// --- Outgoing (capture → VAD → AudioOutgoing) ------------------------------

func (e *Engine) captureLoop(ctx context.Context, dev IO) {
	vad := pipeline.NewVAD(pipeline.VADConfig{})
	appliedThreshold := math.NaN()
	var g gate

	// Input processing configuration last applied (forced on the first
	// frame).
	appliedNoise, appliedEcho := int32(-1), false
	proc := e.proc
	var (
		outCh   chan<- gumble.AudioBuffer
		pack    packer
		bitrate int // in effect for the current/last transmission
		// voiceOn: speech is detected (or the key held, or continuous
		// sending), whether or not it may be sent.
		voiceOn bool
		// allowedRun counts the frames before this one taken while
		// sending was allowed; heldBack notes that speech was held back.
		allowedRun int
		heldBack   bool
	)
	send := func(frame []int16) {
		if p := pack.add(frame); p != nil {
			sendPacket(outCh, p)
		}
	}
	// endStream sends the partial last packet (padded with silence) and
	// closes the stream: gumble flags its final packet as end-of-stream.
	endStream := func() {
		if p := pack.flush(); p != nil {
			sendPacket(outCh, p)
		}
		close(outCh)
		outCh = nil
	}

	// Meter window state.
	var (
		frames   int
		maxLevel = -120.0
		clipping bool
	)

	for ctx.Err() == nil {
		frame, err := dev.Read()
		if err != nil {
			break
		}
		clipped := pipeline.Clipped(frame) // raw input overdrive
		if proc != nil {
			n, echo := e.noise.Load(), e.echo.Load()
			if n != appliedNoise || echo != appliedEcho {
				cfg := apm.ForLevel(int(n))
				cfg.EchoCancel = echo
				cfg.HighPass = cfg.HighPass || echo
				proc.Configure(cfg)
				appliedNoise, appliedEcho = n, echo
				slog.Info("voice: input processing", "noise_suppression", n, "echo_cancellation", echo)
			}
			if echo {
				proc.SetStreamDelay(int(e.echoDelayMs.Load()))
			}
			if err := proc.Process(frame); err != nil {
				slog.Debug("voice: input processing failed", "err", err)
			}
		}
		if t := math.Float64frombits(e.threshold.Load()); t != appliedThreshold {
			vad.SetOpenThresholdDB(pipeline.ThresholdDB(t))
			appliedThreshold = t
		}

		heard := vad.Sample(frame)
		mode := TransmitMode(e.mode.Load())
		dec := g.next(mode, heard, e.ptt.Load())
		speaking := dec == pipeline.Start || dec == pipeline.Continue
		allowed := e.mayTransmit()

		// The own row shows speech as it is detected, sent or not: that
		// stays on this computer.
		if speaking != voiceOn {
			voiceOn = speaking
			e.b.Emit(bus.VoiceActivity{Session: e.self, Active: speaking})
		}

		switch {
		case speaking && allowed:
			if outCh == nil {
				// Open the channel. Voice activation sends the buffered
				// pre-speech frames first, but only those taken while
				// sending was allowed; push-to-talk and continuous
				// sending start with this frame.
				pack.reset(int(e.packetFrames.Load()))
				bitrate = e.applyBitrate(bitrate, pack.frames)
				outCh = e.client.AudioOutgoing()
				slog.Info("voice: transmitting", "transport", e.client.VoiceTransport(),
					"packet_ms", pack.frames*10, "bitrate", bitrate)
				if dec == pipeline.Start && mode == TransmitVoiceActivation {
					for _, pre := range lastFrames(vad.PreRoll(), allowedRun) {
						send(pre)
					}
				}
				heldBack = false
			}
			send(frame)

		case outCh != nil:
			// Speech ended, or sending stopped being allowed: the last
			// packet holds only frames taken while it was allowed.
			e.logVoiceStats()
			endStream()

		case speaking && !heldBack:
			slog.Info("voice: not sent while muted or not allowed to speak")
			heldBack = true
		}
		if allowed {
			allowedRun++
		} else {
			allowedRun = 0
		}

		// Voice meter.
		if l := vad.GetLevel(); l > maxLevel {
			maxLevel = l
		}
		if !clipping && clipped {
			clipping = true
		}
		frames++
		if frames >= levelEveryFrames {
			openDB, _ := vad.Thresholds()
			e.b.Emit(bus.InputLevel{
				LevelDB:      maxLevel,
				ThresholdDB:  openDB,
				Transmitting: outCh != nil,
				Detected:     heard.Voice(),
				Clipping:     clipping,
			})
			frames, maxLevel, clipping = 0, -120, false
		}
	}

	if outCh != nil {
		endStream()
	}
	if voiceOn {
		e.b.Emit(bus.VoiceActivity{Session: e.self, Active: false})
	}
}

// logVoiceStats reports, at the end of a transmission, what reached the
// server: our UDP counters and the server's own decrypt counters from its
// ping replies (they lag up to one ping interval).
func (e *Engine) logVoiceStats() {
	good, late, lost := e.client.ServerCryptStats()
	st := e.client.UDPVoiceStats()
	slog.Info("voice: stopped",
		"transport", e.client.VoiceTransport(),
		"udp_voice_sent", st.VoiceSent,
		"udp_pings_sent", st.PingsSent, "udp_pings_received", st.PingsReceived,
		"server_decrypted", good, "server_late", late, "server_lost", lost)
}

// sendPacket hands one packet to gumble's encoder goroutine. The send never
// blocks the capture loop for longer than one frame period.
func sendPacket(out chan<- gumble.AudioBuffer, packet gumble.AudioBuffer) {
	select {
	case out <- packet:
	case <-time.After(pipeline.FrameDuration):
		slog.Debug("voice: outgoing packet dropped (encoder busy)")
	}
}

// errLoop watches the device error channel and logs unexpected stops.
func (e *Engine) errLoop(ctx context.Context, dev IO) {
	select {
	case <-ctx.Done():
	case err := <-dev.Errors():
		if err != nil {
			slog.Warn("voice engine: device error", "err", err)
		}
		// The device went away: open again, which reports what is left.
		e.devMu.Lock()
		if e.dev == dev {
			e.reopenLocked()
		}
		e.devMu.Unlock()
	}
}

// --- Incoming (AudioListener → per-user buffer → mixer → device) ----------

// EncodedAudio marks the engine as a gumble.EncodedAudioListener: voice is
// put in order first and decoded when it is played.
func (*Engine) EncodedAudio() {}

var _ gumble.EncodedAudioListener = (*Engine)(nil)

// OnAudioStream implements gumble.AudioListener. gumble calls it once per
// remote user; the user's packets go into the user's receive buffer.
func (e *Engine) OnAudioStream(ev *gumble.AudioStreamEvent) {
	go e.drainStream(ev)
}

func (e *Engine) drainStream(ev *gumble.AudioStreamEvent) {
	session := ev.User.Session
	for pkt := range ev.C {
		e.gainMu.RLock()
		listen, ok := e.listenGains[session]
		e.gainMu.RUnlock()
		if !ok {
			listen = 1
		}
		var context uint32
		if pkt.Target != nil {
			context = pkt.Target.ID
		}
		e.mix.push(session, jitter.Packet{
			Number:  pkt.Number,
			Frames:  opus.PacketFrames(pkt.Opus),
			Data:    pkt.Opus,
			Final:   pkt.Final,
			Volume:  packetVolume(pkt, listen),
			Context: context,
		}, pkt.Received)
	}
	e.mix.remove(session)
}

// The audio contexts a server sends voice in (MumbleProtocol.h
// AudioContext): contextListen is voice that reaches the client only
// because it listens to the speaker's channel.
const (
	contextNormal  = 0
	contextShout   = 1
	contextWhisper = 2
	contextListen  = 3
)

// packetVolume is the volume factor of one received packet before the
// per-user gain, as the official client applies it (AudioOutput.cpp,
// mix): the factor the server sent along (servers since Mumble 1.5 send
// the volume of a channel one listens to; 1 otherwise), and for voice in
// the listen context listen, the volume one set for that channel, which
// is not 1 only with servers before 1.5.
func packetVolume(pkt *gumble.AudioPacket, listen float64) float64 {
	v := float64(pkt.VolumeAdjustment)
	if pkt.Target != nil && pkt.Target.ID == contextListen {
		v *= listen
	}
	return v
}

// mixLoop runs the playback clock: every 10 ms it takes at most one frame
// per speaking user, applies the per-user gain, sums them and writes the
// mix to the device. It also derives the remote speaking indicators and
// watches for an output device that stopped consuming audio.
func (e *Engine) mixLoop(ctx context.Context) {
	clock := playClock{due: time.Now().Add(pipeline.FrameDuration)}
	tick := time.NewTicker(pipeline.FrameDuration)
	defer tick.Stop()
	acc := make([]int32, pipeline.FrameSize)
	out := make([]int16, pipeline.FrameSize)
	var (
		watch   stallWatch
		lastDev IO
		output  player
		told    time.Time // when the delay was logged last
	)
	step := func(now time.Time) {
		frames, started, stopped := e.mix.pull(now)
		e.devMu.RLock()
		dev, period := e.dev, playbackPeriods[e.playStep]
		e.devMu.RUnlock()
		for _, s := range started {
			slog.Debug("voice: receiving", "session", s)
			e.b.Emit(bus.VoiceActivity{Session: s, Active: true})
		}
		for _, s := range stopped {
			attrs := []any{"session", s.session, "packets", s.packets,
				"buffer_ms", s.stats.Depth * 10, "replaced_ms", s.stats.Concealed * 10,
				"late", s.stats.Late, "output", e.outputName()}
			if st, ok := dev.(playbackStats); ok {
				attrs = append(attrs, "output_underruns", st.Underruns(),
					"output_dropped", st.PlaybackDrops())
			}
			slog.Debug("voice: received", attrs...)
			e.b.Emit(bus.VoiceActivity{Session: s.session, Active: false})
		}
		if dev == nil || !e.outOK.Load() {
			return
		}
		if dev != lastDev {
			// Fresh device: its counters start from zero.
			watch, lastDev = stallWatch{}, dev
			output.pause()
		}
		if len(frames) > 0 {
			listened := e.listenedFactor()
			e.gainMu.RLock()
			mixFrames(acc, out, frames, e.gains, listened)
			e.gainMu.RUnlock()
			if err := output.play(dev, out); err != nil {
				slog.Debug("voice engine: playback write error", "err", err)
			}
			if now.Sub(told) >= delayLogEvery {
				told = now
				e.logDelay(frames, dev, period)
			}
		} else {
			output.pause()
		}
		// Echo reference: exactly what is played, silence included,
		// one frame per tick so the canceller's timeline stays intact.
		if e.proc != nil && e.echo.Load() {
			ref := silence
			if len(frames) > 0 {
				ref = out
			}
			_ = e.proc.ProcessReverse(ref)
		}
		if st, ok := dev.(playbackStats); ok && watch.stalled(now, st) {
			lastDev = nil // the reopened device gets a fresh watch
			go e.escalatePlayback()
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			for range clock.frames(now) {
				step(now)
			}
		}
	}
}

// delayLogEvery is how often the delay of received voice is logged while
// somebody speaks.
const delayLogEvery = 10 * time.Second

// logDelay logs what the voice of everybody speaking waits for on this
// computer: the receive buffer (wanted_ms is its depth, actual_ms the
// delay in effect), the stock before the output (need_ms is what the
// output calls for) and the output's period.
func (e *Engine) logDelay(frames map[uint32]mixFrame, dev IO, period time.Duration) {
	stock, need := 0, 0
	if s, ok := dev.(stockedOutput); ok {
		stock, need = s.PlaybackQueued(), s.PlaybackNeed()
	}
	for session := range frames {
		st := e.mix.stats(session)
		slog.Debug("voice: delay", "session", session, "packet_ms", st.Packet*10,
			"wanted_ms", st.Depth*10, "actual_ms", st.Delay.Milliseconds(),
			"stock_ms", stock*10, "need_ms", need*10, "output_period_ms", period.Milliseconds())
	}
}

// silence is a frame without sound.
var silence = make([]int16, pipeline.FrameSize)

// stockedOutput is an output that takes its sound a period at a time from
// what was written before (*device.Device).
type stockedOutput interface {
	PlaybackQueued() int
	PlaybackNeed() int
	Underruns() uint64
}

var _ stockedOutput = (*device.Device)(nil)

// stockCheck is how often, in frames, the player looks whether the output's
// stock is larger than needed: about every second.
const stockCheck = 100

// player writes the mix to the output and keeps the output in stock.
type player struct {
	// on: the frame before was written too.
	on bool
	// underruns is the output's count when the frame before was written.
	underruns uint64

	// least is the smallest stock of the last frames, counted by checked.
	least, checked int
	// left is a frame left out, to be blended into the next one.
	left []int16
}

// pause notes that there is nothing to play at present.
func (p *player) pause() { p.on = false }

// play writes a frame to dev. After a pause, silence first fills dev's
// stock up to what it needs: dev takes a whole period at once while the
// frames come one by one, so with less it would run dry between the first
// frames of every sentence. If dev runs dry all the same, one frame of
// silence makes the stock that much larger. An empty stock alone means
// nothing: dev may just have taken the last frame in time.
//
// The stock is delay, so it gets smaller again: when dev left more than it
// needs all the time, after the playback clock was held up for example,
// play leaves out one frame a second.
func (p *player) play(dev IO, frame []int16) error {
	if s, ok := dev.(stockedOutput); ok {
		missing := 0
		underruns, queued := s.Underruns(), s.PlaybackQueued()
		switch {
		case !p.on:
			missing = s.PlaybackNeed() - queued
			p.least, p.checked, p.left = queued+max(0, missing), 0, nil
		case underruns != p.underruns:
			missing = 1
		}
		p.underruns = underruns
		for range missing {
			if err := dev.Write(silence); err != nil {
				return err
			}
		}
		if p.left != nil {
			frame, p.left = pipeline.Blend(p.left, frame), nil
		}
		p.least = min(p.least, queued+max(0, missing))
		if p.checked++; p.checked >= stockCheck {
			tooMuch := p.least > s.PlaybackNeed()
			p.least, p.checked = queued, 0
			if tooMuch {
				p.left = append([]int16(nil), frame...)
				return nil
			}
		}
	}
	p.on = true
	return dev.Write(frame)
}

// maxCatchUp bounds the frames a late playback clock makes up for; after a
// longer break (the computer slept) it goes on from the present.
const maxCatchUp = 10

// playClock counts the frames the passing time asks for. A ticker alone
// leaves out ticks when its reader is late, and the output's stock would
// shrink with each of them.
type playClock struct{ due time.Time }

// frames returns how many frames are due at now, and counts them as played.
func (c *playClock) frames(now time.Time) int {
	if now.Sub(c.due) >= maxCatchUp*pipeline.FrameDuration {
		c.due = now
	}
	n := 0
	for ; !c.due.After(now); c.due = c.due.Add(pipeline.FrameDuration) {
		n++
	}
	return n
}

// maxScaled bounds one scaled sample far beyond 16 bits, so a sum over
// many speakers cannot overflow even with absurd volume factors.
const maxScaled = 1 << 22

// mixFrames sums one frame per speaker into out: each sample times its
// packet's volume times the speaker's gain (1 for a speaker without one),
// and voice heard only through listening also times listened, clipped to
// 16 bits only after the sum. acc is scratch space of out's length.
func mixFrames(acc []int32, out []int16, frames map[uint32]mixFrame, gains map[uint32]float64, listened float64) {
	clear(acc)
	for session, f := range frames {
		gain, ok := gains[session]
		if !ok {
			gain = 1
		}
		gain *= f.volume
		if f.listened {
			gain *= listened
		}
		for i := 0; i < len(f.pcm) && i < len(acc); i++ {
			acc[i] += int32(max(-maxScaled, min(maxScaled, float64(f.pcm[i])*gain)))
		}
	}
	for i, v := range acc {
		out[i] = int16(max(-32768, min(32767, v)))
	}
}

func (e *Engine) outputName() string {
	e.devMu.RLock()
	defer e.devMu.RUnlock()
	if e.outName == "" {
		return "system default"
	}
	return e.outName
}

// playbackStats is implemented by *device.Device.
type playbackStats interface {
	PlaybackDrops() uint64
	Underruns() uint64
}

// stallWatch flags an output device whose callback stopped pulling audio:
// frames are written (and dropped on the full ring) while the device
// reports no underruns either, i.e. it consumes nothing at all. A device
// must look stuck for stallWindows consecutive windows - a freshly opened
// stream may take a moment to start. It fires once per stall.
type stallWatch struct {
	at               time.Time
	drops, underruns uint64
	stuckWindows     int
	reported         bool
}

const (
	stallWindow  = 2 * time.Second
	stallWindows = 2
)

func (w *stallWatch) stalled(now time.Time, st playbackStats) bool {
	if w.at.IsZero() {
		w.at, w.drops, w.underruns = now, st.PlaybackDrops(), st.Underruns()
		return false
	}
	if now.Sub(w.at) < stallWindow {
		return false
	}
	drops, under := st.PlaybackDrops(), st.Underruns()
	stuck := drops-w.drops > 50 && under == w.underruns
	w.at, w.drops, w.underruns = now, drops, under
	if !stuck {
		w.stuckWindows, w.reported = 0, false
		return false
	}
	w.stuckWindows++
	if w.stuckWindows < stallWindows || w.reported {
		return false
	}
	w.reported = true
	return true
}
