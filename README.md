<div align="center">

<h1><img src="assets/murmel.svg" alt="" width="40" height="40" align="top">&nbsp;Murmel</h1>

<p><strong>A <a href="https://www.mumble.info/">Mumble</a> voice chat client for GNOME</strong><br>
written in Go with GTK&nbsp;4 and Libadwaita</p>

<p>
  <a href="https://simon-tschoep.de/software/murmel/">Website</a>&nbsp;·
  <a href="#screenshots">Screenshots</a>&nbsp;·
  <a href="#install">Install</a>&nbsp;·
  <a href="#building-contributing-translating">Build &amp; Contribute</a>
</p>

<p>
  <a href="https://github.com/one337/murmel/actions/workflows/verify.yml"><img src="https://github.com/one337/murmel/actions/workflows/verify.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0--or--later-blue" alt="License: GPL-3.0-or-later"></a>
</p>

<img src="assets/screenshots/0.8.1/main.webp" width="88%" alt="Murmel connected to a server, switching between its looks and the light and dark style">

</div>

## Features

- **Native GNOME app**<br>
  Modern GTK 4 and Libadwaita, responsive, follows the system style,
  keyboard, handheld¹ and screen reader support, global shortcuts²,
  multilingual³
- **Voice**<br>
  Opus over encrypted UDP with TCP fallback, noise suppression and echo
  cancellation, voice activation or push-to-talk with a live level meter,
  volume and mute per user; needs PipeWire (with `pipewire-pulse`) or
  PulseAudio
- **Chat**<br>
  Channel and private messages with formatting, lists, tables, emoji and
  images; notifications and configurable sounds
- **Channels**<br>
  Channel tree with avatars and speaking indicators, search and filters;
  descriptions with cover images
- **Connections and identities**<br>
  Save servers and sort them as you like, passwords stored securely⁴,
  `mumble://` links; create, import and back up your certificates right in
  the app
- **Administration**<br>
  Edit channels with access control lists (ACLs), groups and permissions,
  kick, ban and manage registered users

## Comparison with the official Mumble client

| Feature | Murmel | Mumble client |
|---|---|---|
| Audio features<br><sub>Push-to-talk, voice activation, noise suppression, echo cancellation</sub> | ✓ | ✓ |
| Server Manager<br><sub>Saved servers, `mumble://` links, certificate management</sub> | ✓ | ✓ |
| Text chat<br><sub>Channel and private messages with formatting and images</sub> | ✓ | ✓ |
| Listening in<br><sub>Hear other channels without joining them, with a volume for each</sub> | ✓ | ✓ |
| User management<br><sub>Moving, muting, kicking, banning and registering users; ACL and group editor</sub> | ✓ | ✓ |
| Keyboard/handheld navigation and screen reader support | ✓¹ | ✓ |
| Native GNOME app (GTK 4, Libadwaita), adaptive layout | ✓ | ✗ |
| Passwords stored securely | ✓⁴ | ✗ |
| Global push-to-talk on Wayland | ✓² | (✓) |
| Positional audio | ✗ | ✓ |
| Whisper and shout | ✗⁵ | ✓ |
| Recording | ✗⁵ | ✓ |
| In-game overlay | ✗⁵ | ✓ |
| Plugin or remote-control interface | ✗⁵ | ✓ |

Murmel 0.8.3 compared with the Mumble client 1.5.939.<br>
¹ On the Steam Deck, install Murmel with the [script](#steam-deck) to get the controller layout.<br>
² Through the Global Shortcuts portal, where the desktop offers it.<br>
³ English and German, more to come ([contributions welcome](po/README.md)).<br>
⁴ In the system keyring if available, with a plain-text fallback.<br>
⁵ Planned.<br>
(✓) Only through workarounds; off by default on Wayland.

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="assets/screenshots/0.8.1/light-mode.png" alt="Channel chat with speech bubbles in the light style"></td>
    <td width="50%"><img src="assets/screenshots/0.8.1/dark-mode.png" alt="Channel chat with speech bubbles in the dark style"></td>
  </tr>
  <tr>
    <td align="center"><sub>Light style</sub></td>
    <td align="center"><sub>Dark style</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="assets/screenshots/0.8.1/private-chat.png" alt="A private conversation with the person's picture, name and channel at the top"></td>
    <td width="50%"><img src="assets/screenshots/0.8.1/start-page.png" alt="Start page with three saved connections and their Connect buttons"></td>
  </tr>
  <tr>
    <td align="center"><sub>Private conversation</sub></td>
    <td align="center"><sub>Start page</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="assets/screenshots/0.8.1/settings.png" alt="Preferences: microphone, noise suppression and the voice activation threshold with its level meter"></td>
    <td width="50%"><img src="assets/screenshots/0.8.1/narrow-both.png" alt="In a narrow window: the channel list with avatars and tree lines, and the chat"></td>
  </tr>
  <tr>
    <td align="center"><sub>Preferences</sub></td>
    <td align="center"><sub>Channel list and chat in a narrow window</sub></td>
  </tr>
</table>

## Install

Each method is described in full, with updates, on the
[website](https://simon-tschoep.de/software/murmel/#install).

### Flatpak

```sh
flatpak install --user https://simon-tschoep.de/software/murmel/io.github.one337.murmel.flatpakref
```

[Full instructions for Flatpak](https://simon-tschoep.de/software/murmel/#install-flatpak)

### Fedora

```sh
sudo dnf copr enable one337/murmel
sudo dnf install murmel
```

[Full instructions for Fedora](https://simon-tschoep.de/software/murmel/#install-fedora) ·
[Copr project](https://copr.fedorainfracloud.org/coprs/one337/murmel/)

### NixOS and Nix

```sh
nix --extra-experimental-features 'nix-command flakes' profile add github:one337/murmel/stable
```

[Full instructions for Nix](https://simon-tschoep.de/software/murmel/#install-nix)

### Steam Deck

In Desktop Mode, in a terminal:

```sh
curl -fLO https://simon-tschoep.de/software/murmel/steamdeck/install-murmel-steam.sh && bash install-murmel-steam.sh
```

[Full instructions for Steam Deck](https://simon-tschoep.de/software/murmel/#install-steamdeck)

## Building, contributing, translating

- [Building from source](docs/building.md)
- [Contributing](CONTRIBUTING.md)
- [Translating](po/README.md)
- [Releases](docs/releasing.md)

## License

Murmel, including its app icon, is licensed under GPL-3.0-or-later, see
[LICENSE](LICENSE). Murmel is not affiliated with the Mumble project.

The components built into Murmel and their licenses are listed in
[docs/third-party.md](docs/third-party.md).
