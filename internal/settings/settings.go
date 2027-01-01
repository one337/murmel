package settings

import "log/slog"

// SchemaID is the GSettings schema id of the application. It must match the
// id in data/io.github.one337.murmel.gschema.xml.
const SchemaID = "io.github.one337.murmel"

// The range of jitter-target-frames that is offered and used: audio
// buffered per speaker on top of what the network calls for, in 10 ms
// frames, as in the official client ("Default Jitter Buffer"). The schema
// allows more, for values saved when the setting reached to 80 ms: GSettings
// would replace a value outside its range by the default.
const (
	// StartPageAll as StartPageConnections: all saved connections.
	StartPageAll = -1

	JitterTargetFramesMin = 1
	JitterTargetFramesMax = 5
)

// ServerEntry is one saved server (see Store). Label is the user's own name for it ("" for none); an
// entry saved before labels existed has none.
type ServerEntry struct {
	Name       string `json:"name"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	IdentityID string `json:"identity-id"`
	Label      string `json:"label,omitempty"`
	// RegisteredName is the name the certificate (IdentityID) was
	// registered under on the server when last connected; "" for none.
	RegisteredName string `json:"registered-name,omitempty"`
}

// Settings is the application's settings: the GSchema keys (Base) and
// the saved servers and per-user volumes and mutes, which Store keeps in
// data files.
//
// All methods must be called from the GTK main thread (see package doc).
type Settings interface {
	Base

	// Servers returns the saved servers in their order; the slice is a
	// copy.
	Servers() []ServerEntry
	SetServers(v []ServerEntry)

	// UserVolumes returns the local volume per user (user key, see
	// UserAudioKey → 0..2, 1 = 100 %); the map is a copy.
	UserVolumes() map[string]float64
	SetUserVolumes(v map[string]float64)

	// UserLocalMutes returns the users muted for oneself (user key →
	// true); the map is a copy.
	UserLocalMutes() map[string]bool
	SetUserLocalMutes(v map[string]bool)
}

// Base is the typed accessor layer over the GSchema keys. See the
// package doc comment for the key ↔ accessor ↔ preferences widget mapping table.
//
// All methods must be called from the GTK main thread (see package doc).
// Setters that violate a schema range are refused by the GSettings backend
// (the previous value is kept); UI layers are expected to constrain values
// beforehand.
type Base interface {
	FirstRun() bool
	SetFirstRun(v bool)

	LastIdentity() string
	SetLastIdentity(v string)

	// DefaultUsername is filled in as the username of new connections ("":
	// none chosen, Murmel fills in its own name).
	DefaultUsername() string
	SetDefaultUsername(v string)

	AudioInputDevice() string
	SetAudioInputDevice(v string)

	AudioOutputDevice() string
	SetAudioOutputDevice(v string)

	VADThreshold() float64
	SetVADThreshold(v float64)

	JitterTargetFrames() int
	SetJitterTargetFrames(v int)

	// ListenerAttenuation is when voices heard only through listening to
	// a channel are played quieter: "off", "talk" (while someone in the
	// own channel talks) or "always".
	ListenerAttenuation() string
	SetListenerAttenuation(v string)

	// ListenerAttenuationPercent is by how much they are played quieter
	// (10–100).
	ListenerAttenuationPercent() int
	SetListenerAttenuationPercent(v int)

	AudioPacketFrames() int
	SetAudioPacketFrames(v int)

	// NoiseSuppression is the microphone noise suppression strength:
	// 0 off, 1 low, 2 moderate, 3 high, 4 very high.
	NoiseSuppression() int
	SetNoiseSuppression(v int)

	EchoCancellation() bool
	SetEchoCancellation(v bool)

	// TransmissionMode is "voice-activation", "push-to-talk" or
	// "continuous".
	TransmissionMode() string
	SetTransmissionMode(v string)

	// GlobalShortcuts reports that the global shortcuts were registered
	// with the desktop once.
	GlobalShortcuts() bool
	SetGlobalShortcuts(v bool)

	// Language is the interface language code ("" = the system's).
	Language() string
	SetLanguage(v string)

	// ColorScheme is "system", "light" or "dark".
	ColorScheme() string
	SetColorScheme(v string)

	// ChannelUsers is how the channel list shows who is in a channel:
	// "count", "channel" (avatars) or "subtree" (avatars, for a closed
	// channel also of its sub-channels).
	ChannelUsers() string
	SetChannelUsers(v string)

	// TreeLines is whether the channel list draws lines from each
	// channel to its sub-channels and users.
	TreeLines() bool
	SetTreeLines(v bool)

	// PasswordStorage is "auto" (the keyring) or "file" (always the
	// unencrypted file). Murmel reads it at startup; the switch in the
	// preferences sets it while Murmel runs.
	PasswordStorage() string
	SetPasswordStorage(v string)

	// AudioQuality is the outgoing Opus bitrate in kbit/s.
	AudioQuality() int
	SetAudioQuality(v int)

	// Desktop notifications per event (shown while Murmel is not in the
	// foreground; the desktop decides whether notifications show at all).
	NotifyPrivateMessages() bool
	SetNotifyPrivateMessages(v bool)

	NotifyReconnect() bool
	SetNotifyReconnect(v bool)

	NotifyChannelPresence() bool
	SetNotifyChannelPresence(v bool)

	NotifyServerPresence() bool
	SetNotifyServerPresence(v bool)

	// ChatMessages is how the chat shows messages: "bubbles" or "classic".
	ChatMessages() string
	SetChatMessages(v string)

	// BannerHeight is how much of the channel description, text or banner
	// image, the channel chat shows collapsed: "off", "small", "medium" or
	// "tall".
	BannerHeight() string
	SetBannerHeight(v string)

	// ChatSender is how the chat shows who wrote a message, in both
	// looks: "avatar" (avatar and name) or "name" (the name only).
	ChatSender() string
	SetChatSender(v string)
	// ChatImagesSave is which images from the chat are also kept as files:
	// "off", "received", "sent" or "all".
	ChatImagesSave() string
	SetChatImagesSave(v string)
	// ChatImagesFolder is the folder they are saved in ("" for none).
	ChatImagesFolder() string
	SetChatImagesFolder(path string)

	// ChatLogEvents returns the per-event overrides of the channel chat
	// log (event → shown); the map is a copy.
	ChatLogEvents() map[string]bool
	SetChatLogEvents(v map[string]bool)

	// ChatButtons returns the overrides of the buttons in the chat's
	// message field (button → shown); the map is a copy.
	ChatButtons() map[string]bool
	SetChatButtons(v map[string]bool)

	SoundsEnabled() bool
	SetSoundsEnabled(v bool)

	// SoundEvents returns the per-event sound overrides (event → choice,
	// see internal/audio/effects); the map is a copy.
	SoundEvents() map[string]string
	SetSoundEvents(v map[string]string)

	AutoReconnect() bool
	SetAutoReconnect(v bool)

	// StartPageConnections is how many saved connections the start page
	// offers (0 none, StartPageAll all).
	StartPageConnections() int
	SetStartPageConnections(v int)

	// SelfMuteState is the own mute and deafen choice (see SelfMute).
	SelfMuteState() string
	SetSelfMuteState(v string)

	WindowWidth() int
	SetWindowWidth(v int)

	WindowHeight() int
	SetWindowHeight(v int)

	WindowMaximized() bool
	SetWindowMaximized(v bool)

	// SidebarWidth is the channel list's width set by dragging its edge
	// (0: it follows the window width).
	SidebarWidth() int
	SetSidebarWidth(v int)

	// Reset restores the schema default of key. key must be a schema key
	// name (see the package doc mapping table).
	Reset(key string)

	// ConnectChanged registers f to be invoked (on the main thread) with
	// the schema key name whenever a value changes. It returns a function
	// disconnecting f, intended for widget teardown.
	ConnectChanged(f func(key string)) (disconnect func())
}

// New returns the process settings store: plain settings come from
// GSettings when SchemaID is resolvable (installed system-wide or via
// GSETTINGS_SCHEMA_DIR), otherwise from the Memory implementation, which
// keeps plain `go run`/`go test` sessions working without installing
// schemas; the Flatpak always ships the compiled schema. The saved servers
// and the per-user volumes and mutes live in data files under
// $XDG_DATA_HOME/murmel either way (see Store).
func New() *Store {
	var base Base = NewMemory()
	if gs, err := NewGSettings(); err == nil {
		base = gs
	}
	dir, err := DataDir()
	if err != nil {
		slog.Error("settings: no data directory, saved servers and volumes are not kept", "err", err)
		dir = ""
	}
	return NewStore(base, dir)
}
