#!/bin/bash
# Scenario R5 (review round): trash on another filesystem, trash filesystem full, symlinked trash. Usage: ./r5.sh /tmp/new-spike-dir
# Needs `unshare -rm` (a private mount namespace); the tmpfs mounts below are invisible outside it. Skips cleanly otherwise.
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
need_ns "$@"
G() { grep -E "too many|Safety|error \||exit|STATS|Deleted|Copied|Moved|backup|conflict|out of sync" | strip | cut -c1-200; }
echo "######## R5a: trash dir on a different filesystem (tmpfs)"
linked 90; echo victim > "$L/victim.txt"; echo e > "$L/edit.txt"; bs >/dev/null; nsmount "$SPIKE/s90/trash"
rm "$R/victim.txt"; echo "remote edit" > "$R/edit.txt"; touch -d '2027-01-01' "$R/edit.txt"
bs --max-delete 80 | G; echo "trash:"; find "$SPIKE/s90/trash" -type f -exec sh -c 'echo "$1: $(cat "$1")"' _ {} \; | strip; echo "local:"; ls "$SPIKE/s90/local" | tr '\n' ' '; echo
echo "######## R5b: trash filesystem full (tmpfs size=4k), a 100 kB file deleted on the cloud side"
umount "$SPIKE/s90/trash"; head -c 100000 /dev/urandom > "$L/bigvictim.bin"; bs >/dev/null; nsmount -o size=4k "$SPIKE/s90/trash"; rm "$R/bigvictim.bin"
bs --max-delete 80 | G | sort -u | head -14; echo "local still has bigvictim? $(ls "$SPIKE/s90/local" | grep -c bigvictim)"; ls -la "$SPIKE/s90/trash"
echo "--- run again after the failure (needs resync?)"; bs | G | tail -3
