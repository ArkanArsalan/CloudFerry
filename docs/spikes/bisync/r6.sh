#!/bin/bash
# Scenario R6 (review round): a mount point inside the sync folder. Usage: ./r6.sh /tmp/new-spike-dir
# Needs `unshare -rm` (a private mount namespace); the tmpfs mounts are invisible outside it. Skips cleanly otherwise.
#  R6a  link WITHOUT --one-file-system, then the inner mount disappears: its files look deleted and are deleted on the other side
#  R6b  link without it, normal run WITH --one-file-system: state names change (exit 7)
#  R6c  link WITH --one-file-system: a file on the other side under the mount path is downloaded into the mount, then deleted
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
need_ns "$@"
G() { grep -E "too many|Safety|error \||exit|STATS|Deleted|Copied|File was|File is new" | strip | cut -c1-200; }
seed20() { for i in $(seq -w 1 20); do echo "c$i" > "$L/f$i.txt"; done; }
mkinner() { fresh "$1"; marker; seed20; mkdir "$SPIKE/s$1/local/inner"; nsmount "$SPIKE/s$1/local/inner"; for i in 1 2 3; do echo "m$i" > "$SPIKE/s$1/local/inner/m$i.txt"; done; }
LINK() { rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs "$@" 2>&1 | pretty | G; }
echo "######## R6a: link without --one-file-system, then the mount disappears (24 entries, 3 files under the guard)"
mkinner 91; LINK; umount "$SPIKE/s91/local/inner"
echo "--- normal run, inner is now an empty directory"; bs | G; echo "remote inner:"; ls "$SPIKE/s91/remote/inner"
echo "######## R6b: normal run with --one-file-system after a link without it (mount still present)"
mkinner 92; LINK; bs --one-file-system | G; echo "remote inner:"; ls "$SPIKE/s92/remote/inner" | tr '\n' ' '; echo
echo "######## R6c: link WITH --one-file-system; cloud then gets inner/r.txt"
mkinner 93; LINK --one-file-system; echo "remote after link:"; (cd "$SPIKE/s93/remote" && find . | sort | tr '\n' ' '); echo
mkdir -p "$SPIKE/s93/remote/inner"; echo "from cloud" > "$SPIKE/s93/remote/inner/r.txt"
echo "--- run 1 (--one-file-system)"; bs --one-file-system | G; echo "local inner (the mount):"; ls "$SPIKE/s93/local/inner" | tr '\n' ' '; echo
echo "--- run 2 (--one-file-system)"; bs --one-file-system | G; echo "remote inner:"; ls "$SPIKE/s93/remote/inner" 2>&1 | tr '\n' ' '; echo
