<div align="center">

<h1><img src="assets/murmel.svg" alt="" width="40" height="40" align="top">&nbsp;Murmel</h1>

<p><strong>A <a href="https://www.mumble.info/">Mumble</a> voice chat client for GNOME</strong><br>
written in Go with GTK&nbsp;4 and Libadwaita</p>

<p>
  <a href="https://simon-tschoep.de/software/murmel/">Website</a>&nbsp;·
  <a href="#install">Install</a>&nbsp;·
  <a href="#building-from-source">Build</a>&nbsp;·
  <a href="CONTRIBUTING.md">Contribute</a>
</p>

<p>
  <a href="https://github.com/one337/murmel/actions/workflows/verify.yml"><img src="https://github.com/one337/murmel/actions/workflows/verify.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0--or--later-blue" alt="License: GPL-3.0-or-later"></a>
</p>

<img src="assets/screenshots/0.3.7/light-dark-mode.webp" width="88%" alt="Murmel connected to a server: channel tree with users and avatars, chat with an image, switching between the light and the dark style">

</div>

## Features

- **Native GNOME app** – modern GTK 4 and Libadwaita, adaptive from phone
  to desktop, light and dark style, keyboard and screen reader support,
  global shortcuts; available in English and German, with more languages
  to come
  ([contributions welcome](po/README.md))
- **Clear voice** – Opus over encrypted UDP with TCP fallback, noise
  suppression and echo cancellation, voice activation or push-to-talk
  with a live level meter, volume and mute per user
- **Chat** – channel and private messages with formatting, emoji and
  images; unread markers, notifications and configurable event sounds
- **Channels at a glance** – channel tree with avatars and speaking
  indicators, descriptions with cover images, drag and drop support
- **Connections and identities** – save servers and sort them as you like,
  passwords kept in your keyring, `mumble://` links; create, import and back up
  your certificates right in the app
- **Server administration** – edit channels with groups and permissions,
  kick, ban and manage registered users

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="assets/screenshots/0.3.7/light-mode.png" alt="Channel chat in the light style"></td>
    <td width="50%"><img src="assets/screenshots/0.3.7/dark-mode.png" alt="Channel chat in the dark style"></td>
  </tr>
  <tr>
    <td align="center"><sub>Light style</sub></td>
    <td align="center"><sub>Dark style</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="assets/screenshots/0.3.7/channel-coverimage.png" alt="A chess channel whose description starts with a wide image, shown as a banner behind the header"></td>
    <td width="50%"><img src="assets/screenshots/0.3.7/settings.png" alt="Preferences: language and appearance, channel log events, and audio input with noise suppression, echo cancellation and the voice activation threshold"></td>
  </tr>
  <tr>
    <td align="center"><sub>Channel with a cover image</sub></td>
    <td align="center"><sub>Preferences</sub></td>
  </tr>
</table>

Murmel follows the desktop's light or dark style, or keeps the one you pick
in Preferences. A channel description that starts with a wide image becomes
the channel's cover image.

## Install

**Flatpak** (any distribution, requires [Flatpak](https://flatpak.org/setup/)):

```sh
flatpak install --user https://simon-tschoep.de/software/murmel/io.github.one337.murmel.flatpakref
```

**Fedora** (RPM from [Copr](https://copr.fedorainfracloud.org/coprs/one337/murmel/)):

```sh
sudo dnf copr enable one337/murmel
sudo dnf install murmel
```

**NixOS and Nix**: Murmel is a Nix [flake](https://wiki.nixos.org/wiki/Flakes).
Install it into your user profile:

```sh
nix --extra-experimental-features 'nix-command flakes' profile add github:one337/murmel/stable
```

Update it later with:

```sh
nix --extra-experimental-features 'nix-command flakes' profile upgrade murmel
```

For the latest development state, use `github:one337/murmel/main` instead; it
may contain unreleased and less tested changes.

`--extra-experimental-features` turns flakes on for this one command. To turn
them on permanently, so that plain
`nix profile add github:one337/murmel/stable` and `nix profile upgrade murmel`
work:

- on NixOS, add `nix.settings.experimental-features = [ "nix-command" "flakes" ];`
  to your system configuration (for example `/etc/nixos/configuration.nix`)
  and run `sudo nixos-rebuild switch`;
- with Nix on another distribution, add the line
  `experimental-features = nix-command flakes` to `~/.config/nix/nix.conf`.

**Steam Deck**: in Desktop Mode, in a terminal (Konsole):

```sh
curl -fLO https://simon-tschoep.de/software/murmel/steamdeck/install-murmel-steam.sh
bash install-murmel-steam.sh
```

The script ([checksums](https://simon-tschoep.de/software/murmel/steamdeck/SHA256SUMS))
installs the Flatpak if needed and adds Murmel to Steam with fullscreen start,
artwork and a controller layout; it closes Steam while it works.
`bash install-murmel-steam.sh --uninstall` removes it from Steam again; Murmel
stays installed.

Flatpak and RPM updates arrive through the Software app, `flatpak update` or
`dnf upgrade`.

> [!NOTE]
> After the first Flatpak or Nix installation on a system, Murmel may only
> appear in the app grid after you log out and back in.

## Building from source

How to build and install Murmel from source, and how to build the RPM and
a Flatpak, is described in [docs/building.md](docs/building.md). Releases
are described in [docs/releasing.md](docs/releasing.md).

## Contributing

Bug reports, ideas, translations and code are welcome; see
[CONTRIBUTING.md](CONTRIBUTING.md).

## Translations

Murmel is available in English and German; how to add or improve a
translation is described in [po/README.md](po/README.md).

## License

Murmel, including its app icon, is licensed under GPL-3.0-or-later, see
[LICENSE](LICENSE). Murmel is not affiliated with the Mumble project.

The components built into Murmel and their licenses are listed in
[docs/third-party.md](docs/third-party.md).
