#!/bin/bash
# Scenario R4 (review round): modtime precision and resync, backend flags, path length. Usage: ./r4.sh /tmp/new-spike-dir
#  R4a  --resync on identical files whose mtimes differ by less than 1 s (deterministic "out of sync"; the failed run equalises them)
#  R4b  identical new files on both sides in a LINKED pair, mtimes 0.5 ms / 0.5 s / 2 s apart (normal runs are fine)
#  R4c  backend flag (--one-file-system) added after linking changes the state file names: pair looks unlinked
#  R4d  path length: "file name too long" on --resync (exit 1) and on a normal run (exit 7)
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
G() { grep -E "LINK|too many|error \||exit|STATS|Copied|critical|Must|out of sync|Modtime|equal|retryable" | strip | cut -c1-230; }
E() { sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE" | strip | cut -c1-200; }
plus() { awk -v a=1780000000 -v d="$1" 'BEGIN{printf "%.9f", a+d}'; }
echo "######## R4a: --resync with identical content and mtime offsets; marker pair and t*.txt"
fresh 87; echo m > "$L/$MARK"; cp -p "$L/$MARK" "$R/$MARK"
for d in 0.0005 0.001 0.0015 0.002 0.5 0.999 1.0 1.5; do
  echo "same $d" > "$L/t$d.txt"; cp "$L/t$d.txt" "$R/t$d.txt"; touch -d "@1780000000.000000000" "$L/t$d.txt"; touch -d "@$(plus "$d")" "$R/t$d.txt"
done
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs -v 2>&1 | E | grep -E "Modtime|out of sync|NOTICE"
echo "--- mtimes after the failed link (equalised):"
for f in "$SPIKE"/s87/local/t*; do b=$(basename "$f"); echo "$b L=$(stat -c %.9Y "$f") R=$(stat -c %.9Y "$SPIKE/s87/remote/$b")"; done
echo "--- retry --resync (expect success)"; rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs 2>&1 | tail -1 | strip; echo "[exit ${PIPESTATUS[0]}]"
echo "######## R4b: linked pair, identical new content, remote mtime = local + d (normal run)"
for d in 0.0005 0.5 2; do
  linked 88; echo "same new" > "$L/report.txt"; echo "same new" > "$R/report.txt"; touch -d "@1780000000" "$L/report.txt"; touch -d "@$(plus "$d")" "$R/report.txt"
  echo "--- d=$d"; bs | G | tail -4; echo "next run:"; bs | G | tail -2
done
echo "######## R4c: --one-file-system passed after linking without it"
linked 89; echo "--- plain run"; bs | G | tail -2; wd=$(ls "$W" | wc -l); echo "state files: $wd"
echo "--- same run + --one-file-system"; bs --one-file-system | G | tail -3; echo "state files now: $(ls "$W" | wc -l)"
echo "######## R4d: path length (combined Path1+Path2 string length near the ~240 limit)"
for n in 100 115 125; do
  A=$(printf 'a%.0s' $(seq 1 "$n")); mkdir -p "$SPIKE/ln/$A/L" "$SPIKE/ln/$A/R"; echo m > "$SPIKE/ln/$A/L/$MARK"; cp -p "$SPIKE/ln/$A/L/$MARK" "$SPIKE/ln/$A/R/"; mkdir -p "$SPIKE/work/ln$n"
  P1=/proc/self/cwd/ln/$A/L; P2=/proc/self/cwd/ln/$A/R; echo "n=$n combined path chars: $(( ${#P1} + ${#P2} ))"
  rc bisync "$P1" "$P2" --workdir "$SPIKE/work/ln$n" --resync 2>&1 | grep -E "ERROR|too long" | cut -c1-120 | head -2; echo "[resync exit ${PIPESTATUS[0]}]"
done
