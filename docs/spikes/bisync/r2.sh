#!/bin/bash
# Scenario R2 (review round): conflict suffix, --resilient on/off, errors. Usage: ./r2.sh /tmp/new-spike-dir
#  R2a  --suffix-keep-extension names, incl. .tar.gz, dotfile, no extension, nested, and the equal-mtime tie
#  R2b  listing error (unreadable remote dir) WITHOUT --resilient, then fix and run again
#  R2c  listing error WITH --resilient, then fix and run again
#  R2d  persistent copy error WITHOUT --resilient
#  R2e  persistent copy error with --ignore-errors
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
G() { grep -E "error \||exit|STATS|Deleted|Copied|Moved \(server-side\) to|critical|Must|retryable|listing" | strip | cut -c1-220; }
E() { sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Copied" | strip | cut -c1-200; }
wd() { ls "$W" | sed 's/.*remote//' | tr '\n' ' '; echo; }
echo "######## R2a: --suffix-keep-extension"
linked 76
for f in archive.tar.gz .hidden noext dir/n.txt; do echo "LOCAL $f" > "$L/$f"; touch -d '2026-05-02' "$L/$f"; echo "REMOTE $f" > "$R/$f"; touch -d '2026-05-01' "$R/$f"; done
echo "L tie" > "$L/report.txt"; echo "R tie!" > "$R/report.txt"; touch -d '2026-05-03' "$L/report.txt" "$R/report.txt"
bs --suffix-keep-extension | grep -E "Moved \(server-side\) to|exit"; (cd "$SPIKE/s76/local" && find . -type f | sort | tr '\n' ' '); echo
echo "######## R2b: listing error WITHOUT --resilient (remote subdir mode 000)"
linked 77; echo x > "$R/dir/new.txt"; chmod 000 "$SPIKE/s77/remote/dir"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" -v 2>&1 | E; echo "[exit ${PIPESTATUS[0]}]"
chmod 755 "$SPIKE/s77/remote/dir"; wd
echo "--- run again after chmod (expect: needs resync)"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" -v 2>&1 | E; echo "[exit ${PIPESTATUS[0]}]"
echo "######## R2c: the same WITH --resilient"
linked 78; echo x > "$R/dir/new.txt"; chmod 000 "$SPIKE/s78/remote/dir"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --resilient -v 2>&1 | E; echo "[exit ${PIPESTATUS[0]}]"
chmod 755 "$SPIKE/s78/remote/dir"; wd
echo "--- run again after chmod (expect: recovers, copies new.txt)"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --resilient -v 2>&1 | E; echo "[exit ${PIPESTATUS[0]}]"
echo "######## R2d: persistent copy error (unreadable local file) WITHOUT --resilient"
linked 79; echo s > "$L/locked.txt"; chmod 000 "$L/locked.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" -v 2>&1 | E; echo "[exit ${PIPESTATUS[0]}]"; chmod 644 "$L/locked.txt"; wd
echo "######## R2e: persistent copy error with --ignore-errors"
linked 80; echo s > "$L/locked.txt"; chmod 000 "$L/locked.txt"; echo ok > "$L/ok.txt"
bs --ignore-errors | G | tail -6; wd; chmod 644 "$L/locked.txt"
echo "--- next run"; bs | G | tail -3
