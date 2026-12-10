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

## Signed tags

Release tags are signed with their own GnuPG key, kept in the same GnuPG
home as the repository signing key (`GPG_HOME`). `tools/release.sh` checks
the key before it changes anything and stops with a message when
`TAG_KEY` is missing, cannot sign, or has no user ID with git's committer
address. After tagging it verifies the signature and stops the gpg-agent;
a passphrase is asked by gpg's pinentry.

Set up the key once:

1. Create a signing-only ed25519 key with an expiry date, whose user ID
   uses the address git commits with (for GitHub, the account's noreply
   address):
   `gpg --homedir <GPG_HOME> --quick-gen-key "Name <address>" ed25519 sign 2y`
2. Add its public key (`gpg --homedir <GPG_HOME> --armor --export <fingerprint>`)
   to the GitHub account under GPG keys, so GitHub shows the tags as verified.
3. Put the fingerprint in `tools/release.conf`: `TAG_KEY="<fingerprint>"`.

Before the key expires, extend it
(`gpg --homedir <GPG_HOME> --quick-set-expire <fingerprint> 2y`) and upload
the public key to GitHub again. Check a tag with
`GNUPGHOME=<GPG_HOME> git tag -v v<version>`. Tags up to v0.7.0 are not
signed.
