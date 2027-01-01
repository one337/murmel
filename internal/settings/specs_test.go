package settings

// keySpec binds one schema key to its typed accessors. The specs below are
// the machine-checked counterpart of the mapping table in the package doc:
// every schema key must appear here exactly once (enforced by
// TestKeyCoverage), and the memory/gsettings tests drive every spec through
// the default → set → get → reset cycle.
type keySpec struct {
	key    string // schema key name
	gtype  string // GVariant type as written in the schema ("s", "as", ...)
	def    any    // schema default
	sample any    // in-range, non-default value for roundtrips
	get    func(s Base) any
	set    func(s Base, v any)
}

func sampleServer() ServerEntry {
	return ServerEntry{
		Name:       "Community",
		Host:       "mumble.example.org",
		Port:       64738,
		Username:   "alice",
		IdentityID: "sha256:abcd1234",
	}
}

var keySpecs = map[string]keySpec{
	"language": {
		key: "language", gtype: "s", def: "", sample: "de",
		get: func(s Base) any { return s.Language() },
		set: func(s Base, v any) { s.SetLanguage(v.(string)) },
	},
	"color-scheme": {
		key: "color-scheme", gtype: "s", def: "system", sample: "dark",
		get: func(s Base) any { return s.ColorScheme() },
		set: func(s Base, v any) { s.SetColorScheme(v.(string)) },
	},
	"channel-users": {
		key: "channel-users", gtype: "s", def: "subtree", sample: "count",
		get: func(s Base) any { return s.ChannelUsers() },
		set: func(s Base, v any) { s.SetChannelUsers(v.(string)) },
	},
	"tree-lines": {
		key: "tree-lines", gtype: "b", def: false, sample: true,
		get: func(s Base) any { return s.TreeLines() },
		set: func(s Base, v any) { s.SetTreeLines(v.(bool)) },
	},
	"chat-messages": {
		key: "chat-messages", gtype: "s", def: "bubbles", sample: "classic",
		get: func(s Base) any { return s.ChatMessages() },
		set: func(s Base, v any) { s.SetChatMessages(v.(string)) },
	},
	"banner-height": {
		key: "banner-height", gtype: "s", def: "medium", sample: "tall",
		get: func(s Base) any { return s.BannerHeight() },
		set: func(s Base, v any) { s.SetBannerHeight(v.(string)) },
	},
	"chat-sender": {
		key: "chat-sender", gtype: "s", def: "avatar", sample: "name",
		get: func(s Base) any { return s.ChatSender() },
		set: func(s Base, v any) { s.SetChatSender(v.(string)) },
	},
	"chat-images-save": {
		key: "chat-images-save", gtype: "s", def: "off", sample: "received",
		get: func(s Base) any { return s.ChatImagesSave() },
		set: func(s Base, v any) { s.SetChatImagesSave(v.(string)) },
	},
	"chat-images-folder": {
		key: "chat-images-folder", gtype: "s", def: "", sample: "/home/alice/Pictures/Murmel",
		get: func(s Base) any { return s.ChatImagesFolder() },
		set: func(s Base, v any) { s.SetChatImagesFolder(v.(string)) },
	},
	"password-storage": {
		key: "password-storage", gtype: "s", def: "auto", sample: "file",
		get: func(s Base) any { return s.PasswordStorage() },
		set: func(s Base, v any) { s.SetPasswordStorage(v.(string)) },
	},
	"first-run": {
		key: "first-run", gtype: "b", def: true, sample: false,
		get: func(s Base) any { return s.FirstRun() },
		set: func(s Base, v any) { s.SetFirstRun(v.(bool)) },
	},
	"last-identity": {
		key: "last-identity", gtype: "s", def: "", sample: "sha256:abcd1234",
		get: func(s Base) any { return s.LastIdentity() },
		set: func(s Base, v any) { s.SetLastIdentity(v.(string)) },
	},
	"default-username": {
		key: "default-username", gtype: "s", def: "", sample: "Jörg",
		get: func(s Base) any { return s.DefaultUsername() },
		set: func(s Base, v any) { s.SetDefaultUsername(v.(string)) },
	},
	"audio-input-device": {
		key: "audio-input-device", gtype: "s", def: "", sample: "alsa_input.usb-Yeti",
		get: func(s Base) any { return s.AudioInputDevice() },
		set: func(s Base, v any) { s.SetAudioInputDevice(v.(string)) },
	},
	"audio-output-device": {
		key: "audio-output-device", gtype: "s", def: "", sample: "alsa_output.pci-0000_00_1f.3",
		get: func(s Base) any { return s.AudioOutputDevice() },
		set: func(s Base, v any) { s.SetAudioOutputDevice(v.(string)) },
	},
	"vad-threshold": {
		key: "vad-threshold", gtype: "d", def: 0.35, sample: 0.7,
		get: func(s Base) any { return s.VADThreshold() },
		set: func(s Base, v any) { s.SetVADThreshold(v.(float64)) },
	},
	"jitter-target-frames": {
		key: "jitter-target-frames", gtype: "i", def: 1, sample: 4,
		get: func(s Base) any { return s.JitterTargetFrames() },
		set: func(s Base, v any) { s.SetJitterTargetFrames(v.(int)) },
	},
	"listener-attenuation": {
		key: "listener-attenuation", gtype: "s", def: "off", sample: "talk",
		get: func(s Base) any { return s.ListenerAttenuation() },
		set: func(s Base, v any) { s.SetListenerAttenuation(v.(string)) },
	},
	"listener-attenuation-percent": {
		key: "listener-attenuation-percent", gtype: "i", def: 50, sample: 30,
		get: func(s Base) any { return s.ListenerAttenuationPercent() },
		set: func(s Base, v any) { s.SetListenerAttenuationPercent(v.(int)) },
	},
	"audio-packet-frames": {
		key: "audio-packet-frames", gtype: "i", def: 2, sample: 4,
		get: func(s Base) any { return s.AudioPacketFrames() },
		set: func(s Base, v any) { s.SetAudioPacketFrames(v.(int)) },
	},
	"noise-suppression": {
		key: "noise-suppression", gtype: "i", def: 2, sample: 4,
		get: func(s Base) any { return s.NoiseSuppression() },
		set: func(s Base, v any) { s.SetNoiseSuppression(v.(int)) },
	},
	"echo-cancellation": {
		key: "echo-cancellation", gtype: "b", def: false, sample: true,
		get: func(s Base) any { return s.EchoCancellation() },
		set: func(s Base, v any) { s.SetEchoCancellation(v.(bool)) },
	},
	"audio-quality": {
		key: "audio-quality", gtype: "i", def: 40, sample: 96,
		get: func(s Base) any { return s.AudioQuality() },
		set: func(s Base, v any) { s.SetAudioQuality(v.(int)) },
	},
	"notify-private-messages": {
		key: "notify-private-messages", gtype: "b", def: true, sample: false,
		get: func(s Base) any { return s.NotifyPrivateMessages() },
		set: func(s Base, v any) { s.SetNotifyPrivateMessages(v.(bool)) },
	},
	"notify-reconnect": {
		key: "notify-reconnect", gtype: "b", def: true, sample: false,
		get: func(s Base) any { return s.NotifyReconnect() },
		set: func(s Base, v any) { s.SetNotifyReconnect(v.(bool)) },
	},
	"notify-channel-presence": {
		key: "notify-channel-presence", gtype: "b", def: false, sample: true,
		get: func(s Base) any { return s.NotifyChannelPresence() },
		set: func(s Base, v any) { s.SetNotifyChannelPresence(v.(bool)) },
	},
	"notify-server-presence": {
		key: "notify-server-presence", gtype: "b", def: false, sample: true,
		get: func(s Base) any { return s.NotifyServerPresence() },
		set: func(s Base, v any) { s.SetNotifyServerPresence(v.(bool)) },
	},
	"chat-log": {
		key: "chat-log", gtype: "a{sb}", def: map[string]bool{},
		sample: map[string]bool{"channel-join": false, "server-connect": true},
		get:    func(s Base) any { return s.ChatLogEvents() },
		set:    func(s Base, v any) { s.SetChatLogEvents(v.(map[string]bool)) },
	},
	"chat-buttons": {
		key: "chat-buttons", gtype: "a{sb}", def: map[string]bool{},
		sample: map[string]bool{"bold": false, "table": true},
		get:    func(s Base) any { return s.ChatButtons() },
		set:    func(s Base, v any) { s.SetChatButtons(v.(map[string]bool)) },
	},
	"sounds-enabled": {
		key: "sounds-enabled", gtype: "b", def: true, sample: false,
		get: func(s Base) any { return s.SoundsEnabled() },
		set: func(s Base, v any) { s.SetSoundsEnabled(v.(bool)) },
	},
	"sound-events": {
		key: "sound-events", gtype: "a{ss}", def: map[string]string{},
		sample: map[string]string{"user-joined-channel": "off", "private-message": "file:/tmp/ping.ogg"},
		get:    func(s Base) any { return s.SoundEvents() },
		set:    func(s Base, v any) { s.SetSoundEvents(v.(map[string]string)) },
	},
	"transmission-mode": {
		key: "transmission-mode", gtype: "s", def: "voice-activation", sample: "push-to-talk",
		get: func(s Base) any { return s.TransmissionMode() },
		set: func(s Base, v any) { s.SetTransmissionMode(v.(string)) },
	},
	"global-shortcuts": {
		key: "global-shortcuts", gtype: "b", def: false, sample: true,
		get: func(s Base) any { return s.GlobalShortcuts() },
		set: func(s Base, v any) { s.SetGlobalShortcuts(v.(bool)) },
	},
	"auto-reconnect": {
		key: "auto-reconnect", gtype: "b", def: true, sample: false,
		get: func(s Base) any { return s.AutoReconnect() },
		set: func(s Base, v any) { s.SetAutoReconnect(v.(bool)) },
	},
	"start-page-connections": {
		key: "start-page-connections", gtype: "i", def: 3, sample: StartPageAll,
		get: func(s Base) any { return s.StartPageConnections() },
		set: func(s Base, v any) { s.SetStartPageConnections(v.(int)) },
	},
	"window-width": {
		key: "window-width", gtype: "i", def: 900, sample: 1280,
		get: func(s Base) any { return s.WindowWidth() },
		set: func(s Base, v any) { s.SetWindowWidth(v.(int)) },
	},
	"window-height": {
		key: "window-height", gtype: "i", def: 700, sample: 1024,
		get: func(s Base) any { return s.WindowHeight() },
		set: func(s Base, v any) { s.SetWindowHeight(v.(int)) },
	},
	"self-mute-state": {
		key: "self-mute-state", gtype: "s", def: "unmuted", sample: "deafened",
		get: func(s Base) any { return s.SelfMuteState() },
		set: func(s Base, v any) { s.SetSelfMuteState(v.(string)) },
	},
	"window-maximized": {
		key: "window-maximized", gtype: "b", def: false, sample: true,
		get: func(s Base) any { return s.WindowMaximized() },
		set: func(s Base, v any) { s.SetWindowMaximized(v.(bool)) },
	},
	"sidebar-width": {
		key: "sidebar-width", gtype: "i", def: 0, sample: 320,
		get: func(s Base) any { return s.SidebarWidth() },
		set: func(s Base, v any) { s.SetSidebarWidth(v.(int)) },
	},
}
