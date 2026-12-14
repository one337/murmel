#!/usr/bin/env bash
# Adds Murmel to Steam on the Steam Deck: a non-Steam shortcut that starts
# Murmel in fullscreen, its artwork and a controller layout. Run it in
# Desktop Mode as the desktop user; Steam is closed while it works.
#
#   bash install-murmel-steam.sh [--account ID | --all-accounts] [--no-fullscreen]
#   bash install-murmel-steam.sh --uninstall [--account ID | --all-accounts]
#
# With more than one Steam account on the Steam Deck it asks for which one.
#
# The artwork and the controller layout published with this script are part
# of Murmel and licensed like it (GPL-3.0-or-later).
set -euo pipefail

app=io.github.one337.murmel
# The website this script is published on; tools/release.sh fills it in.
site='@URL@'
# Every file the script downloads, with its checksum.
declare -A sha256=(
	[murmel-icon.png]=d1ca3b56d4ba47e0637621665e32daf674bf787acd8952cd881c38d1acfe108d
	[murmel-portrait.png]=8e2b4147b1ecbd274c729223a17dc2b9840c6e813643f1b8eed05e69e40ddf51
	[murmel-landscape.png]=9e99d97dccd79f8e2ea783478f0b334d26b2fe445f213774d14aa953a8c9950b
	[murmel-hero.png]=5b7acfbf03ca88ef6b838a17bc0c045885038afcebb2c98b3103def48fabeb16
	[murmel-logo.png]=e1da6478ba6bd966eb73cc009fadc51f1be5ff691edd5b576e7f37231364ec44
	[murmel-controller-neptune.vdf]=51ad4705b7972c8ec46e17358cc73f7bb048e85c3299fd2c9c66cc0bd7f96f25
)
files=("${!sha256[@]}")

account=''
all_accounts=0
fullscreen=1
uninstall=0

die() { printf 'Stopped: %s\n' "$*" >&2; exit 1; }
say() { printf '%s\n' "$*"; }

while (($#)); do
	case "$1" in
	--account)
		[[ ${2:-} =~ ^[0-9]+$ ]] || die '--account needs a numeric Steam account ID.'
		account=$2
		shift 2
		;;
	--all-accounts)
		all_accounts=1
		shift
		;;
	--no-fullscreen)
		fullscreen=0
		shift
		;;
	--uninstall)
		uninstall=1
		shift
		;;
	-h | --help)
		printf 'Usage: bash %s [--account ID | --all-accounts] [--no-fullscreen]\n' "$0"
		printf '       bash %s --uninstall [--account ID | --all-accounts]\n' "$0"
		exit 0
		;;
	*) die "unknown option: $1" ;;
	esac
done

[[ -z $account ]] || ((!all_accounts)) || die 'choose either --account or --all-accounts.'
((EUID != 0)) || die 'run this as the desktop user, not with sudo.'
needed=(python3 flatpak pgrep pkill sha256sum)
((uninstall)) || needed+=(curl)
for cmd in "${needed[@]}"; do
	command -v "$cmd" >/dev/null || die "program not found: $cmd"
done
((uninstall)) || [[ $site == http* ]] ||
	die 'this copy of the script has no download address; use the one from the Murmel website.'

userdata=''
for dir in "$HOME/.steam/steam/userdata" "$HOME/.local/share/Steam/userdata"; do
	if [[ -d $dir ]]; then
		userdata=$dir
		break
	fi
done
[[ -n $userdata ]] || die 'no Steam user data found. Sign in to Steam once first.'
steam_root=$(cd "$userdata/.." && pwd -P)

profiles=()
for dir in "$userdata"/*/config; do
	[[ -d $dir ]] || continue
	id=${dir%/config}
	id=${id##*/}
	if [[ $id =~ ^[0-9]+$ && $id != 0 ]]; then
		profiles+=("$id")
	fi
done
((${#profiles[@]})) || die 'no Steam account found. Sign in to Steam once first.'
if [[ -n $account && ! -d $userdata/$account/config ]]; then
	printf 'Steam account IDs found: %s\n' "${profiles[*]}" >&2
	die "there is no Steam account $account on this computer."
fi

# The accounts' names and the one signed in last, as Steam notes them in
# config/loginusers.vdf. They only help to choose: without the file, or in
# another format, the accounts go by their numbers.
declare -A account_name=()
last_account=''
read_names() {
	local id last name
	while IFS=$'\t' read -r id last name; do
		account_name[$id]=$name
		((!last)) || last_account=$id
	done < <(
		python3 - "$steam_root/config/loginusers.vdf" <<'PY' 2>/dev/null
import re
import sys

# "users" { "<SteamID64>" { "PersonaName" "…" "MostRecent" "1" … } … }
text = open(sys.argv[1], encoding="utf-8", errors="replace").read()
for steam_id, block in re.findall(r'"(\d{17})"\s*\{((?:[^"{}]|"(?:[^"\\]|\\.)*")*)\}', text):
    pairs = re.findall(r'"((?:[^"\\]|\\.)*)"\s+"((?:[^"\\]|\\.)*)"', block)
    user = {key.lower(): value for key, value in pairs}
    name = re.sub(r"\\(.)", r"\1", user.get("personaname", ""))
    name = "".join(c for c in name if c.isprintable()).strip()[:32]
    # The folders under userdata carry the lower half of the SteamID64.
    print(int(steam_id) & 0xFFFFFFFF, int(user.get("mostrecent") == "1"), name, sep="\t")
PY
	)
}

# label says which account is meant: "Alex (11111111)", or only the number.
label() {
	if [[ -n ${account_name[$1]:-} ]]; then
		printf '%s (%s)' "${account_name[$1]}" "$1"
	else
		printf '%s' "$1"
	fi
}

# choices are the accounts to choose from, the one signed in last first;
# when Murmel is removed only those that have it, if any has.
find_choices() {
	local id found=()
	choices=()
	for id in "${profiles[@]}"; do
		if ((!uninstall)) || grep -qF -- "$app" "$userdata/$id/config/shortcuts.vdf" 2>/dev/null; then
			found+=("$id")
		fi
	done
	((${#found[@]})) || found=("${profiles[@]}")
	for id in "${found[@]}"; do
		[[ $id != "$last_account" ]] || choices=("$id")
	done
	for id in "${found[@]}"; do
		[[ $id == "$last_account" ]] || choices+=("$id")
	done
}

# ask_account asks on the terminal and sets accounts.
ask_account() {
	local i id name reply default='' range="1-${#choices[@]}, a = all"
	say 'This Steam Deck has more than one Steam account:'
	for i in "${!choices[@]}"; do
		id=${choices[i]}
		name=${account_name[$id]:-}
		if [[ $id == "$last_account" ]]; then
			default=1
			say "  $((i + 1))) ${name:+$name  }(${id}, signed in last)"
		else
			say "  $((i + 1))) ${name:+$name  }($id)"
		fi
	done
	[[ -z $default ]] || range+=", Enter = $default"
	for _ in 1 2 3; do
		if ((uninstall)); then
			printf 'Remove Murmel from which account? [%s] ' "$range"
		else
			printf 'Set up Murmel for which account? [%s] ' "$range"
		fi
		read -r reply || break
		reply=${reply:-$default}
		if [[ ${reply,,} == a || ${reply,,} == all ]]; then
			accounts=("${choices[@]}")
			return
		fi
		if [[ $reply =~ ^[1-9][0-9]?$ ]] && ((reply <= ${#choices[@]})); then
			accounts=("${choices[reply - 1]}")
			return
		fi
	done
	say ''
	die 'no account was chosen. Nothing was changed.'
}

# list_commands ends the script where it cannot ask, with the commands that
# need no question.
list_commands() {
	local id note command="bash ${0##*/}"
	((!uninstall)) || command+=' --uninstall'
	((fullscreen)) || command+=' --no-fullscreen'
	{
		say 'Stopped: this Steam Deck has more than one Steam account. Run the script again with one of these:'
		for id in "${choices[@]}"; do
			note=${account_name[$id]:-}
			[[ $id != "$last_account" ]] || note+="${note:+, }signed in last"
			say "  $command --account $id${note:+    ($note)}"
		done
		say "  $command --all-accounts"
	} >&2
	exit 1
}

accounts=()
read_names
if [[ -n $account ]]; then
	accounts=("$account")
elif ((all_accounts)); then
	accounts=("${profiles[@]}")
else
	find_choices
	if ((${#choices[@]} == 1)); then
		accounts=("${choices[0]}")
	elif [[ -t 0 ]]; then
		ask_account
	else
		list_commands
	fi
fi

workdir=$(mktemp -d)
trap 'rm -rf -- "$workdir"' EXIT

# find_murmel lists every installed Murmel (user or system installation, any
# branch and origin) in installed, and the one that "flatpak run" starts in
# run_where and run_branch. flatpak info cannot be used: it fails as soon as
# more than one branch is installed.
find_murmel() {
	local listing line where branch arch origin options run_arch current=''
	listing=$(flatpak list --app --columns=application,installation,branch,arch,origin,options 2>"$workdir/flatpak-list") ||
		die "could not check whether Murmel is installed: flatpak list failed. $(<"$workdir/flatpak-list")"
	installed=()
	while IFS= read -r line; do
		line=${line//$'\t'/$'\x1f'}
		if [[ ${line%%$'\x1f'*} == "$app" ]]; then
			installed+=("${line#*$'\x1f'}")
		fi
	done <<<"$listing"
	run_where=''
	run_branch=''
	# flatpak run takes the current branch of the user installation, else the
	# first current one of a system installation; the user installation wins
	# when it has that branch too.
	for line in "${installed[@]}"; do
		IFS=$'\x1f' read -r where branch arch origin options <<<"$line"
		[[ ,$options, == *,current,* ]] || continue
		if [[ $where == user ]]; then
			current=$line
			break
		fi
		[[ -n $current ]] || current=$line
	done
	[[ -n $current ]] || return 0
	IFS=$'\x1f' read -r run_where run_branch run_arch origin options <<<"$current"
	for line in "${installed[@]}"; do
		IFS=$'\x1f' read -r where branch arch origin options <<<"$line"
		if [[ $where == user && $branch == "$run_branch" && $arch == "$run_arch" ]]; then
			run_where=user
		fi
	done
}

find_murmel
if ((!uninstall)); then
	if ((${#installed[@]} == 0)); then
		say "Murmel is not installed yet: installing it for this user from $site"
		flatpak install --user --assumeyes --noninteractive "$site$app.flatpakref"
		find_murmel
		((${#installed[@]})) || die 'flatpak does not list Murmel after installing it.'
	else
		for line in "${installed[@]}"; do
			IFS=$'\x1f' read -r where branch arch origin options <<<"$line"
			say "Murmel is installed ($where, branch $branch, from $origin)."
		done
	fi
	[[ -n $run_branch ]] ||
		die "flatpak has no current branch of Murmel to start. Choose one with: flatpak make-current --user (or --system) $app BRANCH"
	if ((${#installed[@]} > 1)); then
		say "Steam starts the one that flatpak run starts: branch $run_branch ($run_where)."
		say "To start another branch, make it current: flatpak make-current --user (or --system) $app BRANCH"
	fi

	if ((fullscreen)); then
		help=$(timeout 60 flatpak run "$app" --help 2>&1) || true
		grep -q -- '--fullscreen' <<<"$help" ||
			die "the installed Murmel (branch $run_branch, $run_where) cannot start in fullscreen yet. Update it (flatpak update $app) and run this script again, or add --no-fullscreen."
	fi

	for file in "${files[@]}"; do
		say "Downloading $file …"
		curl --fail --silent --show-error --location \
			--retry 2 --connect-timeout 10 --max-time 60 \
			--output "$workdir/$file" "${site}steamdeck/$file"
		sum=$(sha256sum "$workdir/$file")
		[[ ${sum%% *} == "${sha256[$file]}" ]] || die "$file does not match its checksum."
	done
fi

steam_running() {
	pgrep -u "$EUID" -x steam >/dev/null ||
		pgrep -u "$EUID" -x steamwebhelper >/dev/null
}
if steam_running; then
	say 'Closing Steam …'
	pkill -TERM -u "$EUID" -x steam || true
	deadline=$((SECONDS + 30))
	while steam_running; do
		((SECONDS < deadline)) ||
			die 'Steam is still running. Exit it completely and run this script again.'
		sleep 1
	done
fi

sums=()
for file in "${files[@]}"; do
	sums+=("$file=${sha256[$file]}")
done
mode=install
((uninstall)) && mode=uninstall
ask=0
[[ -t 0 ]] && ask=1
# change_account sets up or removes Murmel for one account. The terminal
# stays reachable on descriptor 3 for a question; the program itself comes
# on standard input.
change_account() {
	local config="$userdata/$1/config"
	local controller="$steam_root/steamapps/common/Steam Controller Configs/$1/config"
	python3 - "$mode" "$config" "$controller" "$workdir" "$app" "$fullscreen" "$(command -v flatpak)" "$ask" "$(label "$1")" "${sums[@]}" 3<&0 <<'PY'
import hashlib
import io
import os
from pathlib import Path
import re
import shlex
import struct
import subprocess
import sys
import tempfile
import time
import zlib

mode, config, controller, assets, app, fullscreen, flatpak, ask, account = sys.argv[1:10]
config, controller, assets = Path(config), Path(controller), Path(assets)
sums = dict(arg.split("=", 1) for arg in sys.argv[10:])
name = "Murmel"
# Steam finds the controller settings of a non-Steam shortcut under its
# name in lower case.
key = "murmel"
icon_dir = Path.home() / ".local/share/murmel-steam"
icon = icon_dir / "murmel-icon.png"
grid = {"portrait": "p.png", "landscape": ".png", "hero": "_hero.png", "logo": "_logo.png"}
layout_name = "murmel-controller-neptune.vdf"
# Checksums of the controller layouts earlier versions of this script
# installed (without their url line, like sums[layout_name]).
earlier_layouts = {
    "098d0d7679dd97f5ac4def795185ddb52d8ac0ea19e26f8a5d5833384424713f",
}


class Stop(Exception):
    pass


# shortcuts.vdf: Steam's binary key-value format.

def read_binary(stream):
    def cstring():
        value = bytearray()
        while True:
            byte = stream.read(1)
            if byte == b"\0":
                return value.decode("utf-8", "surrogateescape")
            if not byte:
                raise Stop("shortcuts.vdf ends in the middle of a string")
            value += byte

    result = {}
    while True:
        tag = stream.read(1)
        if tag == b"\x08":
            return result
        if tag not in (b"\x00", b"\x01", b"\x02"):
            raise Stop(f"shortcuts.vdf has an unexpected value type {tag!r}")
        k = cstring()
        if k in result:
            raise Stop(f"shortcuts.vdf has the key {k!r} twice")
        if tag == b"\x00":
            result[k] = read_binary(stream)
        elif tag == b"\x01":
            result[k] = cstring()
        else:
            result[k] = struct.unpack("<I", stream.read(4))[0]


def write_binary(data):
    def cstring(text):
        return text.encode("utf-8", "surrogateescape") + b"\0"

    buf = bytearray()
    for k, value in data.items():
        if isinstance(value, dict):
            tag, payload = b"\x00", write_binary(value)
        elif isinstance(value, str):
            tag, payload = b"\x01", cstring(value)
        else:
            tag, payload = b"\x02", struct.pack("<I", value)
        buf += tag + cstring(k) + payload
    return bytes(buf) + b"\x08"


# Controller settings: Steam's text key-value format. Keys may repeat, so a
# block is a list of [key, value] pairs. A file is only changed when
# writing it back unchanged gives the same bytes: everything else in it
# then stays exactly as Steam wrote it.

TOKEN = re.compile(r'\s*(?:"((?:[^"\\]|\\.)*)"|(\{)|(\}))')


def parse_text(text, label):
    pos = 0

    def block(top):
        nonlocal pos
        items = []
        while True:
            if top and not text[pos:].strip():
                return items
            m = TOKEN.match(text, pos)
            if not m or m.group(2) is not None or (top and m.group(3) is not None):
                raise Stop(f"{label} has an unexpected format; it was left unchanged")
            pos = m.end()
            if m.group(3) is not None:
                return items
            value = TOKEN.match(text, pos)
            if not value or value.group(3) is not None:
                raise Stop(f"{label} has an unexpected format; it was left unchanged")
            pos = value.end()
            if value.group(2) is not None:
                items.append([m.group(1), block(False)])
            else:
                items.append([m.group(1), value.group(1)])

    return block(True)


def dump_text(items, depth=0):
    out = []
    tabs = "\t" * depth
    for k, value in items:
        if isinstance(value, list):
            out.append(f'{tabs}"{k}"\n{tabs}{{\n{dump_text(value, depth + 1)}{tabs}}}\n')
        else:
            out.append(f'{tabs}"{k}"\t\t"{value}"\n')
    return "".join(out)


def load_text(raw, label):
    text = raw.decode("utf-8")
    items = parse_text(text, label)
    if dump_text(items) != text:
        raise Stop(f"{label} has an unexpected format; it was left unchanged")
    return items


def configset_entries(items, label):
    if len(items) != 1 or items[0][0].lower() != "controller_config" or not isinstance(items[0][1], list):
        raise Stop(f"{label} has an unexpected structure; it was left unchanged")
    return items[0][1]


def find(entries, wanted):
    return [i for i, (k, _) in enumerate(entries) if k.lower() == wanted]


def read(path):
    return path.read_bytes() if path.exists() else None


def sha(data):
    return hashlib.sha256(data).hexdigest()


def atomic_write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        tmp = Path(f.name)
        try:
            f.write(data)
            f.close()
            os.replace(tmp, path)
        finally:
            tmp.unlink(missing_ok=True)


def backup(path):
    """Keeps the current content as the one backup (the previous one goes)."""
    if path.exists():
        atomic_write(path.with_name(path.name + ".murmel-backup"), path.read_bytes())


def stamped_backup(path):
    """Keeps the current content in a new backup named with the time."""
    stamp = time.strftime("%Y%m%d-%H%M%S")
    target = path.with_name(f"{path.name}.{stamp}.murmel-backup")
    n = 2
    while target.exists():
        target = path.with_name(f"{path.name}.{stamp}-{n}.murmel-backup")
        n += 1
    atomic_write(target, path.read_bytes())
    return target


def require_steam_closed():
    for process in ("steam", "steamwebhelper"):
        result = subprocess.run(["pgrep", "-u", str(os.geteuid()), "-x", process], stdout=subprocess.DEVNULL)
        if result.returncode != 1:
            raise Stop("Steam is running again, or checking for it failed")


def is_murmel(entry):
    if not isinstance(entry, dict):
        return False
    try:
        args = shlex.split(str(entry.get("LaunchOptions", "")))
        exe = shlex.split(str(entry.get("Exe", "")))
    except ValueError:
        return False
    return app in args or any(Path(part).name == app for part in exe)


def murmel_shortcut(shortcuts):
    matches = [k for k, entry in shortcuts.items() if is_murmel(entry)]
    if len(matches) > 1:
        raise Stop("Steam has more than one Murmel shortcut; remove the extra ones in Steam first")
    return matches[0] if matches else None


# Which controller settings belong to the Steam Deck. Steam keeps them per
# controller type (configset_controller_neptune.vdf: neptune is the Steam
# Deck) and, in newer versions, per controller (configset_<serial>.vdf).
# A per-controller file counts only when Steam marked that controller as a
# Steam Deck: a layout Steam saved for it declares the type
# controller_neptune, or its preferences carry the default name of the
# Steam Deck controller together with settings only the Deck has. Files of
# all other controllers are never touched.

NEPTUNE_LAYOUT = re.compile(r'^\t"controller_type"\t\t"controller_neptune"$', re.M)
DECK_NAME = re.compile(r'^\t"name"\t\t"Steam Deck Controller"$', re.M)
DECK_ONLY = re.compile(r'^\t"left_stick_touch_disables_left_trackpad"\t\t', re.M)


def text_of(path):
    try:
        return path.read_text("utf-8")
    except (OSError, UnicodeDecodeError):
        return ""


def deck_configsets():
    targets = {controller / "configset_controller_neptune.vdf": "controller_neptune.vdf"}
    if not controller.is_dir():
        return targets
    for path in sorted(controller.glob("configset_*.vdf")):
        serial = path.name[len("configset_"):-len(".vdf")]
        if serial.startswith("controller_") or not re.fullmatch(r"[A-Za-z0-9-]+", serial):
            continue
        layouts = controller.glob(f"*/{serial}.vdf")
        if any(NEPTUNE_LAYOUT.search(text_of(p)) for p in layouts):
            targets[path] = f"{serial}.vdf"
            continue
        prefs = text_of(controller / f"preferences_{serial}.vdf")
        if DECK_NAME.search(prefs) and DECK_ONLY.search(prefs):
            targets[path] = f"{serial}.vdf"
    return targets


def layout_for(path):
    """The layout as Steam saves it for a shortcut, with its own location."""
    items = load_text((assets / layout_name).read_bytes(), layout_name)
    url = f"autosave://{path}"
    if '"' in url or "\\" in url:
        raise Stop(f"unexpected characters in {path}")
    top = items[0][1]
    at = find(top, "progenitor")
    top.insert(at[0] + 1 if at else 0, ["url", url])
    return dump_text(items).encode("utf-8")


def strip_url(raw):
    items = load_text(raw, "layout")
    items[0][1] = [kv for kv in items[0][1] if kv[0].lower() != "url"]
    return dump_text(items).encode("utf-8")


def layout_kind(raw):
    """Tells what raw is: "current", "earlier" (the unchanged layout of an
    earlier version) or "changed" (anything else, such as a layout changed
    on the Deck)."""
    try:
        digest = sha(strip_url(raw))
    except (Stop, UnicodeDecodeError):
        return "changed"
    if digest == sums[layout_name]:
        return "current"
    return "earlier" if digest in earlier_layouts else "changed"


def replace_changed(paths):
    """Asks on the terminal whether to replace layouts changed on the Deck;
    without a terminal, or without a yes, they stay."""
    print("The Murmel controller layout was changed on the Steam Deck:")
    for path in paths:
        print(f"  {path}")
    if ask != "1":
        print("It stays as it is (no terminal to ask whether to replace it).")
        return False
    print("Replace it with the layout of this version? The changed layout is kept as a backup.")
    print("Replace? [y/N] ", end="", flush=True)
    try:
        with os.fdopen(3, "r", closefd=False) as terminal:
            reply = terminal.readline()
    except OSError:
        reply = ""
    if reply.strip().lower().startswith("y"):
        return True
    print("The changed layout stays.")
    return False


def icon_still_used():
    """Tells whether another account's Murmel shortcut shows the icon, which
    all accounts share."""
    return any(path.parent != config and str(icon).encode() in path.read_bytes()
               for path in config.parent.parent.glob("*/config/shortcuts.vdf"))


def changes_check(originals):
    require_steam_closed()
    for path, original in originals.items():
        if read(path) != original:
            raise Stop(f"{path.name} changed in the meantime. Run this script again.")


def install():
    require_steam_closed()
    vdf = config / "shortcuts.vdf"
    originals = {vdf: read(vdf)}
    if originals[vdf] is None:
        data = {"shortcuts": {}}
    else:
        stream = io.BytesIO(originals[vdf])
        data = read_binary(stream)
        if stream.read(1) or not isinstance(data.get("shortcuts"), dict):
            raise Stop("shortcuts.vdf has an unexpected structure")

    images = {}
    for kind in ("icon", *grid):
        content = (assets / f"murmel-{kind}.png").read_bytes()
        if sha(content) != sums[f"murmel-{kind}.png"]:
            raise Stop(f"murmel-{kind}.png does not match its checksum")
        images[kind] = content
    if sha((assets / layout_name).read_bytes()) != sums[layout_name]:
        raise Stop(f"{layout_name} does not match its checksum")

    shortcuts = data["shortcuts"]
    exe = f'"{flatpak}"'
    found = murmel_shortcut(shortcuts)
    if found is not None:
        entry = shortcuts[found]
    else:
        new_key = str(max((int(k) for k in shortcuts if k.isdecimal()), default=-1) + 1)
        entry = shortcuts[new_key] = {
            "IsHidden": 0, "AllowDesktopConfig": 1, "AllowOverlay": 1,
            "OpenVR": 0, "Devkit": 0, "DevkitGameID": "",
            "DevkitOverrideAppID": 0, "LastPlayTime": 0,
            "FlatpakAppID": "", "tags": {},
        }
    appid = entry.get("appid") or (zlib.crc32((exe + name).encode()) | 0x80000000)
    if not isinstance(appid, int):
        raise Stop("the Murmel shortcut has an invalid app ID")
    if any(other is not entry and isinstance(other, dict) and other.get("appid") == appid
           for other in shortcuts.values()):
        raise Stop(f"another shortcut already has the app ID {appid}")
    entry.update({
        "appid": appid,
        "AppName": name,
        "Exe": exe,
        "StartDir": f'"{Path.home()}"',
        "icon": str(icon),
        "ShortcutPath": "",
        "LaunchOptions": f"run {app}" + (" --fullscreen" if fullscreen == "1" else ""),
    })
    new_vdf = write_binary(data)

    writes = {icon: images["icon"]}
    for kind, suffix in grid.items():
        writes[config / "grid" / f"{appid}{suffix}"] = images[kind]

    touched = []
    changed = {}
    for configset, layout_file in deck_configsets().items():
        originals[configset] = read(configset)
        if originals[configset] is None:
            items = [["controller_config", []]]
        else:
            items = load_text(originals[configset], configset.name)
        entries = configset_entries(items, configset.name)
        at = find(entries, key)
        if len(at) > 1:
            raise Stop(f"{configset.name} has more than one entry for Murmel")
        block = [["autosave", "1"]]
        if at:
            entries[at[0]][1] = block
        else:
            pos = next((i for i, (k, _) in enumerate(entries) if k.lower() > key), len(entries))
            entries.insert(pos, [key, block])
        layout_path = controller / key / layout_file
        originals[layout_path] = read(layout_path)
        if originals[layout_path] is not None and layout_kind(originals[layout_path]) == "changed":
            changed[layout_path] = layout_for(layout_path)
        else:
            writes[layout_path] = layout_for(layout_path)
        writes[configset] = dump_text(items).encode("utf-8")
        touched.append(configset.name)

    if changed and replace_changed(list(changed)):
        layout_backups = list(changed)
        writes.update(changed)
    else:
        layout_backups = []

    changes_check(originals)
    for path, content in writes.items():
        if read(path) == content:
            continue
        if path in layout_backups:
            print(f"Kept the changed layout as {stamped_backup(path)}")
        elif path.parent != controller / key:
            backup(path)
        atomic_write(path, content)
    changes_check({vdf: originals[vdf]})
    if new_vdf != originals[vdf]:
        backup(vdf)
        atomic_write(vdf, new_vdf)

    print(f"Murmel is set up in Steam: account {account}, shortcut {appid}.")
    print("Controller layout set in: " + ", ".join(touched) + ".")
    if len(touched) == 1:
        print("Steam has no settings for a Steam Deck controller yet, so the layout is only set")
        print("for the controller type. If Murmel starts without it, run this script again.")


def uninstall():
    require_steam_closed()
    vdf = config / "shortcuts.vdf"
    originals = {vdf: read(vdf)}
    removed, kept = [], []
    new_vdf = None
    appid = None
    if originals[vdf] is not None:
        stream = io.BytesIO(originals[vdf])
        data = read_binary(stream)
        if stream.read(1) or not isinstance(data.get("shortcuts"), dict):
            raise Stop("shortcuts.vdf has an unexpected structure")
        found = murmel_shortcut(data["shortcuts"])
        if found is not None:
            appid = data["shortcuts"][found].get("appid")
            rest = [v for k, v in data["shortcuts"].items() if k != found]
            data["shortcuts"] = {str(i): v for i, v in enumerate(rest)}
            new_vdf = write_binary(data)

    deletes = []

    def ours(path, wanted):
        content = read(path)
        if content is None:
            return
        if sha(content) == wanted:
            deletes.append(path)
        else:
            kept.append(f"{path} (changed since it was installed)")

    if icon_still_used():
        kept.append(f"{icon} (another Steam account uses it)")
    else:
        ours(icon, sums["murmel-icon.png"])
    if isinstance(appid, int):
        for kind, suffix in grid.items():
            ours(config / "grid" / f"{appid}{suffix}", sums[f"murmel-{kind}.png"])

    writes = {}
    for configset, layout_file in deck_configsets().items():
        layout_path = controller / key / layout_file
        content = read(layout_path)
        if content is not None:
            if layout_kind(content) != "changed":
                deletes.append(layout_path)
            else:
                kept.append(f"{layout_path} (changed since it was installed)")
        originals[configset] = read(configset)
        if originals[configset] is None:
            continue
        items = load_text(originals[configset], configset.name)
        entries = configset_entries(items, configset.name)
        at = find(entries, key)
        if not at:
            continue
        if len(at) == 1 and entries[at[0]][1] == [["autosave", "1"]]:
            del entries[at[0]]
            writes[configset] = dump_text(items).encode("utf-8")
        else:
            kept.append(f"the Murmel entry in {configset.name} (another layout was chosen)")

    # Backups of layouts: those of a layout this script installed go, those
    # of a layout changed on the Deck stay.
    if (controller / key).is_dir():
        for path in sorted((controller / key).glob("*.murmel-backup")):
            if not path.is_file():
                continue
            if layout_kind(path.read_bytes()) != "changed":
                deletes.append(path)
            else:
                kept.append(f"{path} (a backup of a layout changed on the Steam Deck)")

    changes_check(originals)
    for path, content in writes.items():
        backup(path)
        atomic_write(path, content)
        removed.append(f"the Murmel entry in {path.name}")
    for path in deletes:
        path.unlink()
        removed.append(str(path))
    for folder in (controller / key, icon_dir):
        try:
            folder.rmdir()
        except OSError:
            pass
    if new_vdf is not None:
        changes_check({vdf: originals[vdf]})
        backup(vdf)
        atomic_write(vdf, new_vdf)
        removed.insert(0, f"the Murmel shortcut ({appid})")

    if not removed and not kept:
        print("Steam has nothing from this script to remove.")
    for line in removed:
        print(f"Removed {line}")
    for line in kept:
        print(f"Left {line}")


try:
    install() if mode == "install" else uninstall()
except (OSError, UnicodeDecodeError, struct.error, Stop) as exc:
    sys.exit(f"Stopped: {exc}")
PY
}

# One account that fails does not keep the others from being changed; what
# was done is said at the end.
finished=()
failed=()
for id in "${accounts[@]}"; do
	if ((${#accounts[@]} > 1)); then
		say ''
		say "Steam account $(label "$id"):"
	fi
	if change_account "$id"; then
		finished+=("$(label "$id")")
	else
		failed+=("$(label "$id")")
	fi
done
if ((${#failed[@]})); then
	if ((${#accounts[@]} > 1)); then
		list() { local IFS=$'\x1f' text; text="$*"; say "${text//$'\x1f'/, }"; }
		{
			say ''
			((${#finished[@]} == 0)) || say "Finished: $(list "${finished[@]}")"
			say "Not finished: $(list "${failed[@]}")"
		} >&2
	fi
	exit 1
fi

if ((uninstall)); then
	say "Murmel itself stays installed; to remove it too: flatpak uninstall $app"
	say 'Where Murmel saves passwords is set in Murmel: Preferences → General → Passwords.'
	exit 0
fi
say ''
say 'In Game Mode, Murmel cannot reach the keyring, so passwords saved there in'
say 'Desktop Mode are missing. To use saved passwords in both modes, turn on'
say '"Save Passwords in an Unencrypted File" in Murmel: Preferences → General → Passwords.'
say 'Switch back to Game Mode to start Murmel.'
