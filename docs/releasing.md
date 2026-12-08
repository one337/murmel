# Releasing Murmel

`tools/release.sh <x.y.z>` bumps the version and release notes, tags the
commit, builds a signed Flatpak repository into `web/` (with
`.flatpakrepo`, `.flatpakref`, a single-file bundle and an index page) and
uploads it to the website (`--upload` repeats only the upload). Settings
are in `tools/release.conf`. Pushing the tag then starts the Copr build and
creates the GitHub release with the same notes.

> [!IMPORTANT]
> The upload target is set in an untracked `tools/release.local.conf`, and
> the signing key is kept outside the repository.
