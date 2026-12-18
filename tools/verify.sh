#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

# Every step that starts GTK draws with its CPU renderer, locally and in
# CI alike, so the tests do not depend on the machine's graphics card and
# drivers.
export GSK_RENDERER=cairo

# No step reaches the desktop session it was started from: no windows on
# its display, no messages on its session bus, no portals. The test
# programs that link GTK refuse to run otherwise (internal/testguard).
unset WAYLAND_DISPLAY DISPLAY
export DBUS_SESSION_BUS_ADDRESS=disabled: GDK_BACKEND=x11 GDK_DEBUG=no-portals

failures=0
skipped=0

step() {
  printf '==> %s\n' "$1"
}

pass() {
  printf 'PASS: %s\n\n' "$1"
}

fail() {
  printf 'FAIL: %s\n\n' "$1"
  failures=$((failures + 1))
}

skip() {
  printf 'SKIP: %s\n\n' "$1"
  skipped=$((skipped + 1))
}

# The repository's own packages: not vendor/, not the untracked target/
# scratch programs that may exist in a working copy.
mapfile -t PKGS < <(go list ./... | grep -v '/target/')
mapfile -t BUILD_PKGS < <(go list -f '{{if .GoFiles}}{{.ImportPath}}{{end}}' ./... | grep -v '/target/')
# Go files in git and new ones not added yet; .gitignore (target/, ...)
# keeps scratch programs out.
mapfile -t GOFILES < <(git ls-files --cached --others --exclude-standard '*.go' ':!:vendor/**')
# Packages without GTK widgets: fast enough for the race detector (the UI
# packages compile gotk4 with -race, which takes many minutes).
mapfile -t RACE_PKGS < <(printf '%s\n' "${PKGS[@]}" | grep -v '/internal/ui')

step "gofmt (tracked and new files)"
if gofmt_output="$(gofmt -l "${GOFILES[@]}" 2>&1)" && [ -z "$gofmt_output" ]; then
  pass "gofmt (no unformatted files)"
else
  printf '%s\n' "$gofmt_output"
  fail "gofmt (files above need formatting)"
fi

# Only the commits that are not pushed yet: a pushed one keeps its subject.
# Without origin/main (the CI checks out a single commit of a pull request)
# there is nothing to compare with.
SUBJECT_MAX=72
# Numbers like (B12) or (E3, F4a) refer to lists nobody else can read.
SUBJECT_NUMBER='\([A-FP][0-9]{1,3}[a-z]?([,/ ]+[A-FP][0-9]{1,3}[a-z]?)*\)'
step "commits: subjects since origin/main have at most $SUBJECT_MAX characters and no item numbers"
if ! git rev-parse --verify --quiet refs/remotes/origin/main >/dev/null; then
  skip "commit subjects (no origin/main)"
elif ! subjects=$(git log --no-merges --format='%h %s' refs/remotes/origin/main..HEAD); then
  fail "commit subjects (git log failed)"
else
  bad_subjects=()
  while read -r hash subject; do
    # Characters, not bytes, whatever the locale.
    n=$(LC_ALL=C.UTF-8 bash -c 'printf %s "${#1}"' _ "$subject")
    [ "$n" -le "$SUBJECT_MAX" ] || bad_subjects+=("$hash has $n characters: $subject")
    [[ ! $subject =~ $SUBJECT_NUMBER ]] || bad_subjects+=("$hash has the item number ${BASH_REMATCH[0]}: $subject")
  done <<<"$subjects"
  if [ ${#bad_subjects[@]} -eq 0 ]; then
    pass "commit subjects"
  else
    printf '  %s\n' "${bad_subjects[@]}"
    fail "commit subjects (reword them before the push)"
  fi
fi

step "go vet"
if go vet "${PKGS[@]}" 2>&1; then
  pass "go vet"
else
  fail "go vet"
fi

# Linters and their exceptions: .golangci.yml. Only the pinned version
# runs, as other versions report differently; the CI runs it in a step of
# its own (.github/workflows/verify.yml).
GOLANGCI_LINT_VERSION=2.15.0
step "golangci-lint $GOLANGCI_LINT_VERSION"
lint_found=$(golangci-lint version --short 2>/dev/null || true)
if [ -n "${CI:-}" ]; then
  skip "golangci-lint (runs in its own step of the CI workflow)"
elif [ "$lint_found" != "$GOLANGCI_LINT_VERSION" ]; then
  printf 'golangci-lint %s is needed, found: %s\n' "$GOLANGCI_LINT_VERSION" "${lint_found:-not installed}"
  printf 'Install the release binary: https://github.com/golangci/golangci-lint/releases/tag/v%s\n' "$GOLANGCI_LINT_VERSION"
  skip "golangci-lint (version $GOLANGCI_LINT_VERSION not installed)"
else
  # golangci-lint takes directories, not import paths.
  mapfile -t LINT_DIRS < <(go list -f '{{.Dir}}' ./... | grep -v '/target/' | sed "s|^$PWD|.|")
  if golangci-lint run "${LINT_DIRS[@]}" 2>&1; then
    pass "golangci-lint"
  else
    fail "golangci-lint (fix the findings or add a reasoned exception)"
  fi
fi

step "go build"
if go build "${BUILD_PKGS[@]}" 2>&1; then
  pass "go build"
else
  fail "go build"
fi

# internal/audio/audiotest replaces functions of the C library (open,
# connect, …) to keep tests away from the sound system. Only test programs
# may carry that: the built program itself is searched for the functions
# and for the guard's message.
step "the app replaces no C library functions (sound guard of the tests)"
app_problems=()
APPDIR=$(mktemp -d /tmp/murmel-app-XXXXXX)
guard=internal/audio/audiotest/guard.c
mapfile -t guarded < <(sed -n '/guarded\[\] = {/,/};/p' "$guard" | grep -o '"[a-z0-9_]*"' | tr -d '"')
[ ${#guarded[@]} -gt 0 ] || app_problems+=("no guarded functions found in $guard")
if ! go build -o "$APPDIR/murmel" ./cmd/murmel 2>&1; then
  app_problems+=("cmd/murmel does not build")
elif ! defined=$(nm -D --defined-only "$APPDIR/murmel") || [ -z "$defined" ]; then
  app_problems+=("nm cannot read the functions of the built program")
else
  for f in "${guarded[@]}"; do
    ! grep -qE " $f(@|$)" <<<"$defined" || app_problems+=("the program replaces $f()")
  done
  ! grep -qF 'audiotest: this test program' "$APPDIR/murmel" || app_problems+=("the program contains the sound guard")
fi
rm -rf -- "${APPDIR:?}"
if [ ${#app_problems[@]} -eq 0 ]; then
  pass "no C library functions replaced (${#guarded[@]} checked)"
else
  printf '  %s\n' "${app_problems[@]}"
  fail "C library functions replaced in the app"
fi

# Every module linked into the binary needs its license shipped (see
# tools/licenses.txt), and every listed license file must exist.
step "licenses: tools/licenses.txt covers the linked modules"
lic_problems=()
while read -r mod; do
  awk -v m="$mod" '!/^#/ && $2 == m { found = 1 } END { exit !found }' tools/licenses.txt ||
    lic_problems+=("module $mod has no line in tools/licenses.txt")
done < <(go list -deps -f '{{with .Module}}{{.Path}}{{end}}' ./cmd/murmel | sort -u | grep -vx 'github.com/one337/murmel')
while read -r f; do
  [ -f "$f" ] || lic_problems+=("missing license file $f")
done < <(awk '!/^#/ && NF >= 3 { for (i = 3; i <= NF; i++) print $i }' tools/licenses.txt)
if [ ${#lic_problems[@]} -eq 0 ]; then
  pass "licenses"
else
  printf '  %s\n' "${lic_problems[@]}"
  fail "licenses"
fi

# The Steam Deck setup script checks every file it downloads against the
# checksums it carries: they must match the files next to it, and every
# file there must be one it downloads.
step "steamdeck: the setup script's checksums match its files"
deck_problems=()
deck_script=packaging/steamdeck/install-murmel-steam.sh
bash -n "$deck_script" 2>&1 || deck_problems+=("$deck_script: syntax error")
declare -A deck_sums=()
while read -r name sum; do
  deck_sums[$name]=$sum
done < <(sed -n 's/^\t\[\([^]]*\)\]=\([0-9a-f]\{64\}\)$/\1 \2/p' "$deck_script")
[ ${#deck_sums[@]} -gt 0 ] || deck_problems+=("$deck_script: no checksums found")
for name in "${!deck_sums[@]}"; do
  if [ ! -f "packaging/steamdeck/$name" ]; then
    deck_problems+=("$name: listed in the script, missing in packaging/steamdeck")
  elif [ "$(sha256sum < "packaging/steamdeck/$name" | cut -d' ' -f1)" != "${deck_sums[$name]}" ]; then
    deck_problems+=("$name: checksum in the script does not match the file")
  fi
done
for f in packaging/steamdeck/*; do
  name=${f##*/}
  [ "$f" = "$deck_script" ] || [ -n "${deck_sums[$name]:-}" ] ||
    deck_problems+=("$name: in packaging/steamdeck, but the script does not download it")
done
if [ ${#deck_problems[@]} -eq 0 ]; then
  pass "steamdeck (${#deck_sums[@]} checksums)"
else
  printf '  %s\n' "${deck_problems[@]}"
  fail "steamdeck"
fi

# The README and the other documents link to sections of the website by
# their anchors. The website's address comes from tools/release.conf, the
# page from tools/web/index.html: the README must link to that address, and
# every linked anchor must be an id on the page.
step "website: the sections the documents link to exist"
web_problems=()
web_links=0
web_url=$(. tools/release.conf && printf '%s' "${WEB_URL:-}")
web_url=${web_url%/}
if [ -z "$web_url" ]; then
  web_problems+=("tools/release.conf: no WEB_URL")
else
  grep -qF -- "$web_url/" README.md ||
    web_problems+=("README.md: no link to the website $web_url/ (tools/release.conf)")
  web_re="$(printf '%s' "$web_url" | sed 's/[][\.*^$/]/\\&/g')/?#[A-Za-z0-9_-]+"
  while IFS= read -r f; do
    while IFS= read -r a; do
      web_links=$((web_links + 1))
      grep -q "id=\"$a\"" tools/web/index.html ||
        web_problems+=("$f: links to $web_url/#$a, but tools/web/index.html has no id=\"$a\"")
    done < <(grep -oE -- "$web_re" "$f" | sed 's/.*#//')
  done < <(git ls-files --cached --others --exclude-standard '*.md' ':!:vendor/**' ':!:third_party/**')
fi
if [ ${#web_problems[@]} -eq 0 ]; then
  pass "website ($web_links links to sections)"
else
  printf '  %s\n' "${web_problems[@]}"
  fail "website"
fi

# internal/audio/audiotest replaces the C library's open and connect
# functions for the whole program it is linked into, and
# internal/testguard stops a program on a desktop session: only test
# programs may link them, never a shipped one.
step "programs: no test-only package linked"
testonly_problems=()
for prog in ./cmd/murmel ./cmd/murmel-cli; do
  if ! deps=$(go list -deps -f '{{.ImportPath}}' "$prog" 2>&1); then
    testonly_problems+=("$prog: $deps")
    continue
  fi
  while read -r p; do
    testonly_problems+=("$prog links $p")
  done < <(printf '%s\n' "$deps" | grep -x -e 'github.com/one337/murmel/internal/audio/audiotest' -e 'github.com/one337/murmel/internal/testguard' || true)
done
if [ ${#testonly_problems[@]} -eq 0 ]; then
  pass "programs: no test-only package linked"
else
  printf '  %s\n' "${testonly_problems[@]}"
  fail "programs: no test-only package linked"
fi

# The linker ignores -X for a variable that does not exist, so a stale
# path only shows up as a wrong version in the About dialog. Every build
# description must name a variable of this module, and in a binary built
# with those flags (as tools/install.sh does, without -trimpath to reuse
# the build cache) the variable must hold the value passed in. The value
# is read from the string the linker stores for -X (<variable>.str): the
# flags themselves are also recorded in the binary's build information.
step "version: the -X flags of every build reach the binary"
x_problems=()
x_targets=()
x_module=$(go list -m)
for f in tools/install.sh packaging/nix/package.nix packaging/rpm/murmel.spec.in docs/building.md; do
  mapfile -t x_found < <(grep -o -- '-X [^ =]*=' "$f" | sed 's/^-X //; s/=$//')
  [ ${#x_found[@]} -gt 0 ] || x_problems+=("$f: no -X flag")
  for t in "${x_found[@]}"; do
    x_targets+=("$f $t")
  done
done
x_marker="verify-version-$$"
x_ldflags=""
for ft in "${x_targets[@]}"; do
  f=${ft%% *} t=${ft#* }
  if [ "$(go list -f '{{with .Module}}{{.Path}}{{end}}' "${t%.*}" 2>/dev/null)" != "$x_module" ]; then
    x_problems+=("$f: -X $t: ${t%.*} is no package of $x_module")
  fi
  x_ldflags+=" -X $t=$x_marker"
done
x_dir=$(mktemp -d)
if go build -mod=vendor -ldflags "$x_ldflags" -o "$x_dir/murmel" ./cmd/murmel 2>&1; then
  x_syms=$(go tool nm "$x_dir/murmel")
  for ft in "${x_targets[@]}"; do
    f=${ft%% *} t=${ft#* }
    x_addr=$(awk -v s="$t.str" '$NF == s { print $1 }' <<<"$x_syms")
    if [ -z "$x_addr" ]; then
      x_problems+=("$f: -X $t: the linker set no such variable")
      continue
    fi
    x_hex=$(LC_ALL=C objdump -s --start-address="0x$x_addr" \
      --stop-address=$((0x$x_addr + ${#x_marker})) "$x_dir/murmel" |
      awk '/^ [0-9a-f]+ / { print substr($0, length($1) + 3, 35) }' | tr -d ' \n')
    x_value=$(printf '%b' "$(sed 's/../\\x&/g' <<<"$x_hex")")
    [ "$x_value" = "$x_marker" ] ||
      x_problems+=("$f: -X $t: the binary holds \"$x_value\", not \"$x_marker\"")
  done
else
  x_problems+=("go build with the -X flags failed")
fi
rm -rf "$x_dir"
if [ ${#x_problems[@]} -eq 0 ]; then
  pass "version (${#x_targets[@]} -X flags checked)"
else
  printf '  %s\n' "${x_problems[@]}"
  fail "version"
fi

step "go test"
# The GTK tests (TestGTK…) need a display; they run in their own step below.
if go test -skip '^TestGTK' "${PKGS[@]}" 2>&1; then
  pass "go test"
else
  fail "go test"
fi

step "go test -race (packages without GTK widgets)"
if go test -race "${RACE_PKGS[@]}" 2>&1; then
  pass "race detector"
else
  fail "race detector"
fi

step "govulncheck"
GOVULNCHECK=(govulncheck)
if ! command -v govulncheck >/dev/null 2>&1; then
  GOVULNCHECK=(env GOFLAGS= go run golang.org/x/vuln/cmd/govulncheck@v1.9.0)
fi
if "${GOVULNCHECK[@]}" "${PKGS[@]}" 2>&1; then
  pass "govulncheck (no known vulnerabilities reached)"
else
  fail "govulncheck"
fi

step "glib-compile-schemas data/"
if glib-compile-schemas data/ 2>&1; then
  pass "glib-compile-schemas"
else
  fail "glib-compile-schemas"
fi

step "GSettings roundtrip (internal/settings, schema dir)"
GSETTINGS_TEST="env GSETTINGS_SCHEMA_DIR=$PWD/data go test ./internal/settings -run TestGSettingsRoundtrip"
if command -v xvfb-run >/dev/null 2>&1; then
  GSETTINGS_TEST="env GSETTINGS_SCHEMA_DIR=$PWD/data xvfb-run -a go test ./internal/settings -run TestGSettingsRoundtrip"
fi
if $GSETTINGS_TEST 2>&1; then
  pass "GSettings roundtrip"
else
  fail "GSettings roundtrip"
fi

# Leak tests need GTK and a display: they run on virtual X servers in a
# throwaway HOME, without the desktop's D-Bus session or Wayland display.
# Every test process gets its own X server: without a window manager the
# input focus goes to the window shown last, so test programs sharing a
# display take it from each other. Long packages are split into several
# processes (GTK_TEST_SPLIT, at most nproc each); at most nproc processes run
# at once (GTK_TEST_JOBS overrides), the largest parts first. Afterwards every
# test the package lists must have reported exactly one result. -v keeps the
# tests' log lines (repeated passes, windows shown again) in the output.
GTK_TEST_PKGS=(./internal/ui ./internal/ui/avatarpick ./internal/ui/channeltree ./internal/ui/chat ./internal/ui/admin ./internal/ui/closeguard ./internal/ui/connection ./internal/ui/dragicon ./internal/ui/identities ./internal/ui/levelmeter ./internal/ui/prefs ./internal/ui/richedit ./internal/ui/richtext)
declare -A GTK_TEST_SPLIT=([./internal/ui/channeltree]=4 [./internal/ui/connection]=2 [./internal/ui]=2)

# A package with TestGTK tests that is missing from the list would never
# run them: without MURMEL_GTK_TESTS=1 they are skipped.
step "GTK test packages: every package with GTK tests is listed"
gtk_problems=()
mapfile -t gtk_with_tests < <(git grep --untracked -lE '^func TestGTK' -- '*_test.go' ':!:vendor/**' |
  while read -r f; do printf './%s\n' "$(dirname "$f")"; done | sort -u)
[ ${#gtk_with_tests[@]} -gt 0 ] || gtk_problems+=("no package with TestGTK tests found")
for pkg in "${gtk_with_tests[@]}"; do
  [[ " ${GTK_TEST_PKGS[*]} " == *" $pkg "* ]] ||
    gtk_problems+=("$pkg has TestGTK tests, but is missing from GTK_TEST_PKGS in tools/verify.sh")
done
for pkg in "${GTK_TEST_PKGS[@]}"; do
  [[ " ${gtk_with_tests[*]} " == *" $pkg "* ]] ||
    gtk_problems+=("$pkg is in GTK_TEST_PKGS in tools/verify.sh, but has no TestGTK tests")
done
if [ ${#gtk_problems[@]} -eq 0 ]; then
  pass "GTK test packages (${#GTK_TEST_PKGS[@]})"
else
  printf '  %s\n' "${gtk_problems[@]}"
  fail "GTK test packages"
fi

step "GTK leak tests (xvfb-run)"
if command -v xvfb-run >/dev/null 2>&1; then
  GTKHOME=$(mktemp -d /tmp/murmel-gtk-XXXXXX)
  mkdir -m 700 "$GTKHOME/run"
  gtk_start=$SECONDS
  gtk_jobs=${GTK_TEST_JOBS:-$(nproc)}
  # A screen larger than xvfb-run's 640×480: tests measure windows and
  # menus at the widths of real screens without being cut by the screen.
  XVFB_SCREEN="-screen 0 1920x1200x24"
  gtk_env=(env -u WAYLAND_DISPLAY -u DISPLAY
    HOME="$GTKHOME" XDG_CONFIG_HOME="$GTKHOME/config" XDG_DATA_HOME="$GTKHOME/data"
    XDG_CACHE_HOME="$GTKHOME/cache" XDG_STATE_HOME="$GTKHOME/state" XDG_RUNTIME_DIR="$GTKHOME/run"
    DBUS_SESSION_BUS_ADDRESS=disabled: GDK_BACKEND=x11 GDK_DEBUG=no-portals GSETTINGS_BACKEND=memory
    MESA_SHADER_CACHE_DISABLE=true G_DEBUG=fatal-criticals
    GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)" GOPATH="$(go env GOPATH)"
    MURMEL_GTK_TESTS=1)
  # The tests of each package (under X: some TestMains start GTK), in
  # parallel. Each search for a free display starts elsewhere (-n before
  # -a: xvfb-run applies them in order), so parallel runs do not pick the
  # same one.
  list_pids=()
  for i in "${!GTK_TEST_PKGS[@]}"; do
    "${gtk_env[@]}" xvfb-run -n $((100 + 10 * i)) -a -s "$XVFB_SCREEN" \
      go test -count=1 -list '^TestGTK' "${GTK_TEST_PKGS[$i]}" >"$GTKHOME/list-$i.out" 2>&1 &
    list_pids+=($!)
  done
  gtk_failed=()
  for i in "${!GTK_TEST_PKGS[@]}"; do
    if ! wait "${list_pids[$i]}"; then
      cat "$GTKHOME/list-$i.out"
      gtk_failed+=("${GTK_TEST_PKGS[$i]}: no test list")
    fi
    grep '^TestGTK' "$GTKHOME/list-$i.out" >"$GTKHOME/list-$i.txt" || true
  done
  # Parts: the package's tests in name order, dealt out in turn.
  parts=()
  for i in "${!GTK_TEST_PKGS[@]}"; do
    pkg=${GTK_TEST_PKGS[$i]}
    n=${GTK_TEST_SPLIT[$pkg]:-1}
    n=$((n < gtk_jobs ? n : gtk_jobs))
    for ((k = 0; k < n; k++)); do
      names=$(awk -v n="$n" -v k="$k" '(NR - 1) % n == k' "$GTKHOME/list-$i.txt" | paste -sd '|')
      if [ -n "$names" ]; then parts+=("$(($(tr -cd '|' <<<"$names" | wc -c) + 1)) $i $k ^($names)\$"); fi
    done
  done
  # Parts with the most tests first.
  mapfile -t parts < <(printf '%s\n' "${parts[@]}" | sort -k1,1nr -s)
  declare -A part_of
  running=0
  for j in "${!parts[@]}"; do
    read -r _ i k re <<<"${parts[$j]}"
    if [ "$running" -ge "$gtk_jobs" ]; then
      done_pid=
      wait -n -p done_pid "${!part_of[@]}" || gtk_failed+=("${part_of[$done_pid]}")
      unset "part_of[$done_pid]"
      running=$((running - 1))
    fi
    tools/limit-output.sh 20 "$GTKHOME/test-$i-$k.log" \
      "${gtk_env[@]}" xvfb-run -n $((200 + 10 * j)) -a -s "$XVFB_SCREEN" \
      go test -count=1 -v -run "$re" "${GTK_TEST_PKGS[$i]}" &
    part_of[$!]="${GTK_TEST_PKGS[$i]} (part $((k + 1)))"
    running=$((running + 1))
  done
  for pid in "${!part_of[@]}"; do
    wait "$pid" || gtk_failed+=("${part_of[$pid]}")
  done
  for i in "${!GTK_TEST_PKGS[@]}"; do
    cat "$GTKHOME"/test-"$i"-*.log 2>/dev/null || true
    # Every listed test reported exactly one result.
    while read -r name; do
      got=$(cat "$GTKHOME"/test-"$i"-*.log 2>/dev/null | grep -cE "^--- (PASS|FAIL|SKIP): $name \(" || true)
      if [ "$got" != 1 ]; then
        printf '%s %s: %s results, want 1 (missing from the parts?)\n' "${GTK_TEST_PKGS[$i]}" "$name" "$got"
        gtk_failed+=("${GTK_TEST_PKGS[$i]} $name not run once")
      fi
    done <"$GTKHOME/list-$i.txt"
  done
  printf 'GTK tests took %ds (%d parts, at most %d at once)\n' $((SECONDS - gtk_start)) "${#parts[@]}" "$gtk_jobs"
  if [ ${#gtk_failed[@]} -eq 0 ]; then
    pass "GTK leak tests"
  else
    fail "GTK leak tests (${gtk_failed[*]})"
  fi
  rm -rf "$GTKHOME"
else
  printf 'xvfb-run is not installed (Fedora: xorg-x11-server-Xvfb)\n'
  fail "GTK leak tests need xvfb-run"
fi

step "i18n: TestNoHardcodedStrings"
if go test ./internal/ui -run TestNoHardcodedStrings 2>&1; then
  pass "no hardcoded UI strings"
else
  fail "hardcoded strings found (wrap them in i18n.Tr())"
fi

step "i18n: POT file up-to-date"
TMPOT=$(mktemp /tmp/murmel-XXXXXX.pot)
tools/update-pot.sh "$TMPOT"
# Strip volatile header lines before diffing
strip_header() { grep -v "^\"POT-Creation-Date\|^\"PO-Revision-Date\|^# FIRST AUTHOR" "$1"; }
if diff <(strip_header po/murmel.pot) <(strip_header "$TMPOT") >/dev/null 2>&1; then
  pass "po/murmel.pot is current"
else
  printf 'Run: tools/update-pot.sh\n'
  fail "po/murmel.pot is out of date"
fi
rm -f "$TMPOT"

step "i18n: translations compile"
if tools/install-translations.sh 2>&1; then
  pass "po/*.po in po/LINGUAS compile"
else
  fail "a translation does not compile (msgfmt --check)"
fi

step "i18n: translations are complete"
# An untranslated or fuzzy message shows in English; in the metainfo it is
# missing from the translated description. msgcmp also finds messages of the
# template that a translation does not have at all.
incomplete=()
for po in po/*.po; do
  [ -e "$po" ] || continue
  stats=$(LC_ALL=C msgfmt --statistics -o /dev/null "$po" 2>&1)
  printf '  %s: %s\n' "$(basename "$po" .po)" "$stats"
  case $stats in
  *untranslated* | *fuzzy*) incomplete+=("$po") ;;
  *) msgcmp "$po" po/murmel.pot 2>&1 || incomplete+=("$po") ;;
  esac
done
if [ ${#incomplete[@]} -eq 0 ]; then
  pass "every message is translated"
else
  printf 'List them: msgattrib --untranslated <po>; msgattrib --only-fuzzy <po>\n'
  printf 'Add missing ones: tools/update-pot.sh\n'
  fail "missing, untranslated or fuzzy messages in ${incomplete[*]}"
fi

step "i18n: translations keep the format arguments"
if go test ./internal/ui -run 'TestTranslationsKeepTheFormatArguments|TestFormatArgs|TestFormatMismatches' 2>&1; then
  pass "every translation uses the format arguments of its original"
else
  fail "a translation lost or gained a format argument (see above)"
fi

step "desktop file: desktop-file-validate"
TMPDESKTOP=$(mktemp -d /tmp/murmel-desktop-XXXXXX)
if msgfmt --desktop --template data/io.github.one337.murmel.desktop.in -d po \
  --keyword= --keyword=Name --keyword=Comment --keyword=Keywords \
  -o "$TMPDESKTOP/io.github.one337.murmel.desktop" 2>&1 &&
  desktop-file-validate "$TMPDESKTOP/io.github.one337.murmel.desktop" 2>&1; then
  pass "desktop file (as tools/install.sh builds it) is valid"
else
  fail "desktop file is invalid"
fi
rm -rf "$TMPDESKTOP"

step "metainfo: appstreamcli validate --no-net"
TMPMETAINFO=$(mktemp -d /tmp/murmel-metainfo-XXXXXX)
if msgfmt --xml --template packaging/io.github.one337.murmel.metainfo.xml -d po \
  -o "$TMPMETAINFO/io.github.one337.murmel.metainfo.xml" 2>&1 &&
  appstreamcli validate --no-net "$TMPMETAINFO/io.github.one337.murmel.metainfo.xml" 2>&1; then
  pass "metainfo (as tools/install.sh builds it) is valid"
else
  fail "metainfo is invalid"
fi
rm -rf "$TMPMETAINFO"

step "flatpak: local manifest and Flathub template agree"
if go run ./tools/manifestcheck packaging/io.github.one337.murmel.json \
  packaging/flathub/io.github.one337.murmel.json 2>&1; then
  pass "finish-args, runtime, runtime-version, sdk and sdk-extensions match"
else
  fail "the Flatpak manifests differ (keep packaging/flathub/ in line)"
fi

printf '========================\n'
if [ "$skipped" -gt 0 ]; then
  printf '%d CHECK(S) SKIPPED (see SKIP above)\n' "$skipped"
fi
if [ "$failures" -eq 0 ]; then
  printf 'ALL CHECKS PASSED\n'
  exit 0
else
  printf '%d CHECK(S) FAILED\n' "$failures"
  exit 1
fi
