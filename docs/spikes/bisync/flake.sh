#!/bin/bash
# Probe: how often does --resync fail with "path1 and path2 are out of sync" when identical-content files have mtimes ~1 ms apart?
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
N=${2:-40}; fails=0
for i in $(seq 1 $N); do
  fresh 24; echo marker > "$L/$MARK"; echo marker > "$R/$MARK"; echo a > "$L/a.txt"
  rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" > "$SPIKE/out/flake.log" 2>&1 || { fails=$((fails+1)); [ $fails = 1 ] && cp "$SPIKE/out/flake.log" "$SPIKE/out/flake-first-failure.log"; }
done
echo "resync failures: $fails / $N"
[ -f "$SPIKE/out/flake-first-failure.log" ] && sed 's/\x1b\[[0-9;]*m//g' "$SPIKE/out/flake-first-failure.log" | grep -E "ERROR|NOTICE" | sed 's|/proc/self/cwd/s24/||g' | cut -c1-260
echo "--- retry --resync after such a failure succeeds?"
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" 2>&1 | tail -1; echo "[exit $?]"
stat -c '%n %.9Y' "$L/$MARK" "$R/$MARK"
