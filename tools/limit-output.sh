#!/usr/bin/env bash
# limit-output.sh <MB> <log> <command...>: runs a test command with its
# output in <log>, at most <MB> megabytes of it. A test caught in an endless
# loop (GTK repeats a warning forever) would fill the disk long before its
# timeout; here the command loses its output at the limit, ends, and the
# log's last lines say which test it was and what it repeated. Exit code:
# the command's own, or 1 when the limit was reached.
set -uo pipefail
limit=$(($1 * 1024 * 1024))
log=$2
shift 2
"$@" 2>&1 | head -c "$limit" >"$log"
rc=${PIPESTATUS[0]}
if [ "$(stat -c %s "$log")" -ge "$limit" ]; then
  last=$(grep -a '^=== RUN' "$log" | tail -n 1)
  line=$(tail -n 2 "$log" | head -n 1 | cut -c 1-300)
  {
    printf '\n--- FAIL: stopped after %d MB of output: a test repeats itself endlessly\n' $((limit / 1024 / 1024))
    printf '  last test started: %s\n' "${last:-unknown (run with -v)}"
    printf '  repeated line: %s\n' "$line"
  } >>"$log"
  exit 1
fi
exit "$rc"
