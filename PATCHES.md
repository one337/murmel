# Gumble Fork Patches

Every patch applied to `internal/protocol` (the vendored fork of [layeh/gumble](https://github.com/layeh/gumble), upstream ref `d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9`) gets an entry in this file describing what was changed and why.

Vendored packages (import paths mechanically rewritten from
`layeh.com/gumble/...` to `github.com/one337/murmel/internal/protocol/...`):

- `gumble` → `internal/protocol/gumble`
- `gumble/MumbleProto` → `internal/protocol/gumble/MumbleProto`
- `gumble/varint` → `internal/protocol/gumble/varint`
- `gumbleutil` → `internal/protocol/gumbleutil`

Skipped: `gumbleopenal`, `gumbleffmpeg`, `opus` (gopus), `cmd/`, `_examples/`,
`misc/`. Upstream `LICENSE` (MPL-2.0) kept at `internal/protocol/gumble/LICENSE`
and `internal/protocol/gumbleutil/LICENSE`.

Every deviation from upstream is documented below as a `## P<n>` section:
`P0` is the verbatim vendoring itself, `P1` onwards are the patches. The
public history starts after most of them, so the sections, not the git
log, are the record.

---

## P0 - Vendoring: import layeh/gumble d1df60a verbatim

- **Commit**: `chore(vendor): import layeh/gumble d1df60a verbatim`
- **What**: copy of `gumble`, `gumble/MumbleProto`, `gumble/varint`,
  `gumbleutil` from upstream `d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9`, plus
  upstream `LICENSE` (MPL-2.0). The only textual change is the mechanical
  import-path rewrite (`layeh.com/gumble/gumble` →
  `io.github/murmel/internal/protocol/gumble`, same for `gumbleutil`), done
  with sed; verified via `diff -r` - zero non-import lines changed.
- **Why**: Murmel needs a maintained protocol core we can patch (see P1–P5)
  without dragging upstream's cgo extras (`gopus`, `go-openal`) into the main
  module.
- **Upstream**: https://github.com/layeh/gumble/tree/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9

---

## P1 - Replace gopus codec registration with an explicit registration

- **What**: upstream's Opus registration lived in the separate
  `layeh.com/gumble/opus` subpackage - an `init()` registering a gopus-backed
  generator (unmaintained cgo, embedded Opus 1.1.2). That subpackage was not
  vendored. Replacement: `internal/protocol/gumble/audiocodec_opus.go` adds
  `RegisterMurmelOpusCodec()`, an explicit (no init side effect) registration
  of the project Opus wrapper (`internal/audio/opus`, hraban/opus.v2 + system
  libopus) as codec type 4 via the verbatim `RegisterAudioCodec` registry.
  `audiocodec.go` (registry + `AudioCodec`/`AudioEncoder`/`AudioDecoder`
  interfaces) is untouched upstream code; the wrapper satisfies the interfaces
  structurally. The patch list that first lived in
  `internal/protocol/gumble/PATCHES.md` moved into this file, and `doc.go`'s
  codec section points at the explicit registration instead of the dropped
  import side effect.
- **Why**: drop the unmaintained gopus dependency from the main module while
  keeping the codec-registry interface stable as the drop-in hook for
  `internal/audio/opus` and any future codec implementation.
- **Upstream**: https://github.com/layeh/gumble/blob/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9/opus/opus.go

---

## P2 - Fix handleUserStats FromClient/FromServer copy-paste bug

- **Commit**: `fix(protocol): correct FromServer stat guards in handleUserStats (P2)`
- **What**: in `handleUserStats` (upstream `handlers.go:1124-1137`), the
  `packet.FromServer != nil` block guarded its Late/Lost/Resync assignments
  with `packet.FromClient.* != nil` (copy-paste). The guards now check
  `packet.FromServer.*`; a nil FromServer stat no longer writes a zero value
  that was never sent (nil-pointer write-through was masked by the mismatched
  guard, silently corrupting UserStats.FromServer).
- **Why**: wrong guard either overwrites real stats with zeros or crashes on a
  genuinely nil `packet.FromServer` field; `stats` subcommand of the interop
  CLI depends on these values being correct.
- **Upstream**: https://github.com/layeh/gumble/blob/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9/gumble/handlers.go#L1124-L1137 (no upstream issue filed; bug is obvious from the diff)

---

## P3 - Decode incoming audio off the TCP read loop

- **Commit**: `fix(protocol): decode incoming audio off the TCP read loop (P3)`
- **What**: upstream `handleUDPTunnel` decoded every incoming Opus frame
  synchronously and delivered it to `AudioListener`s over unbuffered
  channels - all on the network read goroutine, so a slow decode (or a
  listener that stalled its `AudioStreamEvent.C` channel) froze every
  protocol message including pings (upstream issue #38, documented at
  `gumble/event.go:10-12`). This patch splits the handler: `handleUDPTunnel`
  now only parses/varints the frame header, copies the payload (the read
  buffer is reused by `Conn.ReadPacket`) and enqueues an `audioJob` onto a
  bounded per-connection queue (`audioDispatchQueueSize` = 256 packets,
  ≈2.5 s of audio). A per-connection goroutine (`audioDispatchRoutine`,
  started in `DialWithDialer`, drained by `close(c.audioQueue)` when
  `readRoutine` exits) owns decoding and listener delivery; the decode and
  delivery code is moved verbatim from `handleUDPTunnel` into
  `audio_dispatch.go:dispatchAudio`. When the queue is full, packets are
  dropped instead of blocking the read loop; `Client.AudioDropped()` counts
  the drops. The codec is resolved on the read loop at enqueue time because
  `c.audioCodec` is written by `handleCodecVersion` on that goroutine. The
  P1 registration is unaffected - the registry still routes to
  `internal/audio/opus` via `RegisterMurmelOpusCodec`.
- **Why**: voice decode (cgo libopus) and consumer back-pressure must never
  stall control-channel processing; this is the precondition for the GTK app
  driving listeners from the UI thread.
- **Upstream**: https://github.com/layeh/gumble/issues/38

---

## P4 - Wire positional audio through AudioBuffer.writeAudio

- **Commit**: `fix(protocol): wire positional audio through writeAudio (P4)`
- **What**: upstream `AudioBuffer.writeAudio` (upstream `audio.go:71`) had
  a `// TODO: re-enable positional audio` and always passed `nil, nil, nil`
  to `Conn.WriteAudio`, even though the latter (upstream `conn.go:65`) has
  full positional support - three little-endian float32s appended after the
  Opus payload. This patch threads `X, Y, Z *float32` through `writeAudio`
  into `Conn.WriteAudio` and adds `Client.AudioOutgoingPositional(X, Y, Z)`,
  which behaves exactly like `AudioOutgoing` (which becomes
  `AudioOutgoingPositional(nil, nil, nil)` - wire format unchanged) but
  attaches the captured coordinates to every packet of the stream. Incoming
  positional parsing was already correct (now in `dispatchAudio`); receive
  side exposes it via `AudioPacket.HasPosition/X/Y/Z`.
- **Why**: positional audio (game/VR contexts) is part of the Mumble voice
  packet format and the plan's positional feature track; the send path was
  the missing half.
- **Upstream**: https://github.com/layeh/gumble/blob/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9/gumble/audio.go#L71 (TODO in vendored code)

---

## P5 - Close per-user audio streams and decoders on disconnect

- **Commit**: `fix(protocol): close per-user audio streams and decoders on disconnect (P5)`
- **What**: upstream never tore down a user's incoming-audio state when that
  user disconnected: the per-listener `audioEventItem.streams` channel was
  left open forever (listener goroutines ranging `AudioStreamEvent.C` hang,
  and the map entry leaks), and `user.decoder` (upstream TODO "de-reference
  after stream is done" at `handlers.go:106`) kept the cgo Opus decoder
  alive. `handleUserRemove` now enqueues a `gone` audio job; the dispatch
  goroutine - sole owner of stream-channel sends since P3, so closing there
  cannot race an in-flight send - closes the user's channels and clears the
  decoder (`closeUserAudio`). Enqueue is non-blocking on the full queue;
  the dispatch goroutine's exit sweep (run when `readRoutine` closes the
  audio queue at connection teardown) closes any still-open streams, so no
  path leaves a listener hanging. The decoder is cleared before the channel
  close so observers of the closed stream also see `decoder == nil`.
- **Why**: long-running sessions churn users; without this, every user that
  ever spoke leaks a goroutine-pair endpoint, a map entry and an Opus
  decoder for the life of the connection.
- **Upstream**: https://github.com/layeh/gumble/blob/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9/gumble/handlers.go#L103-L113 (TODOs in vendored code)

---

## P6 - Guard varint Encode against MinInt64 overflow recursion

- **Commit**: `fix(protocol): guard varint Encode against MinInt64 overflow recursion (P6)`
- **What**: upstream `varint.Encode` (upstream `gumble/varint/write.go`) handles
  negative values with the recursive form `0xF8 + Encode(-value)`. For
  `math.MinInt64`, negation overflows in two's complement (`-MinInt64 ==
  MinInt64`), so the recursion never makes progress: it recursed forever,
  walking one byte deeper per call until it ran off the end of the caller's
  buffer and panicked with index-out-of-range (with a 10-byte buffer, after
  consuming it). The guard emits the magnitude 2^63 directly in the 64-bit
  form: `0xF8 0xF4 0x80 00 00 00 00 00 00 00` - exactly `MaxVarintLen` bytes,
  terminating. `Decode` needed no change: the 64-bit form's unsigned payload
  2^63 wraps to `MinInt64`, and the recursion's negation `-MinInt64` wraps
  back to `MinInt64`, so the encoding roundtrips (pinned by
  `TestEncodeMinInt64Terminates` alongside `MinInt64+1 == -MaxInt64`).
- **Why**: any field that ever carried `MinInt64` (or an attacker-controlled
  varint echoed back) turned an O(1) encode into unbounded recursion →
  buffer/stack exhaustion panic. Found by the varint edge-case tests; no Mumble
  protocol field currently sends negative values, so this is latent rather
  than reachable from a stock server.
- **Proof**: pre-fix, `Encode(buf, math.MinInt64)` panics with
  `index out of range` after exhausting the buffer (each recursion level
  shifts the slice by one: `b[1:]`); post-fix it returns 10 bytes and
  `Decode(Encode(MinInt64)) == MinInt64`. Edge-table rows pin the exact wire
  bytes; the seeded property test (10k values, seed 1) covers every other range.
- **Upstream**: https://github.com/layeh/gumble/blob/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9/gumble/varint/write.go (latent upstream bug; single-value overflow guard, wire format unchanged for every other value)

---

## P7 - Implement CryptSetup handling (key exchange + both resync directions)

- **Commit**: `feat(protocol): implement CryptSetup key exchange + resync handling (P7)`
- **What**: upstream `handleCryptSetup` (upstream `handlers.go:898-900`) returned
  `errUnimplementedHandler` - CryptSetup messages were silently dropped (the
  read loop ignores handler errors), so the OCB2 key material the server
  sends after authentication was thrown away and native UDP voice was
  impossible. The new `cryptsetup.go` implements the full official-client
  state machine (`MainWindow::msgCryptSetup`, verified against Murmur 1.5
  `Messages.cpp`/`Server.cpp doSync`):
  full `{key, client_nonce, server_nonce}` → `SetKey` (client_nonce
  encrypts, server_nonce decrypts); `{server_nonce}` only → `SetResync`
  (answer to our resync request); empty or `{client_nonce}` only →
  server-initiated resync: reply with our current encrypt IV, change
  nothing locally. `requestCryptResync()` sends the empty CryptSetup that
  Murmur answers with `{server_nonce: its encrypt IV}`. Key material lives
  in a new mutex-guarded `Client.crypt` (`lockedCrypt`) over
  `internal/protocol/crypt` - the rolling nonces are touched from the
  read loop, the UDP loops and voice writers concurrently, and
  `crypt.CryptState` is not concurrency-safe.
- **Why**: precondition for native UDP voice (P8); also stops silently
  ignoring a control message every Murmur session receives.
- **Upstream**: https://github.com/layeh/gumble/blob/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9/gumble/handlers.go#L898-L900 (unimplemented stub)

---

## P8 - Native UDP voice transport (CryptSetup-driven, with TCP-tunnel fallback)

- **Commit**: `feat(protocol): native UDP voice with CryptSetup + resync + TCP fallback (P8)`
- **What**: upstream gumble never speaks UDP - all voice is tunneled through TCP
  UDPTunnel messages, and its `ping.go` only implements the *unencrypted*
  pre-1.2 crypto-ping. This patch adds `udp.go`: a per-`Client` transport
  (created by `DialWithDialer` when the new `Config.UDPVoice` is set) that
  binds a connected UDP socket to the server address and speaks the legacy
  UDP wire format the client's protocol version advertises. Every datagram
  is OCB2-encrypted through P7's `lockedCrypt` (`crypt.CryptState`,
  keys from the server's CryptSetup). Lifecycle mirrors the official
  client (`ServerHandler.cpp`): once a full CryptSetup installs key
  material the transport probes with encrypted pings (header byte 0x20 +
  varint timestamp) at a ~1 s cadence; the first decrypted datagram
  activates it, after which outgoing voice routes over UDP; no decryptable
  packet within 3 s of start (handshake window) or 5 s while active
  (good window - official client disconnects there, we degrade) →
  fallback to the TCP tunnel (and back, see P55); socket write errors fall back
  immediately. Voice is never dropped by the switch: `sendVoicePacket`
  reports false and the caller re-sends the same standalone packet bytes
  through `Conn.WriteAudio`. Persistent decrypt failures (≥
  `crypt.ResyncThreshold`) trigger the P7 resync request (rate-limited to
  one per 5 s). To make both transports carry byte-identical packets,
  `Conn.WriteAudio`'s framing moved into `buildVoicePacket` (the exact
  bytes the framing golden tests pin), and the UDPTunnel receive handler was
  split into `handleVoicePacket` - the same parse the UDP receive loop
  feeds decrypted datagrams into. Exposed: `Client.VoiceTransport()`
  ("udp"/"tcp", shown in the connection info) and `Client.UDPVoiceStats()`
  (pings/voice/resync/fallback counters, written to the log and printed by
  murmel-cli).
- **Why**: UDP is Mumble's primary voice path - TCP-tunneling every 10 ms
  frame adds head-of-line latency and collapses under minor loss; native
  UDP with automatic fallback gives the GNOME client official-client
  transport parity.
- **Proof**: `udp_test.go` runs against a loopback fake-Murmur UDP endpoint
  with the production timing constants: `TestUDPPingPacketCodec` (ping
  format golden + rejects), `TestUDPCryptResync` (8 corrupt datagrams →
  empty CryptSetup request on TCP → `{server_nonce}` answer → next packet
  decrypts; no fallback), `TestUDPFallback` (bound-sink blackhole →
  fallback in ~3 s < 5 s bound → voice continues via UDPTunnel with the golden
  golden bytes), `TestUDPVoiceDatagramMatchesTCPTunnel` (UDP datagram
  plaintext == TCP tunnel body, byte-for-byte). Verified live against the
  harness server in both directions (transport=UDP, peerbot decodes
  496/500 buffers).
- **Upstream**: https://github.com/layeh/gumble/blob/d1df60a3cc14e2d47e2b46d0d887dc79c2ff64c9/gumble/ping.go (unencrypted ping only; no CryptState integration, no voice transport)

## P9 - Nil-guard Channel.Permission for client-less channels

**What**: `Channel.Permission()` returns `nil` when the channel has no
attached client instead of dereferencing `c.client.permissions` and
panicking.

**Why**: The documented contract is "nil if the permissions are unknown".
Channels constructed outside a live connection (bus bridge unit tests,
tooling) have no client back-reference and crashed with SIGSEGV
(bus `TestBridgeConnectSeedsTree`). Production clients always set
`channel.client`, so behavior there is unchanged.

**Upstream**: layeh/gumble `gumble/channel.go` (same latent panic);
not reported upstream - dormant since 2019.

## P10 - Return from Dial when the connection closes before sync

**What**: `DialWithDialer` also selects on `client.end` while waiting for
`ServerSync`/`Reject`, returning an error when the read loop exits first.

**Why**: Without a dialer deadline (Murmel dials without one because the
TOFU trust dialog runs inside the TLS handshake) a server that closed the
connection before syncing left Dial - and the connect flow - blocked
forever with no error shown.

**Upstream**: layeh/gumble `gumble/client.go` (same select without an end
case); not reported upstream.

## P11 - Announce protocol version 1.4.0 and release "Murmel"

**What**: `ClientVersion` is 1.4.0 (was 1.3.0); the Version packet's
release string is "Murmel" (was "gumble").

**Why**: murmur ≥ 1.4 sends every pre-1.4 client a "[WARNING]: This
server has the ChannelListener feature enabled but your client version
does not support it" text message on connect. 1.4 is the highest version
that keeps the legacy UDP audio format; 1.5.0 would make murmur switch to
protobuf UDP audio packets, which this fork does not speak.

**Since P45**: `ClientVersion` is 1.5.0, and the fork speaks the protobuf
format with servers since 1.5.

**Upstream**: layeh/gumble `gumble/client.go` (`ClientVersion = 1<<16 | 3<<8 | 0`).

## P12 - Expose server version, bandwidth limit and server-side crypt stats

**What**: `Client.ServerVersion()`, `Client.MaxBandwidth()` and
`Client.ServerCryptStats()` (the good/late/lost counters the server
reports for our UDP stream in its ping replies). Upstream discarded the
Version message and these Ping fields.

**Why**: Diagnosing voice that leaves the client but never reaches other
users requires knowing what the server received and decrypted.

**Upstream**: layeh/gumble `gumble/handlers.go` (`handleVersion` is a
no-op; `handlePing` reads only the timestamp).

## P13 - Size the encoder byte budget by packet length and bitrate

**What**: `AudioBuffer.writeAudio` asks `Client.audioDataBytes` for the
budget: `Config.AudioDataBytes` per 10 ms frame in the buffer, or, once
`Client.SetAudioBitrate` is set, exactly bitrate × packet duration / 8.
Every packet is capped at `AudioMaxPacketBytes` (1000) so the datagram
fits Mumble's 1024-byte voice buffer.

**Why**: Murmel sends 20 ms packets by default (like the official
client), offers 10/20/40/60 ms, and lets the user pick 32–192 kb/s. The
byte budget was a fixed 40 bytes per buffer, which capped Opus at
32 kb/s for 10 ms packets and at half that for 20 ms packets.

**Upstream**: layeh/gumble `gumble/audio.go` (`dataBytes := client.Config.AudioDataBytes`).

## P14 - Keep the root channel permissions from ServerSync

**What**: `handleServerSync` stores `ServerSync.permissions` as the
permissions of the root channel (ID 0), the same way a PermissionQuery
answer is stored, so `Channel.Permission()` knows them from the start.

**Why**: Kick, ban and registering users are root-channel permissions.
Without them the UI could not tell whether to offer those actions (nor
the ban list and registered users) until it queried the root channel.

**Upstream**: layeh/gumble `gumble/handlers.go` (`handleServerSync` ignores `Permissions`).

## P15 - Deliver ACLs that come without user names

**What**: `handleACL` fires the ACL event at once when the ACL references
no users. Otherwise it still waits for the QueryUsers message with their
names, but `readRoutine` delivers the pending ACL (without names) as soon
as any other message arrives instead.

**Why**: The server follows an ACL with QueryUsers only when it has names
to send. Upstream always waited for it, so an ACL without (resolvable)
user references - the root channel's default ACL, for one - never
reached the application, and the channel editor kept loading.

**Upstream**: layeh/gumble `gumble/handlers.go` (`handleACL` stores `tmpACL`, `handleQueryUsers` fires the event).

## P16 - Dial that gives up before logging in

**What**: New `DialContext(ctx, dialer, addr, config, tlsConfig)`;
`DialWithDialer` calls it with `context.Background()`. The TCP connect
and TLS handshake go through `tls.Dialer.DialContext`, the context is
checked once more right before Version and Authenticate are sent, and
the wait for ServerSync also ends with the context. Once the client is
returned, the context has no effect on it.

**Why**: When the user connects anew while an earlier attempt is still
connecting, the earlier attempt must not log in afterwards: with the same
registered account the server would drop the newer session as a ghost.

**Upstream**: layeh/gumble `gumble/client.go` (`DialWithDialer` uses `tls.DialWithDialer` and has no way to cancel).

## P17 - Pass on every kind of refusal

**What**: `handlePermissionDenied` no longer drops refusals of type H9K.
New `PermissionDeniedType` constants: `PermissionDeniedH9K`,
`PermissionDeniedChannelListenerLimit` (12) and
`PermissionDeniedUserListenerLimit` (13); the generated protocol code
predates the listener limits, so the two are plain numbers. Types this
code has no name for still reach the listeners with their number.

**Why**: The application tells the user why the server refused an action,
for every type the server can send.

**Upstream**: layeh/gumble `gumble/handlers.go` (`handlePermissionDenied` rejects H9K as an invalid message) and `gumble/event.go` (no listener-limit types).

## P18 - Drop helpers the application does not use

**What**: Removed `gumbleutil.ChannelPath` and `gumbleutil.Main` (the
command line bot helper). `parsePingPacket` (added with P8) moved into
the test file, its only user.

**Why**: Code without a caller. `ChannelPath` followed the parent chain
without a limit and would hang on a server that sends a channel loop.

**Upstream**: layeh/gumble `gumbleutil/channel.go` and `gumbleutil/main.go`.

## P19 - Import paths follow the new module path

**What**: The module is now `github.com/one337/murmel`; every import of
the fork reads `github.com/one337/murmel/internal/protocol/...` instead of
the path from P0. No other line changed.

**Why**: The module path names the repository the code lives in.

**Upstream**: none, the import paths are the fork's own.

## P20 - Drop the plain-text helper

**What**: Removed `gumbleutil.PlainText` (`gumbleutil/textmessage.go`).

**Why**: The application turns message HTML into plain text with its own
function, which also serves the notification preview and the rich-text
fallback; the helper had no caller left.

**Upstream**: layeh/gumble `gumbleutil/textmessage.go`.

## P21 - Mumble messages from google.golang.org/protobuf

**What**: `protoc-gen-go` v1.36.12 now produces
`MumbleProto/Mumble.pb.go`, and the fork uses `google.golang.org/protobuf`
instead of `github.com/golang/protobuf` v1.3.1. The schema did not change: it is
`Mumble.proto` from Mumble commit `5a4f5297` (2020-02-28), the revision
the previous file was generated from. `generate_main.go` now fetches that
revision instead of the newest one and builds the generator at the version
in `go.mod`. `MumbleProto/wire_test.go` checks that every message keeps
its bytes on the wire.

**Why**: `github.com/golang/protobuf` is superseded and v1.3.1 is from
2019; generating from the newest `Mumble.proto` would have changed the
messages without notice.

**Upstream**: layeh/gumble `gumble/MumbleProto/Mumble.pb.go` and
`generate_main.go`.

## P22 - Counters use the sync/atomic types

**What**: `Client.tcpPingAvg`, `Client.tcpPingVar`, `Client.audioDropped`
and `udpTransport.connWritesFailed` are `atomic.Uint32` fields instead of
plain `uint32` fields read and written with `atomic.LoadUint32`,
`StoreUint32` and `AddUint32`.

**Why**: With the atomic types every access is atomic by construction; a
plain read of a field that is written concurrently no longer compiles.

**Upstream**: layeh/gumble `gumble/client.go` and `gumble/handlers.go`
(`tcpPingAvg`, `tcpPingVar`); `audioDropped` comes from P3,
`connWritesFailed` from P8.

## P23 - Count ping replies atomically

**What**: `Client.tcpPacketsReceived` is an `atomic.Uint32`. `handlePing`
uses the value its increment returns, and `pingRoutine` copies the count
into its own variable before each ping instead of handing the field's
address to the message. `ping_test.go` sends a ping while replies arrive.

**Why**: The ping message read the field while it was marshalled, at the
same time as the read loop incremented it with `atomic.AddUint32`; the race
detector reported this as a data race.

**Upstream**: layeh/gumble `gumble/client.go` and `gumble/handlers.go`.

## P24 - Drop the unread UDP write counter

**What**: Removed `udpTransport.connWritesFailed`.

**Why**: It was only incremented when a UDP write failed and never read;
the failed write already switches voice back to the TCP tunnel.

**Upstream**: none, the counter came with P8.

## P25 - Drop an unused error and fix a parameter name

**What**: Removed the error variable `errNoCodec`. The parameter of
`User.SetSuppressed` is spelled `suppressed`.

**Why**: Nothing returned `errNoCodec`; an unknown codec is reported as
`errUnsupportedAudio`. The parameter name was misspelled.

**Upstream**: layeh/gumble `gumble/handlers.go` and `gumble/user.go`.

## P26 - Simplify three expressions staticcheck reports

**What**: `ClientVersion` is written `1<<16 | 4<<8` with the version as a
comment. `varint.Encode` writes the 64-bit form for every remaining value,
without the comparison against `math.MaxInt64` and the `return 0` after
it. The ping reply is looked up with `ids[string(…)]` directly.

**Why**: OR with 0 and comparing an `int64` with `math.MaxInt64` have no
effect; `return 0` was unreachable, as every non-negative `int64` fits the
64-bit form. The direct lookup lets the compiler skip the string copy.

**Upstream**: layeh/gumble `gumble/client.go`, `gumble/ping.go` and
`gumble/varint/write.go`.

## P27 - Discard ignored errors explicitly

**What**: Calls whose error gumble ignores (closing the connection after
a failure, read deadlines, the ping packet, the result of a message
handler) assign it to `_`, with a comment where the reason is not obvious.

**Why**: errcheck reports silently dropped errors; the behaviour stays the
same. A message its handler rejects is still dropped and the connection
continues.

**Upstream**: layeh/gumble `gumble/client.go`, `gumble/conn.go`,
`gumble/handlers.go` and `gumble/ping.go`.

## P28 - Mark the test dials without certificate checks

**What**: The two dials in `dial_test.go` that skip certificate
verification carry a `//nolint:gosec` comment naming the reason.

**Why**: gosec reports `InsecureSkipVerify`; the tests talk to a local
server with a throwaway certificate.

**Upstream**: none, `dial_test.go` is Murmel's.

## P29 - Read only the 13 size bits of a voice frame

**What**: `handleVoicePacket` takes the frame size as `length & 0x1FFF`
instead of clearing only the last-frame bit, and still drops a packet whose
frame does not fit. `voicepacket_test.go` checks the size field and fuzzes
the parsing and decoding of voice packets; `testdata/fuzz` keeps the input
that crashed it.

**Why**: A negative size (varint forms `0xF8` and `0xFC`) passed the length
check and made the audio goroutine slice the payload with a negative
bound, which panicked and ended the program. The official client reads
the same 13 bits.

**Upstream**: layeh/gumble `gumble/handlers.go` (`handleUDPTunnel`); since
P3 the frame is sliced in `audio_dispatch.go`.

## P30 - Report the end of the connection attempt once

**What**: `handleServerSync` and `handleReject` hand the outcome of the
connection attempt to `DialContext` through `finishConnect`, which acts
only on the first call. The `connect` channel has room for one outcome.
`newClient` builds the client for `DialContext` and the tests.
`connect_test.go` covers a repeated ServerSync, repeated rejections and
a rejection without a waiting dial, and fuzzes sequences of server
messages; `testdata/fuzz` keeps the inputs that broke them.

**Why**: A second ServerSync closed the already closed channel and the
panic ended the program. A Reject sent on the unbuffered channel, so a
second Reject, or one that arrived after the dial had given up, blocked
the read loop for good.

**Upstream**: layeh/gumble `gumble/handlers.go` (`handleServerSync`,
`handleReject`) and `gumble/client.go` (`DialWithDialer`).

## P31 - Send the own mute and deafen state right after authenticating

**What**: `Config` has `SelfMuted` and `SelfDeafened`. When either is set,
`DialContext` sends a `UserState` with both right after `Authenticate`,
before the server's `ServerSync`. `selfstate_test.go` checks that the
message arrives before the sync and that an unmuted client sends none.

**Why**: A client that sets its state only after `DialContext` returns
leaves a gap in which the server lists it as able to speak and hear. The
official client sends the same message directly after authenticating;
the server handles it once the authentication is done.

**Upstream**: layeh/gumble `gumble/client.go` (`DialWithDialer`) and
`gumble/config.go`.

## P32 - Create the context action map with the client

**What**: `newClient` creates `ContextActions` together with `Users` and
`Channels`. `connect_test.go` adds and removes a context action;
`testdata/fuzz/FuzzHandleMessages` keeps the message that broke it.

**Why**: A `ContextActionModify` that adds an action wrote into the nil
map, and the panic in the read loop ended the program.

**Upstream**: layeh/gumble `gumble/client.go` (`DialWithDialer`).

## P33 - Drop a UserState that names an unknown channel or user

**What**: `handleUserState` checks the channel, the actor and, for a new
user, the root channel before it changes anything, and releases the state
lock when it drops the message. `connect_test.go` covers each case;
`testdata/fuzz/FuzzHandleMessages` keeps a message that moves a user to an
unknown channel.

**Why**: For an unknown channel the handler took the state lock a second
time instead of releasing it, so the read loop hung and every later
`Client.Do` blocked. It had also already removed the user from the old
channel, and an unknown actor left a half-created user behind.

**Upstream**: layeh/gumble `gumble/handlers.go` (`handleUserState`).

## P34 - Release every lock with defer

**What**: Each place that takes `Client.volatile`, the UDP transport's
mutex or the ping ID lock releases it with `defer` right after taking it;
the message handlers hold the lock in a function literal and fire their
listeners after it returns, as before. `locks_test.go` checks this for
every lock in the package. The listener loops (`listeners.go`,
`dispatchAudio`) keep releasing the lock around each listener call.

**Why**: A panic while a lock was held left it locked, and the next
`Client.Do` blocked for good.

**Upstream**: layeh/gumble `gumble/handlers.go`, `gumble/ping.go`; the UDP
transport is Murmel's own.

## P35 - End the connection, not the program, on a panic

**What**: `recover.go` catches a panic in a message handler or in a
listener it calls (`handleMessage`, read loop), in audio decoding or an
audio listener (`runAudioJob`, dispatch goroutine) and in handling a UDP
datagram (`receiveDatagram`, UDP read loop). It logs the message type and
the stack, never the message itself. The read loop and the dispatch
goroutine close the connection, which ends with the new
`DisconnectServerData` (or `ErrServerData` from Dial before the sync); after
a failure the dispatch goroutine drops the remaining jobs until the queue
closes. A UDP failure moves voice to TCP and reports the new
`EventListener.OnVoiceFallback`. `recover_test.go` covers each case.

**Why**: A panic on any of these goroutines ended Murmel, as the
`ContextActionModify` crash (P32) did; a faulty message from one server
now only costs that connection.

**Upstream**: layeh/gumble `gumble/client.go` (`readRoutine`),
`gumble/event.go`, `gumble/listeners.go`, `gumbleutil/listener.go`,
`gumbleutil/listenerfunc.go`; the audio dispatch goroutine and the UDP
transport are Murmel's own.

## P36 - Messages from the schema of Mumble 1.6

**What**: `MumbleProto/Mumble.pb.go` is generated from `Mumble.proto` of
Mumble 1.6.870 (commit `854c0d86`) instead of commit `5a4f5297` (2020);
`generate_main.go` fetches that revision. The messages gain the fields of
Mumble 1.4 to 1.6 (channel listeners in `UserState`, `version_v2` in
`Version` and `SuggestConfig`, `client_type` in `Authenticate`,
`NoNewConnections` in `Reject`, `ban_certificate` and `ban_ip` in
`UserRemove`, `rolling_stats` in `UserStats`, `recording_allowed` in
`ServerConfig`, the listener limits in `PermissionDenied`) and the
message `PluginDataTransmission`. The old `version` fields are named
`version_v1` now, so the code reads `VersionV1`; the listener limit
constants use the generated names. `MumbleProto/wire_legacy_test.go` checks
that every message as the old schema wrote it reads without unknown fields
and encodes to the same bytes again.

**Why**: The fork could not read what servers since Mumble 1.4 send, such
as who listens to a channel. Nothing changes on the wire for the fields
the client already used.

**Upstream**: layeh/gumble `gumble/MumbleProto/Mumble.pb.go`,
`generate_main.go`, `gumble/client.go`, `gumble/handlers.go`,
`gumble/event.go`.

## P37 - Keep track of who listens to which channel

**What**: `User.ListeningChannels` returns the channels a user listens to
without being in them (channel listeners). `handleUserState` applies
`listening_channel_add` and `listening_channel_remove` and reports a change
as the new `UserChangeListening`; a channel the client does not know is
skipped on its own, the rest of the message still applies.
`handleChannelRemove` drops the removed channel from every user.
`listening_test.go` covers each case; `testdata/fuzz/FuzzHandleMessages`
keeps a message that listens to an unknown channel.

**Why**: Servers since Mumble 1.4 tell every client who listens to a
channel; the application shows it.

**Upstream**: layeh/gumble `gumble/user.go`, `gumble/handlers.go`
(`handleUserState`, `handleChannelRemove`), `gumble/event.go`.

## P38 - Stop listening to channels

**What**: `User.StopListening` sends one `UserState` with
`listening_channel_remove` for the given channels (none: nothing is
sent); it is meant for the client's own user.

**Why**: The server restores a registered user's listeners when they
connect; the application lets one end listening one did not start in it,
also in all channels at once (one message, so a server's message limit
does not drop some of them).

**Upstream**: layeh/gumble `gumble/user.go`.

## P39 - Name the rejection of a server that takes no new connections

**What**: `RejectNoNewConnections` names the rejection type that servers
since Mumble 1.5 send while they take no new connections (for example in
read-only mode); `RejectError.Error` says so instead of "unknown type 9".

**Why**: The application tells this case apart: it shows its own text and
tries again, as for a full server.

**Upstream**: layeh/gumble `gumble/reject.go`.

## P40 - Listen in on a channel

**What**: `User.Listen` sends a `UserState` with `listening_channel_add`
for the given channel; it is meant for the client's own user.
`PermissionListen` names Mumble's Listen permission (0x800).

**Why**: The application lets one listen in on a channel from its menu
and greys the entry out where the server denies the permission.

**Upstream**: layeh/gumble `gumble/user.go`, `gumble/permission.go`.

## P41 - Name the permission to reset user content

**What**: `PermissionResetUserContent` names Mumble's Reset User Content
permission (0x100000, root channel only).

**Why**: The permission editor lists it, so it can be seen and set.

**Upstream**: layeh/gumble `gumble/permission.go`.

## P42 - End UDP receiving before the audio queue closes

**What**: At the end of a connection `readRoutine` closes the UDP
transport before the audio queue, and `udpTransport.close` returns only
after the UDP read loop has ended. `udp_test.go` covers a datagram that is
being handed over while the connection ends.

**Why**: A voice datagram the read loop handled in the moment between the
two steps was sent on the closed queue; since P35 that only moved voice to
TCP and reported a faulty datagram on a connection that was ending anyway.

**Upstream**: layeh/gumble `gumble/client.go` (`readRoutine`); the UDP
transport is Murmel's own.

## P43 - The UDP message schema of Mumble 1.5

**What**: `protoc-gen-go` v1.36.12 produces `MumbleUDP/MumbleUDP.pb.go`
from `MumbleUDP.proto` of Mumble 1.6.870 (commit `854c0d86`, unchanged
since 1.5 apart from the copyright line); `generate_main.go`
fetches that revision, as for `MumbleProto`. `MumbleUDP/wire_test.go`
reads the audio and ping messages laid out as Mumble's own encoder writes
them.

**Why**: Servers since Mumble 1.5 send voice and UDP pings as these
messages to clients that announce 1.5 or newer.

**Upstream**: none; layeh/gumble knows only the older format.

## P44 - Read versions in the format of Mumble 1.5

**What**: `Version` and `ServerVersion` keep `version_v2` as `V2` next to
the legacy `Version` field; `Full` returns `V2`, or the legacy value
converted when the peer sent no `V2`, as Mumble's `getVersion` does.
`SemanticVersion` returns the components from `Full`, with a 16-bit patch
number. `ServerVersion.String` shows the full patch number when the server
names no release.

**Why**: The legacy format caps the patch number at 255, so Mumble 1.6.870
read as 1.6.255 (for example in the user information of another user).

**Upstream**: layeh/gumble `gumble/version.go`, `gumble/handlers.go`
(`parseVersion`); `ServerVersion` is the fork's own (P12).

## P45 - Voice and UDP pings in the format of Mumble 1.5

**What**: The client announces 1.5.0 in both fields of its Version
message (`ClientVersion`, `ClientVersionV2`). Once the server announced
1.5 or newer (`Client.protobufUDP`), voice and UDP connectivity pings take
the MumbleUDP format: a header byte (audio 0, ping 1) and the message.
Outgoing voice carries target, frame number, Opus data, position and the
terminator flag; voice from the server is read with its sender, context,
position and `volume_adjustment` (`AudioPacket.VolumeAdjustment`, 1 when
the server sent none or a factor that is not a positive finite number).
UDP and the TCP tunnel carry the same bytes. Before the server's Version
message and with older servers the legacy format stays; in it a datagram
with header byte 1 counts as a ping in the new format, as in Mumble's
decoder. `audioJob.target` is 32 bits wide for the context.

**Why**: The official clients speak this format with current servers;
servers convert voice between the formats for each receiver.

**Upstream**: layeh/gumble `gumble/client.go`, `gumble/conn.go`,
`gumble/handlers.go` (`handleUDPTunnel`), `gumble/audio.go`; the UDP
transport (`udp.go`) is the fork's own.

## P46 - Ping saved servers in the format of their version

**What**: `PingVersion` pings as the connection dialog of the official
client does: every ping asks for the server's details; a server whose
version is not known yet gets the ping in the legacy format and in the
format of Mumble 1.5, a known one only in the format of its version.
Replies are read in both formats; one in the new format carries the full
version (`PingResponse.Version.V2`). `Ping` is `PingVersion` for an
unknown version.

**Why**: The list of saved servers passes the version of the last reply
on to the next ping, so servers since 1.5 are pinged in their own format.

**Upstream**: layeh/gumble `gumble/ping.go`.

## P47 - Volume of a channel one listens to

**What**: `User.SetListeningVolume` sends a `UserState` with
`listening_volume_adjustment` (channel and factor) for the client's own
user. A `UserState` for that user keeps the reported factor per channel
(`User.ListeningVolume`, `UserChangeListeningVolume`), as the official
client does only for its own session; unknown channels and factors that
are negative, infinite or not a number are skipped. Stopping to listen
and removing the channel drop it. `Client.ServerAppliesListeningVolume`
says whether the server applies the factor itself (since Mumble 1.5).

**Why**: The application sets the volume of a channel one listens in on
from the menu of one's own listener row and shows the server's value.

**Upstream**: layeh/gumble `gumble/user.go`, `gumble/handlers.go`,
`gumble/event.go`.

## P48 - Ping to a closed port fails at once

**What**: `PingVersion` ends with the error of a packet it cannot send,
for the first ping and for every resend, instead of dropping it and
waiting for the timeout. The ping itself runs in `ping`, which takes the
connection `PingVersion` opened, so tests can ping over a connection
whose sends fail.

**Why**: A ping in both formats sends two packets right after another;
the error of a closed port arrives on the second one. Dropping it made
the ping wait for the whole timeout instead of reporting the closed port.

**Upstream**: layeh/gumble `gumble/ping.go`.

## P49 - A ping ends with its context

**What**: `PingVersion` takes a context and ends as soon as it ends, with
the context's error. `Ping` keeps its signature and pings without one.

**Why**: The list of saved servers stops its pings when the connection
dialog closes, instead of waiting for the timeout of a server that does
not answer.

**Upstream**: layeh/gumble `gumble/ping.go`.

## P50 - Whether a channel restricts entering

**What**: A `ChannelState` sets `Channel.EnterRestricted` (one of the
channel's own rules denies entering, e.g. a password) and
`Channel.CanEnter` (the server lets the client in; `Channel.EnterKnown`
once the server said so), and reports a change as `ChannelChangeEnter`.
The server sends both since Mumble 1.4, and `CanEnter` again for every
channel when the client's access tokens change.

**Why**: The application offers listening in on a password-protected
channel the client cannot enter yet, and asks for the password when the
server refuses.

**Upstream**: layeh/gumble `gumble/channel.go`, `gumble/handlers.go`,
`gumble/event.go`.

## P51 - A rejection wins over the connection closing

**What**: When the read loop has ended while `DialContext` waits, a
`Reject` read just before the connection closed is returned instead of
"connection closed by server during synchronization".

**Why**: A server that rejects a client closes the connection at once,
and the client closes it on the rejection too. Both outcomes were ready
together and `select` picked one at random, so a refused login could be
reported as a dropped connection and the application connected again
instead of asking the user. Likewise a `ServerSync` on a connection
that has already ended is always reported as closed, so the application
connects again instead of taking over a client that is gone.

**Upstream**: layeh/gumble has no end case (see P10); not affected.

## P52 - Number voice packets in frames of 10 ms

**What**: The number of an outgoing voice packet advances by the 10 ms
frames the packet before it holds, not by one.

**Why**: The official client places received audio by that number times
10 ms. Packets of 20 ms or more, numbered one by one, overlapped there:
voices sounded chopped.

**Upstream**: layeh/gumble `gumble/client.go` sends packets of 10 ms by
default, for which both counts agree.

## P53 - Received voice with its packet number, undecoded on request

**What**: An `AudioPacket` carries the packet's Opus data, its number, the
end-of-stream mark and the time it arrived. A listener that implements
`EncodedAudioListener` gets its packets without decoded audio; they are
decoded only for other listeners. `handleVoicePacketLegacy` and
`handleVoicePacketProtobuf` no longer drop the number and the mark.

**Why**: Decoding in the order of arrival cannot put swapped packets in
order nor replace lost ones. The application's receive buffer
(`internal/audio/jitter`) does both before it decodes.

**Upstream**: layeh/gumble `gumble/audio.go`, `gumble/handlers.go`.

## P54 - The server is told when voice leaves UDP

**What**: When the UDP transport falls back, the client sends a ping
through the TCP UDPTunnel.

**Why**: The server chooses the way to each client on its own: UDP, until
a packet from that client comes through the tunnel (`Server.cpp`,
`aiUdpFlag`). Somebody who listened without speaking heard nothing more
after UDP had failed, or never heard anything where UDP reached the server
but not the client. A ping switches the server over without anybody else
noticing.

**Upstream**: layeh/gumble has no UDP transport (see P8); not affected.

## P55 - Voice returns to UDP

**What**: After a fallback the UDP transport keeps its socket and goes on
pinging, once a second. When three pings in a row came back, outgoing voice
takes UDP again. An error the network reports on the socket falls back too,
but no longer ends the transport. Only a datagram that could not be handled
(P35) still ends it for good.

**Why**: One outage of five seconds kept voice on TCP, with its longer
delays, until the connection ended. The official client returns as well
(`ServerHandler.cpp`).

**Upstream**: layeh/gumble has no UDP transport (see P8); not affected.

## P56 - Clients, channels and users have a serial

**What**: `Client`, `Channel` and `User` have a `Serial`, a number that is
given out once in the process and never again.

**Why**: A server gives the session of a user who left and the ID of a
removed channel to others later, and another server uses the same numbers
from the start. The application remembers the serial of what the user saw
and compares it before it sends anything about it.

**Upstream**: layeh/gumble `gumble/client.go`, `gumble/channel.go`,
`gumble/user.go`.

## P57 - Bans go back to the server as they came

**What**: `Ban` keeps the entry it was received in, and `BanList` sends that
entry for a ban nobody changed. A changed or new ban is sent with its name,
certificate hash and start too.

**Why**: Saving replaces the server's whole list. Upstream sends only
address, mask, reason and duration, so lifting one ban took the name and the
certificate from all others and started their time again.

**Upstream**: layeh/gumble `gumble/bans.go`, `gumble/handlers.go`.

## P58 - Voice goes to the address the server answered on

**What**: The UDP socket is dialed to the remote address of the TCP
connection instead of the server's name.

**Why**: A name can lead to several addresses, and the server need not be on
all of them. Dialing the name again took its first address for UDP, while TCP
had moved on to the one that answered: voice then stayed on TCP, with its
longer delays. The certificate is still checked against the name.

**Upstream**: layeh/gumble has no UDP transport (see P8); not affected.
