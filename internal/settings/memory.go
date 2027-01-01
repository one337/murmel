package settings

import (
	"maps"
	"sync"
)

// memoryDefaults mirrors the <default> of every key in
// data/io.github.one337.murmel.gschema.xml. coverage_test.go fails when
// this map drifts from the schema file.
func memoryDefaults() map[string]any {
	return map[string]any{
		"first-run":                    true,
		"last-identity":                "",
		"default-username":             "",
		"audio-input-device":           "",
		"audio-output-device":          "",
		"vad-threshold":                0.35,
		"jitter-target-frames":         1,
		"audio-packet-frames":          2,
		"listener-attenuation":         "off",
		"listener-attenuation-percent": 50,
		"audio-quality":                40,
		"noise-suppression":            2,
		"echo-cancellation":            false,
		"color-scheme":                 "system",
		"channel-users":                "subtree",
		"tree-lines":                   false,
		"password-storage":             "auto",
		"language":                     "",
		"notify-private-messages":      true,
		"notify-reconnect":             true,
		"notify-channel-presence":      false,
		"notify-server-presence":       false,
		"sounds-enabled":               true,
		"sound-events":                 map[string]string{},
		"chat-messages":                "bubbles",
		"chat-sender":                  "avatar",
		"banner-height":                "medium",
		"chat-images-save":             "off",
		"chat-images-folder":           "",
		"chat-log":                     map[string]bool{},
		"chat-buttons":                 map[string]bool{},
		"transmission-mode":            "voice-activation",
		"global-shortcuts":             false,
		"auto-reconnect":               true,
		"start-page-connections":       3,
		"window-width":                 900,
		"window-height":                700,
		"window-maximized":             false,
		"sidebar-width":                0,
		"self-mute-state":              "unmuted",
	}
}

// dataDefaults are the values Store keeps in data files; Memory keeps
// them in memory like the others.
func dataDefaults() map[string]any {
	return map[string]any{
		"servers":          []ServerEntry{},
		"user-volumes":     map[string]float64{},
		"user-local-mutes": map[string]bool{},
	}
}

// Memory is the pure-Go Settings implementation used for tests and for dev
// sessions where the schema is not installed. It is seeded with the schema
// defaults and keeps all state in-process. The mutex makes it safe for
// plain `go test` usage; the GSettings contract itself stays main-thread
// (see package doc).
type Memory struct {
	mu       sync.Mutex
	values   map[string]any
	defaults map[string]any
	handlers map[int]func(key string)
	nextID   int
}

// NewMemory returns an empty Memory store seeded with the schema defaults.
func NewMemory() *Memory {
	defaults := memoryDefaults()
	maps.Copy(defaults, dataDefaults())
	return &Memory{
		values:   map[string]any{},
		defaults: defaults,
		handlers: map[int]func(key string){},
	}
}

func (m *Memory) get(key string) any {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.values[key]; ok {
		return v
	}
	return m.defaults[key]
}

func (m *Memory) set(key string, v any) {
	m.mu.Lock()
	m.values[key] = v
	handlers := make([]func(string), 0, len(m.handlers))
	for _, h := range m.handlers {
		handlers = append(handlers, h)
	}
	m.mu.Unlock()
	for _, h := range handlers {
		h(key)
	}
}

func (m *Memory) FirstRun() bool           { return m.get("first-run").(bool) }
func (m *Memory) SetFirstRun(v bool)       { m.set("first-run", v) }
func (m *Memory) LastIdentity() string     { return m.get("last-identity").(string) }
func (m *Memory) SetLastIdentity(v string) { m.set("last-identity", v) }

func (m *Memory) DefaultUsername() string     { return m.get("default-username").(string) }
func (m *Memory) SetDefaultUsername(v string) { m.set("default-username", v) }
func (m *Memory) AudioInputDevice() string    { return m.get("audio-input-device").(string) }
func (m *Memory) SetAudioInputDevice(v string) {
	m.set("audio-input-device", v)
}
func (m *Memory) AudioOutputDevice() string { return m.get("audio-output-device").(string) }
func (m *Memory) SetAudioOutputDevice(v string) {
	m.set("audio-output-device", v)
}
func (m *Memory) VADThreshold() float64     { return m.get("vad-threshold").(float64) }
func (m *Memory) SetVADThreshold(v float64) { m.set("vad-threshold", v) }
func (m *Memory) JitterTargetFrames() int {
	return min(JitterTargetFramesMax, m.get("jitter-target-frames").(int))
}
func (m *Memory) SetJitterTargetFrames(v int) {
	m.set("jitter-target-frames", v)
}
func (m *Memory) ListenerAttenuation() string { return m.get("listener-attenuation").(string) }
func (m *Memory) SetListenerAttenuation(v string) {
	m.set("listener-attenuation", v)
}
func (m *Memory) ListenerAttenuationPercent() int {
	return m.get("listener-attenuation-percent").(int)
}
func (m *Memory) SetListenerAttenuationPercent(v int) {
	m.set("listener-attenuation-percent", v)
}
func (m *Memory) AudioPacketFrames() int { return m.get("audio-packet-frames").(int) }
func (m *Memory) SetAudioPacketFrames(v int) {
	m.set("audio-packet-frames", v)
}
func (m *Memory) NotifyPrivateMessages() bool { return m.get("notify-private-messages").(bool) }
func (m *Memory) SetNotifyPrivateMessages(v bool) {
	m.set("notify-private-messages", v)
}
func (m *Memory) NotifyReconnect() bool { return m.get("notify-reconnect").(bool) }
func (m *Memory) SetNotifyReconnect(v bool) {
	m.set("notify-reconnect", v)
}
func (m *Memory) AutoReconnect() bool     { return m.get("auto-reconnect").(bool) }
func (m *Memory) SetAutoReconnect(v bool) { m.set("auto-reconnect", v) }
func (m *Memory) StartPageConnections() int {
	return m.get("start-page-connections").(int)
}
func (m *Memory) SetStartPageConnections(v int) { m.set("start-page-connections", v) }
func (m *Memory) WindowWidth() int              { return m.get("window-width").(int) }
func (m *Memory) SetWindowWidth(v int)          { m.set("window-width", v) }
func (m *Memory) WindowHeight() int             { return m.get("window-height").(int) }
func (m *Memory) SetWindowHeight(v int)         { m.set("window-height", v) }
func (m *Memory) WindowMaximized() bool         { return m.get("window-maximized").(bool) }
func (m *Memory) SetWindowMaximized(v bool)     { m.set("window-maximized", v) }
func (m *Memory) SidebarWidth() int             { return m.get("sidebar-width").(int) }
func (m *Memory) SetSidebarWidth(v int)         { m.set("sidebar-width", v) }
func (m *Memory) SelfMuteState() string         { return m.get("self-mute-state").(string) }
func (m *Memory) SetSelfMuteState(v string)     { m.set("self-mute-state", v) }

func (m *Memory) Servers() []ServerEntry {
	v := m.get("servers")
	if v == nil {
		return nil
	}
	return append([]ServerEntry{}, v.([]ServerEntry)...)
}

func (m *Memory) SetServers(v []ServerEntry) {
	if v == nil {
		v = []ServerEntry{}
	}
	m.set("servers", append([]ServerEntry{}, v...))
}

func (m *Memory) Reset(key string) {
	m.mu.Lock()
	delete(m.values, key)
	handlers := make([]func(string), 0, len(m.handlers))
	for _, h := range m.handlers {
		handlers = append(handlers, h)
	}
	m.mu.Unlock()
	for _, h := range handlers {
		h(key)
	}
}

func (m *Memory) ConnectChanged(f func(key string)) func() {
	m.mu.Lock()
	id := m.nextID
	m.nextID++
	m.handlers[id] = f
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.handlers, id)
		m.mu.Unlock()
	}
}

func (m *Memory) NotifyChannelPresence() bool { return m.get("notify-channel-presence").(bool) }
func (m *Memory) SetNotifyChannelPresence(v bool) {
	m.set("notify-channel-presence", v)
}
func (m *Memory) NotifyServerPresence() bool { return m.get("notify-server-presence").(bool) }
func (m *Memory) SetNotifyServerPresence(v bool) {
	m.set("notify-server-presence", v)
}

func (m *Memory) SoundsEnabled() bool     { return m.get("sounds-enabled").(bool) }
func (m *Memory) SetSoundsEnabled(v bool) { m.set("sounds-enabled", v) }

func (m *Memory) SoundEvents() map[string]string {
	return maps.Clone(m.get("sound-events").(map[string]string))
}

func (m *Memory) SetSoundEvents(v map[string]string) {
	c := maps.Clone(v)
	if c == nil {
		c = map[string]string{}
	}
	m.set("sound-events", c)
}

func (m *Memory) AudioQuality() int     { return m.get("audio-quality").(int) }
func (m *Memory) SetAudioQuality(v int) { m.set("audio-quality", v) }

func (m *Memory) NoiseSuppression() int     { return m.get("noise-suppression").(int) }
func (m *Memory) SetNoiseSuppression(v int) { m.set("noise-suppression", v) }

func (m *Memory) EchoCancellation() bool       { return m.get("echo-cancellation").(bool) }
func (m *Memory) SetEchoCancellation(v bool)   { m.set("echo-cancellation", v) }
func (m *Memory) Language() string             { return m.get("language").(string) }
func (m *Memory) SetLanguage(v string)         { m.set("language", v) }
func (m *Memory) TransmissionMode() string     { return m.get("transmission-mode").(string) }
func (m *Memory) SetTransmissionMode(v string) { m.set("transmission-mode", v) }
func (m *Memory) GlobalShortcuts() bool        { return m.get("global-shortcuts").(bool) }
func (m *Memory) SetGlobalShortcuts(v bool)    { m.set("global-shortcuts", v) }
func (m *Memory) ColorScheme() string          { return m.get("color-scheme").(string) }
func (m *Memory) SetColorScheme(v string)      { m.set("color-scheme", v) }
func (m *Memory) ChatMessages() string         { return m.get("chat-messages").(string) }
func (m *Memory) SetChatMessages(v string)     { m.set("chat-messages", v) }
func (m *Memory) BannerHeight() string         { return m.get("banner-height").(string) }
func (m *Memory) SetBannerHeight(v string)     { m.set("banner-height", v) }
func (m *Memory) ChatSender() string           { return m.get("chat-sender").(string) }
func (m *Memory) SetChatSender(v string)       { m.set("chat-sender", v) }
func (m *Memory) ChatImagesSave() string       { return m.get("chat-images-save").(string) }
func (m *Memory) SetChatImagesSave(v string)   { m.set("chat-images-save", v) }
func (m *Memory) ChatImagesFolder() string     { return m.get("chat-images-folder").(string) }
func (m *Memory) SetChatImagesFolder(v string) { m.set("chat-images-folder", v) }
func (m *Memory) ChannelUsers() string         { return m.get("channel-users").(string) }
func (m *Memory) SetChannelUsers(v string)     { m.set("channel-users", v) }
func (m *Memory) TreeLines() bool              { return m.get("tree-lines").(bool) }
func (m *Memory) SetTreeLines(v bool)          { m.set("tree-lines", v) }
func (m *Memory) PasswordStorage() string      { return m.get("password-storage").(string) }
func (m *Memory) SetPasswordStorage(v string)  { m.set("password-storage", v) }

func (m *Memory) ChatLogEvents() map[string]bool {
	return maps.Clone(m.get("chat-log").(map[string]bool))
}

func (m *Memory) UserVolumes() map[string]float64 {
	return maps.Clone(m.get("user-volumes").(map[string]float64))
}

func (m *Memory) SetUserVolumes(v map[string]float64) {
	c := maps.Clone(v)
	if c == nil {
		c = map[string]float64{}
	}
	m.set("user-volumes", c)
}

func (m *Memory) UserLocalMutes() map[string]bool {
	return maps.Clone(m.get("user-local-mutes").(map[string]bool))
}

func (m *Memory) SetUserLocalMutes(v map[string]bool) {
	c := maps.Clone(v)
	if c == nil {
		c = map[string]bool{}
	}
	m.set("user-local-mutes", c)
}

func (m *Memory) SetChatLogEvents(v map[string]bool) {
	c := maps.Clone(v)
	if c == nil {
		c = map[string]bool{}
	}
	m.set("chat-log", c)
}

func (m *Memory) ChatButtons() map[string]bool {
	return maps.Clone(m.get("chat-buttons").(map[string]bool))
}

func (m *Memory) SetChatButtons(v map[string]bool) {
	c := maps.Clone(v)
	if c == nil {
		c = map[string]bool{}
	}
	m.set("chat-buttons", c)
}
