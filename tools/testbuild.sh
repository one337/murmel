#!/usr/bin/env bash
# testbuild.sh — build the current tree as a Flatpak and install it for
# the current user as the branch "master", next to a release install
# ("stable"). The About dialog shows the development version
# (tools/version.sh, e.g. 0.4.0-dev+1.g59710ea).
#
# Installing a branch makes it the one the app launcher starts; the branch
# that was current before is made current again afterwards.
set -euo pipefail
cd "$(dirname "$0")/.."
APP_ID=io.github.one337.murmel
user_dir=${FLATPAK_USER_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/flatpak}
previous=$(readlink "$user_dir/app/$APP_ID/current" || true)
rm -f build-version
version=$(tools/version.sh)
echo "$version" >build-version
trap 'rm -f build-version' EXIT
# flatpak-builder from the distribution, otherwise the one from Flathub.
builder=(flatpak-builder)
command -v flatpak-builder >/dev/null || builder=(flatpak run org.flatpak.Builder)
"${builder[@]}" --user --install --force-clean --default-branch=master \
	--install-deps-from=flathub build-flatpak packaging/$APP_ID.json
if [ -n "$previous" ] && [ "${previous##*/}" != master ]; then
	restore=(flatpak make-current --user --arch="${previous%/*}" $APP_ID "${previous##*/}")
	if ! "${restore[@]}"; then
		echo "testbuild: warning: could not make ${previous##*/} current again; run: ${restore[*]}" >&2
	fi
fi
current=$(readlink "$user_dir/app/$APP_ID/current" || true)
echo "testbuild: installed $APP_ID $version (branch master)"
echo "testbuild: start it with: flatpak run $APP_ID//master"
echo "testbuild: the app launcher starts: ${current:-nothing}"
