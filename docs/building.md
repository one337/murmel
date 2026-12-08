# Building Murmel from source

Murmel needs Go 1.27 or newer, GTK 4.24 and Libadwaita 1.10 or newer (as
in Fedora 45) and WebRTC audio processing 2.x. Where the distribution is
older, install the Flatpak instead, or build one with
[`tools/testbuild.sh`](#flatpak). At runtime Murmel uses PulseAudio or
PipeWire (with `pipewire-pulse`).

The versions of the GTK stack Murmel is tested with are listed in
[gtk-versions.md](gtk-versions.md).

## Dependencies

### Fedora

```sh
sudo dnf install golang gcc-c++ gettext gtk4-devel libadwaita-devel \
    gobject-introspection-devel opus-devel webrtc-audio-processing-devel \
    libsecret-devel
```

### Other distributions

Install the development files of GTK 4, Libadwaita, GObject
Introspection, Opus, libsecret and WebRTC audio processing 2.x
(`webrtc-audio-processing-2` in pkg-config), plus Go, a C++20 compiler and
gettext.

> [!NOTE]
> Debian and Ubuntu ship only WebRTC audio processing 1.x so far; build 2.x
> from [its source](https://gitlab.freedesktop.org/pulseaudio/webrtc-audio-processing)
> or use the Flatpak.

## Build and install

> [!IMPORTANT]
> With `--prefix ~/.local`, `~/.local/bin` must be in your `PATH`.

```sh
tools/install.sh --prefix ~/.local     # or: sudo tools/install.sh
```

This builds Murmel and installs it with its desktop file, icons, settings
schema, D-Bus service and translations. Run it with `--uninstall` and the
same prefix to remove it. Dependencies are vendored, so the build works
offline.

> [!NOTE]
> The first build takes several minutes because it compiles the GTK
> bindings; later builds take seconds.

## Only the binary

```sh
go build -mod=vendor -ldflags "-X github.com/one337/murmel/internal/ui.Version=$(tools/version.sh)" -o murmel ./cmd/murmel
```

> [!NOTE]
> Without the installed settings schema (or `GSETTINGS_SCHEMA_DIR` pointed at
> a directory compiled with `glib-compile-schemas data/`) Murmel falls back to
> in-memory settings.

## Versions

The About dialog shows the output of `tools/version.sh`: the tag for a
release build (`0.7.0`), the distance to it for later commits
(`0.7.0-dev+3.g59710ea`, with `.dirty` for uncommitted changes), and
`0.7.0-dev` without git.

## RPM

To build the RPM that Copr builds, on Fedora:

```sh
sudo dnf install rpm-build
make -f .copr/Makefile srpm outdir=build-srpm
sudo dnf builddep build-srpm/murmel-*.src.rpm
rpmbuild --rebuild build-srpm/murmel-*.src.rpm   # result in ~/rpmbuild/RPMS/
```

## Flatpak

This needs `flatpak-builder`, from the distribution or as
`org.flatpak.Builder` from Flathub.

> [!IMPORTANT]
> Flathub must be a remote of your user installation; a system-wide Flathub
> alone is not enough. The first command below adds it.

```sh
flatpak remote-add --user --if-not-exists flathub https://dl.flathub.org/repo/flathub.flatpakrepo
tools/testbuild.sh
```

`tools/testbuild.sh` builds the current tree and installs it for the
current user as the branch `master`, next to a release install (`stable`).
It installs the runtime and SDK extension named in the manifest when they
are missing.

> [!NOTE]
> The app launcher keeps starting the version it started before; start the
> test build with `flatpak run io.github.one337.murmel//master`.
