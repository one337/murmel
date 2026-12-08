# GTK stack versions

Working, verified combination for the Murmel UI (validated 2026-11-20 on
Fedora 45, as in CI).

## Go modules

| Module | Version |
|---|---|
| `github.com/diamondburned/gotk4/pkg` | `v0.4.2-0.20261031093702-169e0f82bca8` |
| `github.com/diamondburned/gotk4-adwaita/pkg` | `v0.0.0-20261031204147-41c057c79b39` |

Both are pseudo-versions from `master` (2026-10-31); `go.mod` is
authoritative.

## System libraries (cgo, via pkg-config)

| Library | Version |
|---|---|
| `gtk4` | 4.24.1 |
| `libadwaita-1` | 1.10.0 |

> [!NOTE]
> GTK 4.22.5 with Libadwaita 1.9.4 (Fedora 44, NixOS 26.05) builds, but three
> GTK tests fail there: the user menu in the channel tree and the freeing of
> the connect dialog behave differently.
