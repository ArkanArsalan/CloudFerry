#!/bin/bash
# Helpers for the folder-toggle spike (T-0.2.10). Source AFTER ../bisync/lib.sh. Local dirs only, never a remote name.
# fr N: fresh scenario N; RL/RR/RT are the real paths (for mkdir/echo), L/R/T the /proc/self/cwd paths given to rclone.
fr() { N=$1; fresh "$1"; RL=$SPIKE/s$1/local; RR=$SPIKE/s$1/remote; RT=$SPIKE/s$1/trash; WD=$SPIKE/work/s$1; }
# filt NAME LINES...: write a filters file, print its path in $F
filt() { F=$WD/$1.filt; shift; printf '%s\n' "$@" > "$F"; }
ROOTF=("- *.partial" "- /*/" "- /*/**")     # root-files unit: files directly in the pair root only
FOLDF=("- *.partial")                       # folder unit: pair ignore rules, relative to the unit folder
# unit NAME LPATH RPATH FILTERS [extra flags]: one bisync run of one unit with our full D-024 invocation, own workdir, fresh trash run dir
unit() { local n=$1 l=$2 r=$3 f=$4; shift 4; local w=$WD/$n t=$T/$n-$(date +%s%N)
  mkdir -p "$w"; mkdir "$t"
  echo "\$ [$n] bisync $(basename "$l") $(basename "$r") $*"
  rc bisync "$l" "$r" $(W=$w T=$t RECFLAGS) --filters-file "$f" "$@" 2>&1 | pretty | short | grep -v '^info | $'; echo "[exit ${PIPESTATUS[0]}]"; }
# ulink NAME LPATH RPATH FILTERS: D-025 minus the rename step: check --combined, then resync path2
ulink() { echo "\$ [$1] check --combined"; rc check "$2" "$3" --filter-from "$4" --combined - 2>/dev/null | sort
  unit "$1" "$2" "$3" "$4" --resync --resync-mode path2; }
mk() { mkdir -p "$(dirname "$1")"; echo "${2:-x}" > "$1"; touch -d '2026-01-01 10:00:00' "$1"; }
mkmark() { local d; for d in "$@"; do mkdir -p "$d"; echo marker > "$d/$MARK"; touch -d '2026-01-01 10:00:00' "$d/$MARK"; done; }
trashls() { echo "--- trash"; (cd "$RT" && find . -type f | sort); }
# seed: both sides identical, root files a,b and folders Work (w1,w2), Docs (d1,d2)
seed() { for s in "$RL" "$RR"; do for f in a b; do mk $s/$f.txt "root $f"; done; for d in Work Docs; do for i in 1 2; do mk $s/$d/${d,}$i.txt "$d $i"; done; done; done; }
