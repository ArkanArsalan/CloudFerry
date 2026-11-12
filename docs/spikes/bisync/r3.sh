#!/bin/bash
# Scenario R3 (review round): files that change or have the wrong type, symlinked trash, filters .md5, special files.
# Usage: ./r3.sh /tmp/new-spike-dir
#  R3a  local file modified once while it is being uploaded (bisync's own retry recovers)
#  R3b  local file appended to during the whole run (3 retries, then "Must run --resync")
#  R3c  local directory replaced by a file
#  R3d  trash path that is a symlink into the local folder (overlap check is textual)
#  R3e  deleting the <filters>.md5 file next to the filters file
#  R3f  FIFO and symlinks in the local folder
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
G() { grep -E "too many|error \||exit|STATS|Deleted|Copied|Moved|out of sync|Retry|critical|Must|retryable|Can't" | strip | cut -c1-200; }
E() { sed 's/\x1b\[[0-9;]*m//g' | grep -iE "ERROR|NOTICE|filter|Deleted|Copied" | strip | cut -c1-200; }
wd() { ls "$W" | sed 's/.*remote//' | tr '\n' ' '; echo; }
echo "######## R3a: local file modified once while it is being uploaded"
linked 81; head -c 40000000 /dev/urandom > "$SPIKE/s81/local/grow.bin"
( rc_exec bisync "$L" "$R" $(BASEFLAGS) --bwlimit 8M > "$SPIKE/out/r3a.log" 2>&1 ) & PID=$!
sleep 2; head -c 1000 /dev/urandom >> "$SPIKE/s81/local/grow.bin"; wait "$PID"; echo "[exit $?]"
pretty < "$SPIKE/out/r3a.log" | G | tail -8; wd; ls -la "$SPIKE/s81/remote" | grep -E "grow|partial"
echo "--- next run"; bs | G | tail -3
echo "######## R3b: local file appended to during the whole run"
linked 82; head -c 20000000 /dev/urandom > "$SPIKE/s82/local/log.bin"
( while [ ! -e "$SPIKE/s82/stop" ]; do head -c 1000 /dev/urandom >> "$SPIKE/s82/local/log.bin"; sleep 0.5; done ) & APP=$!
rc bisync "$L" "$R" $(BASEFLAGS) --bwlimit 8M 2>&1 | pretty | G | tail -8; touch "$SPIKE/s82/stop"; wait "$APP"
wd; echo "--- next run, file now stable"; bs | G | tail -4
echo "######## R3c: local directory replaced by a file"
linked 83; rmtree "$SPIKE/s83/local/dir"; echo "now a file" > "$L/dir"; bs | G | sort -u | head -12; trees
echo "######## R3d: trash path = symlink into the local folder"
linked 84; echo v > "$L/victim.txt"; bs >/dev/null; mkdir "$SPIKE/s84/local/.t"; ln -s "$SPIKE/s84/local/.t" "$SPIKE/s84/tlink"; rm "$R/victim.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --backup-dir1 /proc/self/cwd/s84/tlink -v 2>&1 | G; ls -la "$SPIKE/s84/local/.t"
echo "--- next run (is the trash content inside the local folder uploaded?)"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" -v 2>&1 | G; (cd "$SPIKE/s84/remote" && find . | sort | tr '\n' ' '); echo
echo "######## R3e: filters file md5 deleted"
fresh 85; marker; echo a > "$L/a.txt"; printf -- '- *.swp\n' > "$SPIKE/s85/filters.txt"
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --filters-file "$SPIKE/s85/filters.txt" >/dev/null 2>&1; rm "$SPIKE/s85/filters.txt.md5"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --filters-file "$SPIKE/s85/filters.txt" -v 2>&1 | E; echo "[exit ${PIPESTATUS[0]}]"
echo "######## R3f: FIFO and symlinks in the local folder"
linked 86; mkfifo "$SPIKE/s86/local/pipe"; ln -s /etc "$SPIKE/s86/local/etclink"; ln -s report.txt "$SPIKE/s86/local/rl"
bs | G; echo "remote:"; ls -A "$SPIKE/s86/remote" | tr '\n' ' '; echo
