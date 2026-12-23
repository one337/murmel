# Bundled components

These components are built into Murmel. Their source code is in this
repository (`vendor/`, `third_party/` and `internal/protocol/`), and their
license texts are installed with Murmel, to `share/licenses/murmel` (in the
Flatpak `share/licenses/io.github.one337.murmel`); the list is
[tools/licenses.txt](../tools/licenses.txt).

| Component | License |
|---|---|
| [gotk4](https://github.com/diamondburned/gotk4) and [gotk4-adwaita](https://github.com/diamondburned/gotk4-adwaita) | MPL-2.0 |
| A fork of [gumble](https://github.com/layeh/gumble) in `internal/protocol`, changes in [PATCHES.md](../PATCHES.md) | MPL-2.0 |
| [Mumble](https://www.mumble.info/)'s protocol definitions (`MumbleProto`) and voice encryption (`internal/protocol/crypt`, after Mumble's `CryptStateOCB2`) | BSD-3-Clause |
| [malgo](https://github.com/gen2brain/malgo) with [miniaudio](https://miniaud.io/) | Unlicense |
| [protobuf-go](https://github.com/protocolbuffers/protobuf-go), [go-pkcs12](https://github.com/SSLMate/go-pkcs12), [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto), [golang.org/x/sync](https://pkg.go.dev/golang.org/x/sync), [golang.org/x/image](https://pkg.go.dev/golang.org/x/image), [golang.org/x/net](https://pkg.go.dev/golang.org/x/net) and [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) | BSD-3-Clause |
| [hraban/opus](https://github.com/hraban/opus) Go bindings, in `third_party/hraban-opus` | MIT |
| [oggvorbis](https://github.com/jfreymuth/oggvorbis) | MIT |
| [gotext](https://github.com/leonelquinteros/gotext) | MIT |
| The ear icons in `data/icons/symbolic`, from the [GNOME Icon Development Kit](https://gitlab.gnome.org/Teams/Design/icon-development-kit) | CC0-1.0 |
| The icons in `data/icons/adwaita`, from the [Adwaita icon theme](https://gitlab.gnome.org/GNOME/adwaita-icon-theme) by the [GNOME Project](https://www.gnome.org) | LGPL-3.0-only |
