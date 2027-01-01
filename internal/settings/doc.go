// Package settings manages application settings persistence via
// GSettings/GSchema.
//
// This package is the typed accessor layer over the application's GSchema
// keys (data/io.github.one337.murmel.gschema.xml). It is the only
// package outside internal/ui allowed to import gio/gtk - this exemption is by design
// and documented in internal/layer_test.go, whose scope covers only
// internal/protocol and internal/audio.
//
// # Implementations
//
// [Settings] is implemented by [Store] and [Memory]; the schema keys
// alone ([Base]) also by [GSettings]:
//
//   - [GSettings]: the real implementation backed by GSettings (dconf inside
//     the Flatpak, the GSettings "memory" backend in tests). Created via
//     [NewGSettings]; fails if the schema cannot be resolved.
//   - [Memory]: a pure-Go implementation seeded with the schema defaults.
//     It enables unit tests (and bare `go run` sessions) without installing
//     schemas anywhere.
//
// [New] picks GSettings when the schema is resolvable and silently falls
// back to [Memory] otherwise (development convenience; the Flatpak always
// ships the compiled schema), and wraps either in a [Store].
//
// # Data files
//
// The saved servers and the per-user volumes and mutes grow with use, so
// they are not kept in GSettings (dconf) but by [Store] in JSON files in
// the data directory ($XDG_DATA_HOME/murmel): servers.json and
// local-audio.json, each with a "version" field.
//
// # Threading
//
// The settings module runs on the GTK main thread. The GSettings
// implementation must only be used from the main loop thread (GSettings is
// not documented thread-safe for concurrent mutation, and changed-signal
// handlers fire on the thread-default main context). The Memory
// implementation additionally guards its map with a mutex so plain `go
// test` can use it freely, but callers should still treat Settings as
// main-thread-owned.
//
// # Key ↔ accessor ↔ preference widget mapping
//
// This table is the single source of truth that the preferences window (
// dialog) maps against; coverage_test.go enforces that it stays in sync
// with the schema XML:
//
//	Schema key           Typed accessors                            Preferences widget
//	first-run            FirstRun / SetFirstRun                     (none: first-run flow)
//	last-identity        LastIdentity / SetLastIdentity             identity picker
//	default-username     DefaultUsername / SetDefaultUsername       default username entry
//	audio-input-device   AudioInputDevice / SetAudioInputDevice     input device combo
//	audio-output-device  AudioOutputDevice / SetAudioOutputDevice   output device combo
//	vad-threshold        VADThreshold / SetVADThreshold             sensitivity scale
//	jitter-target-frames JitterTargetFrames / SetJitterTargetFrames jitter buffer spin (10–50 ms)
//	listener-attenuation ListenerAttenuation / SetListenerAttenuation quieter listened channels combo (off, talk, always)
//	listener-attenuation-percent ListenerAttenuationPercent / SetListenerAttenuationPercent how much quieter spin (10–100 %)
//	audio-packet-frames  AudioPacketFrames / SetAudioPacketFrames   audio per packet combo (10–60 ms)
//	audio-quality        AudioQuality / SetAudioQuality             quality spin (32–192 kbit/s)
//	noise-suppression    NoiseSuppression / SetNoiseSuppression     noise suppression combo (0–4)
//	echo-cancellation    EchoCancellation / SetEchoCancellation     echo cancellation switch
//	transmission-mode    TransmissionMode / SetTransmissionMode     transmission combo
//	global-shortcuts     GlobalShortcuts / SetGlobalShortcuts       (none: set when shortcuts are set up)
//	color-scheme         ColorScheme / SetColorScheme               system, light or dark style
//	channel-users        ChannelUsers / SetChannelUsers             users beside channel names combo
//	tree-lines           TreeLines / SetTreeLines                   tree lines switch
//	language             Language / SetLanguage                     interface language ("" = system)
//	password-storage     PasswordStorage / SetPasswordStorage       (none: read at startup; auto or file)
//	notify-private-messages NotifyPrivateMessages / SetNotifyPrivateMessages private messages switch
//	notify-reconnect     NotifyReconnect / SetNotifyReconnect       reconnected switch
//	notify-channel-presence NotifyChannelPresence / SetNotifyChannelPresence channel join/leave switch
//	notify-server-presence  NotifyServerPresence / SetNotifyServerPresence   server join/leave switch
//	chat-messages        ChatMessages / SetChatMessages             chat messages combo (bubbles or classic)
//	chat-sender          ChatSender / SetChatSender                 chat sender combo (avatar and name, or name only)
//	banner-height        BannerHeight / SetBannerHeight             channel description height combo (off, small, medium, tall)
//	chat-images-save     ChatImagesSave / SetChatImagesSave         save images combo (off, received, sent or all)
//	chat-images-folder   ChatImagesFolder / SetChatImagesFolder     folder row below it
//	chat-log             ChatLogEvents / SetChatLogEvents           chat log switches
//	chat-buttons         ChatButtons / SetChatButtons               message field button switches
//	sounds-enabled       SoundsEnabled / SetSoundsEnabled           sounds expander switch
//	sound-events         SoundEvents / SetSoundEvents               per-event sound combos
//	auto-reconnect       AutoReconnect / SetAutoReconnect           reconnect switch
//	start-page-connections StartPageConnections / Set…            "Quick connections" (General → Connection)
//	window-width         WindowWidth / SetWindowWidth              (none: saved on close)
//	window-height        WindowHeight / SetWindowHeight            (none: saved on close)
//	window-maximized     WindowMaximized / SetWindowMaximized      (none: saved on close)
//	self-mute-state      SelfMuteState / SetSelfMuteState          (none: the mute and deafen buttons)
//	sidebar-width        SidebarWidth / SetSidebarWidth            (none: dragging the sidebar's edge)
package settings
