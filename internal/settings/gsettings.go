package settings

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
)

// GSettings is the Base implementation backed by real GSettings (dconf
// inside the Flatpak; the GSettings "memory" backend under tests). It must
// only be used from the GTK main thread (see package doc).
type GSettings struct {
	gs *gio.Settings
}

// SchemaAvailable reports whether SchemaID can be resolved from the default
// schema source (installed schemas plus GSETTINGS_SCHEMA_DIR).
func SchemaAvailable() bool {
	src := gio.SettingsSchemaSourceGetDefault()
	return src != nil && src.Lookup(SchemaID, true) != nil
}

// NewGSettings connects to the real GSettings database for SchemaID. It
// returns an error when the schema is not resolvable; callers that can live
// without persistence should fall back to NewMemory (see New).
func NewGSettings() (*GSettings, error) {
	if !SchemaAvailable() {
		return nil, fmt.Errorf("settings: schema %s not found (install it or set GSETTINGS_SCHEMA_DIR)", SchemaID)
	}
	return &GSettings{gs: gio.NewSettings(SchemaID)}, nil
}

func (g *GSettings) FirstRun() bool           { return g.gs.Boolean("first-run") }
func (g *GSettings) SetFirstRun(v bool)       { g.gs.SetBoolean("first-run", v) }
func (g *GSettings) LastIdentity() string     { return g.gs.String("last-identity") }
func (g *GSettings) SetLastIdentity(v string) { g.gs.SetString("last-identity", v) }

func (g *GSettings) DefaultUsername() string     { return g.gs.String("default-username") }
func (g *GSettings) SetDefaultUsername(v string) { g.gs.SetString("default-username", v) }
func (g *GSettings) AudioInputDevice() string    { return g.gs.String("audio-input-device") }
func (g *GSettings) SetAudioInputDevice(v string) {
	g.gs.SetString("audio-input-device", v)
}
func (g *GSettings) AudioOutputDevice() string { return g.gs.String("audio-output-device") }
func (g *GSettings) SetAudioOutputDevice(v string) {
	g.gs.SetString("audio-output-device", v)
}
func (g *GSettings) VADThreshold() float64 { return g.gs.Double("vad-threshold") }
func (g *GSettings) SetVADThreshold(v float64) {
	g.gs.SetDouble("vad-threshold", v)
}
func (g *GSettings) JitterTargetFrames() int {
	return min(JitterTargetFramesMax, g.gs.Int("jitter-target-frames"))
}
func (g *GSettings) SetJitterTargetFrames(v int) {
	g.gs.SetInt("jitter-target-frames", v)
}
func (g *GSettings) ListenerAttenuation() string { return g.gs.String("listener-attenuation") }
func (g *GSettings) SetListenerAttenuation(v string) {
	g.gs.SetString("listener-attenuation", v)
}
func (g *GSettings) ListenerAttenuationPercent() int {
	return g.gs.Int("listener-attenuation-percent")
}
func (g *GSettings) SetListenerAttenuationPercent(v int) {
	g.gs.SetInt("listener-attenuation-percent", v)
}
func (g *GSettings) AudioPacketFrames() int { return g.gs.Int("audio-packet-frames") }
func (g *GSettings) SetAudioPacketFrames(v int) {
	g.gs.SetInt("audio-packet-frames", v)
}
func (g *GSettings) NotifyPrivateMessages() bool { return g.gs.Boolean("notify-private-messages") }
func (g *GSettings) SetNotifyPrivateMessages(v bool) {
	g.gs.SetBoolean("notify-private-messages", v)
}
func (g *GSettings) NotifyReconnect() bool { return g.gs.Boolean("notify-reconnect") }
func (g *GSettings) SetNotifyReconnect(v bool) {
	g.gs.SetBoolean("notify-reconnect", v)
}
func (g *GSettings) AutoReconnect() bool     { return g.gs.Boolean("auto-reconnect") }
func (g *GSettings) SetAutoReconnect(v bool) { g.gs.SetBoolean("auto-reconnect", v) }
func (g *GSettings) StartPageConnections() int {
	return g.gs.Int("start-page-connections")
}
func (g *GSettings) SetStartPageConnections(v int) {
	g.gs.SetInt("start-page-connections", v)
}
func (g *GSettings) WindowWidth() int      { return g.gs.Int("window-width") }
func (g *GSettings) SetWindowWidth(v int)  { g.gs.SetInt("window-width", v) }
func (g *GSettings) WindowHeight() int     { return g.gs.Int("window-height") }
func (g *GSettings) SetWindowHeight(v int) { g.gs.SetInt("window-height", v) }
func (g *GSettings) WindowMaximized() bool { return g.gs.Boolean("window-maximized") }
func (g *GSettings) SetWindowMaximized(v bool) {
	g.gs.SetBoolean("window-maximized", v)
}
func (g *GSettings) SidebarWidth() int     { return g.gs.Int("sidebar-width") }
func (g *GSettings) SetSidebarWidth(v int) { g.gs.SetInt("sidebar-width", v) }
func (g *GSettings) SelfMuteState() string { return g.gs.String("self-mute-state") }

// SetSelfMuteState logs when the value cannot be stored (key locked):
// Murmel then starts with the value that is kept there.
func (g *GSettings) SetSelfMuteState(v string) {
	if !g.gs.SetString("self-mute-state", v) {
		slog.Warn("settings: own mute state not saved (key not writable)", "state", v)
	}
}

func (g *GSettings) Reset(key string) { g.gs.Reset(key) }

func (g *GSettings) ConnectChanged(f func(key string)) func() {
	handle := g.gs.ConnectChanged(f)
	return func() { g.gs.HandlerDisconnect(handle) }
}

func (g *GSettings) NotifyChannelPresence() bool { return g.gs.Boolean("notify-channel-presence") }
func (g *GSettings) SetNotifyChannelPresence(v bool) {
	g.gs.SetBoolean("notify-channel-presence", v)
}
func (g *GSettings) NotifyServerPresence() bool { return g.gs.Boolean("notify-server-presence") }
func (g *GSettings) SetNotifyServerPresence(v bool) {
	g.gs.SetBoolean("notify-server-presence", v)
}

func (g *GSettings) SoundsEnabled() bool     { return g.gs.Boolean("sounds-enabled") }
func (g *GSettings) SetSoundsEnabled(v bool) { g.gs.SetBoolean("sounds-enabled", v) }

func (g *GSettings) SoundEvents() map[string]string {
	v := g.gs.Value("sound-events")
	out := make(map[string]string, v.NChildren())
	for i := uint(0); i < v.NChildren(); i++ {
		entry := v.ChildValue(i)
		out[entry.ChildValue(0).String()] = entry.ChildValue(1).String()
	}
	return out
}

func (g *GSettings) SetSoundEvents(v map[string]string) {
	keys := slices.Sorted(maps.Keys(v))
	entries := make([]*glib.Variant, 0, len(keys))
	for _, k := range keys {
		entries = append(entries, glib.NewVariantDictEntry(glib.NewVariantString(k), glib.NewVariantString(v[k])))
	}
	g.gs.SetValue("sound-events", glib.NewVariantArray(glib.NewVariantType("{ss}"), entries))
}

func (g *GSettings) AudioQuality() int     { return g.gs.Int("audio-quality") }
func (g *GSettings) SetAudioQuality(v int) { g.gs.SetInt("audio-quality", v) }

func (g *GSettings) NoiseSuppression() int     { return g.gs.Int("noise-suppression") }
func (g *GSettings) SetNoiseSuppression(v int) { g.gs.SetInt("noise-suppression", v) }

func (g *GSettings) EchoCancellation() bool       { return g.gs.Boolean("echo-cancellation") }
func (g *GSettings) SetEchoCancellation(v bool)   { g.gs.SetBoolean("echo-cancellation", v) }
func (g *GSettings) Language() string             { return g.gs.String("language") }
func (g *GSettings) SetLanguage(v string)         { g.gs.SetString("language", v) }
func (g *GSettings) TransmissionMode() string     { return g.gs.String("transmission-mode") }
func (g *GSettings) SetTransmissionMode(v string) { g.gs.SetString("transmission-mode", v) }
func (g *GSettings) GlobalShortcuts() bool        { return g.gs.Boolean("global-shortcuts") }
func (g *GSettings) SetGlobalShortcuts(v bool)    { g.gs.SetBoolean("global-shortcuts", v) }
func (g *GSettings) ColorScheme() string          { return g.gs.String("color-scheme") }
func (g *GSettings) SetColorScheme(v string)      { g.gs.SetString("color-scheme", v) }
func (g *GSettings) ChatMessages() string         { return g.gs.String("chat-messages") }
func (g *GSettings) SetChatMessages(v string)     { g.gs.SetString("chat-messages", v) }
func (g *GSettings) BannerHeight() string         { return g.gs.String("banner-height") }
func (g *GSettings) SetBannerHeight(v string)     { g.gs.SetString("banner-height", v) }
func (g *GSettings) ChatSender() string           { return g.gs.String("chat-sender") }
func (g *GSettings) SetChatSender(v string)       { g.gs.SetString("chat-sender", v) }
func (g *GSettings) ChatImagesSave() string       { return g.gs.String("chat-images-save") }
func (g *GSettings) SetChatImagesSave(v string)   { g.gs.SetString("chat-images-save", v) }
func (g *GSettings) ChatImagesFolder() string     { return g.gs.String("chat-images-folder") }
func (g *GSettings) SetChatImagesFolder(v string) { g.gs.SetString("chat-images-folder", v) }
func (g *GSettings) ChannelUsers() string         { return g.gs.String("channel-users") }
func (g *GSettings) SetChannelUsers(v string)     { g.gs.SetString("channel-users", v) }
func (g *GSettings) TreeLines() bool              { return g.gs.Boolean("tree-lines") }
func (g *GSettings) SetTreeLines(v bool)          { g.gs.SetBoolean("tree-lines", v) }
func (g *GSettings) PasswordStorage() string      { return g.gs.String("password-storage") }
func (g *GSettings) SetPasswordStorage(v string)  { g.gs.SetString("password-storage", v) }

func (g *GSettings) ChatLogEvents() map[string]bool     { return g.switches("chat-log") }
func (g *GSettings) SetChatLogEvents(v map[string]bool) { g.setSwitches("chat-log", v) }

func (g *GSettings) ChatButtons() map[string]bool     { return g.switches("chat-buttons") }
func (g *GSettings) SetChatButtons(v map[string]bool) { g.setSwitches("chat-buttons", v) }

// switches is the value of a key of type a{sb}.
func (g *GSettings) switches(key string) map[string]bool {
	v := g.gs.Value(key)
	out := make(map[string]bool, v.NChildren())
	for i := uint(0); i < v.NChildren(); i++ {
		entry := v.ChildValue(i)
		out[entry.ChildValue(0).String()] = entry.ChildValue(1).Boolean()
	}
	return out
}

// setSwitches stores a key of type a{sb}.
func (g *GSettings) setSwitches(key string, v map[string]bool) {
	keys := slices.Sorted(maps.Keys(v))
	entries := make([]*glib.Variant, 0, len(keys))
	for _, k := range keys {
		entries = append(entries, glib.NewVariantDictEntry(glib.NewVariantString(k), glib.NewVariantBoolean(v[k])))
	}
	g.gs.SetValue(key, glib.NewVariantArray(glib.NewVariantType("{sb}"), entries))
}
