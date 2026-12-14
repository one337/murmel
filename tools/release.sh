#!/usr/bin/env bash
# release.sh — cut a Murmel release and publish it into web/.
#
# Usage:
#   tools/release.sh <version>     release x.y.z: bump, commit, signed tag, build,
#                                  publish
#   tools/release.sh --refs-only   only regenerate the web/ descriptor files
#                                  and the latest bundle (e.g. after changing
#                                  WEB_URL in tools/release.conf), then upload
#   tools/release.sh --upload      only upload web/ to the server
#   tools/release.sh --page        only rebuild the website in web/ from
#                                  tools/web/ (no signing key needed); run
#                                  --upload afterwards to publish it
#   tools/release.sh --rebuild     rebuild and publish the current, already
#                                  tagged version (e.g. after a packaging fix)
#
# A release ends by uploading web/ to the server configured in
# tools/release.conf (an SFTP location mounted via GVfs). The target is
# checked first: when it cannot be reached, the script stops before it
# commits, tags or builds anything. The screenshots are uploaded then too,
# because the build downloads them from the website; the script also stops
# when one is not served or is missing from the built software catalog.
# A release also moves the branch stable, which Nix users install from, to
# the new tag (fast-forward only). Push main first, then the tag together
# with stable (git push origin refs/tags/v<version> refs/heads/stable);
# the tag starts the Copr build and creates the GitHub release
# (.github/workflows/).
#
# web/ afterwards holds everything to upload (rsync it as a whole):
#   repo/                              signed OSTree Flatpak repository
#   murmel.flatpakrepo                 "add the repository" file
#   io.github.one337.murmel.flatpakref one-click install file
#   murmel.gpg                         public signing key
#   downloads/murmel-<version>.flatpak single-file bundles
#   index.html, style.css, script.js   website with install instructions
#   assets/murmel.svg                  logo of the website
#   .htaccess                          content types of the files above (Apache)
#   screenshots/                       screenshots (metainfo and website)
#   steamdeck/                         Steam Deck setup script, its files, SHA256SUMS
#   media/                             software center copies (thumbnails)
#
# Release notes default to the feat/fix commit subjects since the last
# tag; set RELEASE_NOTES (one item per line) to write them by hand.
#
# Requires a clean git tree for a release. The signing keys live outside
# the project (see tools/release.conf): GPG_KEY signs the Flatpak
# repository, TAG_KEY the release tag. Signing starts a gpg-agent for their
# GnuPG home; the script stops it after the tag, after the last signature
# of the repository and again when it ends, also on errors and interrupts.

set -euo pipefail
# The user's own GnuPG home as the script found it, before the cd and the
# settings below: the release key home must never be that one.
OWN_GNUPG_HOME=$(realpath -m -- "${GNUPGHOME:-${HOME:-}/.gnupg}")
cd "$(dirname "$0")/.."
source tools/release.conf
# Upload target and other local settings, kept out of git.
if [ -f tools/release.local.conf ]; then
	source tools/release.local.conf
fi

APP_ID=io.github.one337.murmel
MANIFEST=packaging/$APP_ID.json
METAINFO=packaging/$APP_ID.metainfo.xml
WEB=web
REPO=$WEB/repo
FLATHUB=https://dl.flathub.org/repo/flathub.flatpakrepo
GPG_ARGS=(--gpg-sign="$GPG_KEY" --gpg-homedir="$GPG_HOME")

die() { printf 'release: %s\n' "$*" >&2; exit 1; }

# check_tag_key makes sure the release tag can be signed before anything is
# changed: TAG_KEY names a secret signing key in GPG_HOME that is neither
# expired nor revoked, and one of its user IDs has git's committer address
# (the tagger), so GitHub can show the tag as verified. The key is never
# printed.
check_tag_key() {
	local email listing
	[ -n "${TAG_KEY:-}" ] ||
		die "TAG_KEY is not set: put the fingerprint of the tag signing key in tools/release.conf (see docs/releasing.md)"
	listing=$(gpg --homedir "$GPG_HOME" --batch --with-colons --list-secret-keys -- "$TAG_KEY" 2>/dev/null) ||
		die "TAG_KEY is not a secret key in $GPG_HOME"
	awk -F: '$1 == "sec" && $2 !~ /[erd]/ && $12 ~ /S/ { ok = 1 } END { exit !ok }' <<<"$listing" ||
		die "TAG_KEY cannot sign: it is expired, revoked or has no signing capability"
	email=$(git var GIT_COMMITTER_IDENT | sed -n 's/^.*<\([^>]*\)>.*$/\1/p')
	[ -n "$email" ] || die "git has no committer address to tag with"
	awk -F: -v want="<$email>" '$1 == "uid" && $2 !~ /[erd]/ && index($10, want) { ok = 1 } END { exit !ok }' <<<"$listing" ||
		die "TAG_KEY has no valid user ID with the committer address $email; GitHub could not verify the tag"
}

# tag_release makes the signed tag v<version> and checks its signature; if
# the check fails, the tag is removed again. The passphrase, if any, is
# asked by gpg's pinentry. The agent is stopped right after.
tag_release() {
	if [ -t 0 ]; then
		GPG_TTY=$(tty)
		export GPG_TTY
	fi
	GNUPGHOME=$GPG_HOME git -c gpg.format=openpgp -c gpg.program=gpg -c user.signingKey="$TAG_KEY" \
		tag -s -m "Murmel $1" "v$1" || die "signing the tag v$1 failed; the release commit stays, the tag was not made"
	if ! GNUPGHOME=$GPG_HOME git -c gpg.program=gpg tag -v "v$1" >/dev/null 2>&1; then
		git tag -d "v$1" >/dev/null
		die "the signature of tag v$1 could not be verified; the tag was removed"
	fi
	stop_gpg_agent
}

# stop_gpg_agent stops the gpg-agent of GPG_HOME together with its
# scdaemon, keyboxd and dirmngr, so that no agent holding the release key
# keeps running. It never acts on an unset GPG_HOME or on the user's own
# GnuPG home.
stop_gpg_agent() {
	local home=${GPG_HOME:-} sock running=
	[ -n "$home" ] && [ -d "$home" ] || return 0
	if [ "$(realpath -- "$home")" = "$OWN_GNUPG_HOME" ]; then
		printf 'release: warning: %s\n' "GPG_HOME is your own GnuPG home; its gpg-agent is left running" >&2
		return 0
	fi
	sock=$(gpgconf --homedir "$home" --list-dirs agent-socket 2>/dev/null) || sock=
	if [ -n "$sock" ] && [ -S "$sock" ]; then
		running=1
	fi
	gpgconf --homedir "$home" --kill all >/dev/null 2>&1 || true
	if [ -n "$running" ]; then
		echo "release: stopped the gpg-agent of the release GPG home"
	fi
}

# cleanup runs whenever the script exits. A second Ctrl+C must not cut it
# short, and nothing in it may change the exit status.
wrote_build_version=
cleanup() {
	local rc=$?
	trap '' INT TERM HUP
	if [ -n "$wrote_build_version" ]; then
		rm -f build-version || true
	fi
	stop_gpg_agent || true
	exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

[ "${1:-}" = --page ] || [ -d "$GPG_HOME" ] || die "signing key home $GPG_HOME missing"
WEB_URL="${WEB_URL%/}/"

# xml_escape escapes text for XML element content.
xml_escape() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

# release_notes prints <li> items: RELEASE_NOTES if set, otherwise the
# user-facing commits since the last tag.
release_notes() {
	if [ -n "${RELEASE_NOTES:-}" ]; then
		printf '%s\n' "$RELEASE_NOTES" | sed '/^[[:space:]]*$/d' | xml_escape |
			sed -e 's/^/          <li>/' -e 's/$/<\/li>/'
		return
	fi
	local range=HEAD
	if last=$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null); then
		range="$last..HEAD"
	fi
	git log --no-merges --format='%s' "$range" |
		{ grep -E '^(feat|fix|perf)(\([^)]*\))?!?: ' || (($? == 1)); } | # none is fine
		sed -E 's/^[a-z]+(\([^)]*\))?!?: //' |
		sed -E 's/^(.)/\U\1/' |
		xml_escape |
		sed -e 's/^/          <li>/' -e 's/$/<\/li>/'
}

bump_metainfo() {
	local version=$1 date notes block
	date=$(date +%F)
	notes=$(release_notes)
	[ -n "$notes" ] || notes="          <li>Maintenance release</li>"
	block=$(printf '    <release version="%s" date="%s">\n      <description translate="no">\n        <ul>\n%s\n        </ul>\n      </description>\n    </release>' "$version" "$date" "$notes")
	python3 - "$METAINFO" "$block" <<'PY'
import sys
path, block = sys.argv[1], sys.argv[2]
s = open(path, encoding="utf-8").read()
marker = "<releases>\n"
assert marker in s, "no <releases> in metainfo"
s = s.replace(marker, marker + block + "\n", 1)
open(path, "w", encoding="utf-8").write(s)
PY
}

latest_version() { cat VERSION; }

# stable points at the newest release and only ever moves forward.
check_stable() {
	git rev-parse -q --verify refs/heads/stable >/dev/null || die "no branch stable"
	git merge-base --is-ancestor stable HEAD ||
		die "stable is not an ancestor of HEAD, so it cannot move forward to this release"
}

advance_stable() {
	local old new
	old=$(git rev-parse refs/heads/stable)
	new=$(git rev-parse "v$1^{commit}")
	git merge-base --is-ancestor "$old" "$new" || die "stable cannot move forward to v$1"
	git update-ref -m "release: v$1" refs/heads/stable "$new" "$old"
}

write_descriptors() {
	local version key_b64
	version=$(latest_version)
	key_b64=$(gpg --homedir "$GPG_HOME" --export "$GPG_KEY" | base64 -w0)
	gpg --homedir "$GPG_HOME" --export --armor "$GPG_KEY" > "$WEB/murmel.gpg"

	cat > "$WEB/murmel.flatpakrepo" <<EOR
[Flatpak Repo]
Title=Murmel
Url=${WEB_URL}repo/
Homepage=${WEB_URL}
Comment=Murmel – a Mumble voice chat client for GNOME
Description=Releases of Murmel, a Mumble voice chat client for GNOME.
DefaultBranch=$BRANCH
GPGKey=$key_b64
EOR

	cat > "$WEB/$APP_ID.flatpakref" <<EOR
[Flatpak Ref]
Name=$APP_ID
Branch=$BRANCH
Title=Murmel
Url=${WEB_URL}repo/
RuntimeRepo=$FLATHUB
SuggestRemoteName=murmel
IsRuntime=false
GPGKey=$key_b64
EOR

	mkdir -p "$WEB/downloads"
	flatpak build-bundle "${GPG_ARGS[@]}" --gpg-keys=<(gpg --homedir "$GPG_HOME" --export "$GPG_KEY") \
		--runtime-repo="$FLATHUB" --repo-url="${WEB_URL}repo/" \
		"$REPO" "$WEB/downloads/murmel-$version.flatpak" "$APP_ID" "$BRANCH"
	# A copy, not a symlink: FTP uploads and some hosts drop symlinks.
	cp -f "$WEB/downloads/murmel-$version.flatpak" "$WEB/downloads/murmel-latest.flatpak"
	# The bundle was the last signature: the upload needs no agent.
	stop_gpg_agent

	write_page
	echo "release: web/ descriptors written for $version ($WEB_URL)"
}

# write_page builds the website from tools/web/ into web/ and fills its
# placeholders. The screenshots are copied as a whole (the metainfo points
# software centers at them); the page shows the newest set.
write_page() {
	local version shots
	version=$(latest_version)
	shots=$(ls assets/screenshots | sort -V | tail -n 1)
	[ -n "$shots" ] || die "no screenshots in assets/screenshots"
	mkdir -p "$WEB/assets" "$WEB/screenshots"
	sed -e "s|@URL@|$WEB_URL|g" -e "s|@VERSION@|$version|g" -e "s|@APP_ID@|$APP_ID|g" \
		-e "s|@SHOTS@|$shots|g" tools/web/index.html > "$WEB/index.html"
	! grep -q '@[A-Z_]\+@' "$WEB/index.html" || die "web/index.html has an unfilled placeholder"
	cp tools/web/style.css tools/web/script.js tools/web/.htaccess "$WEB/"
	cp assets/murmel.svg "$WEB/assets/murmel.svg"
	cp -r assets/screenshots/. "$WEB/screenshots/"
	write_steamdeck
	echo "release: web/ website written for $version (screenshots $shots)"
}

# check_steamdeck stops the script while packaging/steamdeck has changes
# that are not committed or not on origin/main: only that state is published.
# Every path that publishes calls it before it changes or builds anything.
check_steamdeck() {
	git diff --quiet HEAD -- packaging/steamdeck ||
		die "packaging/steamdeck has changes that are not committed"
	git diff --quiet origin/main HEAD -- packaging/steamdeck ||
		die "packaging/steamdeck differs from origin/main; push it first"
}

# write_steamdeck publishes the Steam Deck setup script with the files it
# downloads (it checks them against the checksums it carries) and a
# SHA256SUMS for checking the script itself. The files come from HEAD.
write_steamdeck() {
	local dir=$WEB/steamdeck
	check_steamdeck
	rm -rf "$dir"
	mkdir -p "$dir"
	git archive --format=tar HEAD:packaging/steamdeck | tar -x -C "$dir"
	sed -i "s|@URL@|$WEB_URL|g" "$dir/install-murmel-steam.sh"
	! grep -q '@[A-Z_0-9]\+@' "$dir/install-murmel-steam.sh" || die "web/steamdeck/install-murmel-steam.sh has an unfilled placeholder"
	(cd "$dir" && sha256sum -- * > SHA256SUMS)
}

# upload_dest prints where GVfs shows the upload target once mounted.
upload_dest() {
	printf '%s' "/run/user/$(id -u)/gvfs/sftp:host=$UPLOAD_HOST,port=$UPLOAD_PORT,user=$UPLOAD_USER$UPLOAD_PATH"
}

# ensure_upload_target stops the script unless the upload target is
# mounted and writable. It mounts the target only when GVfs can do so
# without asking: a password saved in the keyring is used by GVfs itself,
# and with stdin on /dev/null gio gives up instead of prompting. Nothing
# to check without UPLOAD_HOST (web/ is then uploaded by hand). The
# argument says what to run once the password is saved.
ensure_upload_target() {
	[ -n "${UPLOAD_HOST:-}" ] || return 0
	local retry=${1:-run this again} dest out="" i
	dest=$(upload_dest)
	if [ ! -d "$dest" ]; then
		out=$(timeout 60 gio mount "sftp://$UPLOAD_USER@$UPLOAD_HOST:$UPLOAD_PORT/" </dev/null 2>&1) || true
		# The mount can show up a few seconds after gio returns.
		for i in $(seq 15); do
			[ -d "$dest" ] && break
			sleep 1
		done
	fi
	[ -d "$dest" ] || die "upload target $dest not reachable${out:+ (${out//$'\n'/ })}; it is only mounted without a password prompt, so open it once in Files and save the password, then $retry"
	[ -w "$dest" ] || die "upload target $dest is not writable"
}

# upload mirrors web/ to the GVfs-mounted SFTP target, remounting it when
# the connection dropped. GVfs SFTP does not keep modification times, so
# rsync cannot detect changes by time. The repository layout makes that
# unnecessary: objects, deltas and versioned bundles are named by content
# or version and never change (size comparison suffices), while the few
# mutable files are always copied. The order keeps the published
# repository consistent: content first, then refs/summary/descriptors,
# and only then are stale files deleted.
upload() {
	if [ -z "${UPLOAD_HOST:-}" ]; then
		echo "release: no upload target configured; upload web/ to $WEB_URL by hand"
		return
	fi
	ensure_upload_target "run tools/release.sh --upload"
	local dest
	dest=$(upload_dest)

	local base=(-r --no-perms --no-times --omit-dir-times)
	local mutable=(
		--include='/repo/' --include='/repo/summary*' --include='/repo/summaries/***'
		--include='/repo/refs/***' --include='/repo/config'
		--include='/downloads/' --include='/downloads/murmel-latest.flatpak'
		--include='/*.flatpakrepo' --include='/*.flatpakref' --include='/murmel.gpg' --include='/index.html'
		--include='/style.css' --include='/script.js' --include='/.htaccess' --include='/assets/' --include='/assets/murmel.svg'
		--include='/steamdeck/***'
	)
	# 1. Immutable content, compared by size.
	rsync "${base[@]}" --size-only \
		--exclude='/repo/summary*' --exclude='/repo/summaries/' --exclude='/repo/refs/' --exclude='/repo/config' \
		--exclude='/downloads/murmel-latest.flatpak' \
		--exclude='/*.flatpakrepo' --exclude='/*.flatpakref' --exclude='/murmel.gpg' --exclude='/index.html' \
		--exclude='/style.css' --exclude='/script.js' --exclude='/.htaccess' --exclude='/assets/murmel.svg' \
		--exclude='/steamdeck/' \
		"$WEB/" "$dest/"
	# 2. Mutable files, always copied.
	rsync "${base[@]}" --ignore-times "${mutable[@]}" --exclude='*' "$WEB/" "$dest/"
	# 3. Remove what web/ no longer has (pruned objects, old deltas).
	rsync "${base[@]}" --delete --existing --ignore-existing "$WEB/" "$dest/"

	local code
	code=$(curl -s -o /dev/null -w '%{http_code}' "${WEB_URL}repo/summary" || true)
	[ "$code" = 200 ] || die "uploaded, but ${WEB_URL}repo/summary answers HTTP $code"
	echo "release: uploaded web/ to $WEB_URL"
}

# metainfo_screenshots prints the address of every screenshot in the metainfo.
metainfo_screenshots() {
	python3 - "$METAINFO" <<'PY'
import sys
import xml.etree.ElementTree as ET
for shot in ET.parse(sys.argv[1]).findall("screenshots/screenshot"):
    print((shot.findtext("image") or "").strip() or "(no address)")
PY
}

# publish_screenshots uploads assets/screenshots and makes sure that every
# screenshot of the metainfo is served with the content it has there.
# appstreamcli downloads them during the build and leaves out, without an
# error, the ones it cannot get. Without UPLOAD_HOST they are only checked.
publish_screenshots() {
	local urls url file
	urls=$(metainfo_screenshots)
	[ -n "$urls" ] || die "no screenshots in $METAINFO"
	if [ -n "${UPLOAD_HOST:-}" ]; then
		rsync -r --no-perms --no-times --omit-dir-times --size-only \
			assets/screenshots/ "$(upload_dest)/screenshots/"
	fi
	while read -r url; do
		file=assets/screenshots/${url#"${WEB_URL}screenshots/"}
		[ "$file" != "assets/screenshots/$url" ] && [ -f "$file" ] ||
			die "screenshot $url of the metainfo is not in assets/screenshots"
		curl -fsS --max-time 60 "$url" | cmp -s -- - "$file" ||
			die "screenshot $url is not served with the content of $file; upload assets/screenshots to ${WEB_URL}screenshots/ first"
	done <<<"$urls"
	echo "release: all $(wc -l <<<"$urls") screenshots are online"
}

# check_catalog stops the script unless the software catalog of the build
# has the original of every screenshot in the metainfo. The thumbnails do
# not count: their number depends on the size of the pictures.
check_catalog() {
	python3 - "$METAINFO" "build-release/files/share/app-info/xmls/$APP_ID.xml.gz" <<'PY' ||
import gzip
import sys
import xml.etree.ElementTree as ET
want = len(ET.parse(sys.argv[1]).findall("screenshots/screenshot"))
with gzip.open(sys.argv[2]) as f:
    shots = ET.parse(f).findall("component/screenshots/screenshot")
have = sum(shot.find("image[@type='source']") is not None for shot in shots)
print(f"release: the software catalog has {have} of {want} screenshots")
sys.exit(have != want)
PY
		die "the software catalog of the build is incomplete, nothing was published; run tools/release.sh --rebuild to try again"
}

# The app ID until 0.3.9. Its last build stays in the repository, marked
# end-of-life with a pointer to the new ID (no data migration): flatpak
# update and the software centers show the message. Runs once; later
# releases find the refs marked already.
OLD_APP_ID=io.github.murmel.Murmel
retire_old_app() {
	local ref msg
	msg="Murmel has a new app ID, $APP_ID. Install it from ${WEB_URL} and remove this app; saved passwords and settings have to be set up again."
	for ref in "app/$OLD_APP_ID/x86_64/$BRANCH" "runtime/$OLD_APP_ID.Debug/x86_64/$BRANCH"; do
		ostree --repo="$REPO" rev-parse "$ref" >/dev/null 2>&1 || continue
		if [ -n "$(ostree --repo="$REPO" show --print-metadata-key=ostree.endoflife "$ref" 2>/dev/null)" ]; then
			continue
		fi
		flatpak build-commit-from "${GPG_ARGS[@]}" --end-of-life="$msg" --src-ref="$ref" "$REPO" "$ref"
		echo "release: marked $ref end-of-life"
	done
	rm -f "$WEB/$OLD_APP_ID.flatpakref"
}

# build_and_publish builds the current tree into the signed repository,
# refreshes summary and deltas, writes the descriptors and uploads.
# Screenshots are mirrored to ${WEB_URL}media/: appstream compose runs
# without network inside flatpak-builder and would otherwise drop the
# metainfo's remote screenshot URLs from the repository's AppStream data.
# The build goes into the repository only after its catalog was checked.
build_and_publish() {
	mkdir -p "$WEB"
	# The Flatpak build does not see .git: tell it the release version, so
	# the About dialog shows "0.3.7" and not "0.3.7-dev".
	echo "$version" >build-version
	wrote_build_version=1
	local builder=(flatpak-builder --default-branch="$BRANCH" "${GPG_ARGS[@]}"
		--mirror-screenshots-url="${WEB_URL}media/" --compose-url-policy=full)
	"${builder[@]}" --force-clean build-release "$MANIFEST"
	check_catalog
	"${builder[@]}" --export-only --repo="$REPO" build-release "$MANIFEST"
	# The mirrored screenshots and thumbnails compose produced; the
	# AppStream data points at them with full URLs (url policy "full",
	# since the repository summary drops a relative media base URL).
	local media=build-release/files/share/app-info/media
	if [ -d "$media" ]; then
		mkdir -p "$WEB/media"
		cp -r "$media/." "$WEB/media/"
	fi
	retire_old_app
	flatpak build-update-repo "${GPG_ARGS[@]}" --title="Murmel" \
		--default-branch="$BRANCH" --generate-static-deltas --prune --prune-depth=5 "$REPO"
	write_descriptors
	upload
}

case "${1:-}" in
--rebuild)
	[ -z "$(git status --porcelain)" ] || die "git tree not clean; commit first"
	version=$(latest_version)
	git rev-parse -q --verify "refs/tags/v$version" >/dev/null || die "no tag v$version"
	# Only tooling, docs and the Steam Deck setup may have changed since the
	# release; anything that ends up in the app needs a new version.
	git diff --quiet "v$version" HEAD -- . ':!tools' ':!*.md' ':!docs' ':!packaging/steamdeck' ||
		die "app files changed since v$version; release a new version instead"
	check_steamdeck
	ensure_upload_target
	publish_screenshots
	build_and_publish
	echo "release: v$version rebuilt and published"
	exit 0
	;;
--refs-only)
	[ -d "$REPO" ] || die "no $REPO yet; run a release first"
	check_steamdeck
	ensure_upload_target
	write_descriptors
	upload
	exit 0
	;;
--upload)
	[ -d "$REPO" ] || die "no $REPO yet; run a release first"
	upload
	exit 0
	;;
--page)
	check_steamdeck
	write_page
	exit 0
	;;
esac

version=${1:-}
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: tools/release.sh <x.y.z> | --refs-only"
[ -z "$(git status --porcelain)" ] || die "git tree not clean; commit first"
git rev-parse -q --verify "refs/tags/v$version" >/dev/null && die "tag v$version exists"
check_stable
check_steamdeck
check_tag_key
ensure_upload_target
publish_screenshots

echo "$version" > VERSION
bump_metainfo "$version"
appstreamcli validate --no-net "$METAINFO" >/dev/null 2>&1 ||
	echo "release: warning: appstreamcli validate reports issues" >&2
git add VERSION "$METAINFO"
git commit -q -m "chore(release): v$version"
tag_release "$version"
advance_stable "$version"

build_and_publish
echo "release: v$version done"
