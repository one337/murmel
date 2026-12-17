# Contributing to Murmel

Bug reports, ideas, translations and code are all welcome.

- **Bugs and ideas:** open an issue; the templates ask for what helps
  (Murmel and server version, steps, log output). The version is shown in
  the About dialog.
- **Translations:** see [po/README.md](po/README.md). A `.po` file in a
  pull request is enough; no programming needed.
- **Code:** build Murmel as described in
  [docs/building.md](docs/building.md); the tools for working on it are
  under [Development](#development). Commit messages follow
  [Conventional Commits](https://www.conventionalcommits.org/)
  (`feat(chat): …`, `fix(audio): …`).

By contributing you agree that your contribution is licensed under the
GPL-3.0-or-later, like Murmel itself.

## Development

Run `tools/verify.sh` before a pull request; CI runs the same checks.

```sh
tools/verify.sh            # gofmt, vet, build, tests, race detector,
                           # govulncheck, schema and i18n checks
# tests only, away from your desktop session:
env -u WAYLAND_DISPLAY -u DISPLAY DBUS_SESSION_BUS_ADDRESS=disabled: \
  GDK_BACKEND=x11 GDK_DEBUG=no-portals xvfb-run -a go test -mod=vendor ./...
```

Test programs that link GTK stop when they could reach the desktop session
they were started from (its display, session bus or portals): they would
open their windows there. `tools/verify.sh` sets the environment above.

- `internal/protocol/gumble` is a patched fork of
  [layeh/gumble](https://github.com/layeh/gumble); every change to it gets
  an entry in [PATCHES.md](PATCHES.md).
- `tools/harness` contains a local Mumble server setup and test bots for
  end-to-end voice tests, see [its README](tools/harness/README.md).
- UI strings go through `i18n.Tr()` (package `internal/i18n`), see
  [For developers](po/README.md#for-developers) in po/README.md.
- `tools/sounds/gen.py` synthesizes the built-in event sounds.

### Signal closures and memory

A closure attached to a widget (or to one of its event controllers,
actions or descendants) must not hold that widget or one of its ancestors
strongly, not even through a struct: gotk4 keeps the closure as long as
the object lives, and the closure keeps the object alive, so neither is
ever freed. Capture an ID and look the object up when the closure runs, or
use `internal/ui/weakref`:

- `weakref.New(w)` for a single widget or other object: the closure
  calls `self.Do(func(w *gtk.Scale) { … })`, which does nothing once `w`
  is gone.
- `weakref.Owned(dialog, s)` for an owner struct that builds a dialog
  (or another widget) and holds its widgets: `s` then lives exactly as
  long as the dialog, and the closures reach it through the returned
  weak pointer and do nothing when it is nil. `s` holds the dialog
  itself only through `weakref.New`.

Owners that live as long as the main window (the channel tree, the chat
view) are exempt; they are never freed anyway. The leak tests are named
`TestGTK…` and run under `xvfb-run` in `tools/verify.sh`
(`MURMEL_GTK_TESTS=1`).

> [!NOTE]
> Without a display the leak tests are skipped, except in CI, where that is
> a failure.
