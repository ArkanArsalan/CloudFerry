#!/bin/bash
# Scenario B (part 2): resync --dry-run, resync with --backup-dir2, and "rclone check then rename" pre-step
SPIKE=${1:?spike dir}; source "$(dirname "$0")/lib.sh"
filt() { grep -vE "Setting --ignore|Bisyncing with Comp|lock file renewed|Validating listings|Synching Path|Checking access|Found 1 matching|Resync updating|Set directory mod"; }
echo "################ B-dry: --resync --dry-run (default mode)"
fresh 3; seed_both; mkdir -p "$SPIKE/s3/before"; cp -a "$L" "$R" "$SPIKE/s3/before/"
bs --resync --dry-run | filt
echo "--- exit/ workdir after dry run:"; find "$W" -type f | sed "s|$W/||"
echo "--- local/remote changed by dry-run? (diff -r vs snapshot)"; diff -r "$SPIKE/s3/before/local" "$SPIKE/s3/local" && diff -r "$SPIKE/s3/before/remote" "$SPIKE/s3/remote" && echo "NO CHANGE"
echo "--- then a normal (non-resync) run after the dry-run:"; bs | filt | tail -4
echo "--- dry-run with -vv --use-json-log; unique msg kinds containing NOTICE of would-copy lines:"
fresh 3; seed_both; rc bisync "$L" "$R" --workdir "$W" --resync --resync-mode newer --dry-run --check-access --check-filename "$MARK" -v 2>&1 | grep -E "NOTICE|Would|DRY" | sed 's/\x1b\[[0-9;]*m//g' | cut -c1-200

echo; echo "################ B-bd2: resync newer + --backup-dir1 TRASH --backup-dir2 BK2 (sibling of remote)"
fresh 4; seed_both; mkdir "$SPIKE/s4/bk2"
bs --resync --resync-mode newer --backup-dir2 /proc/self/cwd/s4/bk2 | filt
tree "$SPIKE/s4/local"; tree "$SPIKE/s4/remote"; tree "$SPIKE/s4/trash"; tree "$SPIKE/s4/bk2"
echo; echo "################ B-bd2b: resync path1 + --backup-dir2 only (what about a BK2 inside the remote dir?)"
fresh 5; seed_both; mkdir "$R/.bk"
bs --resync --backup-dir2 "$R/.bk" | filt

echo; echo "################ B-check: detect differing files with rclone check"
fresh 6; seed_both
echo '$ rclone check L R --combined - --exclude '"$MARK"; rc check "$L" "$R" --combined - 2>&1; echo "[exit $?]"
echo '$ rclone check L R --differ - --missing-on-src - --missing-on-dst - --size-only'; rc check "$L" "$R" --differ - --missing-on-src - --missing-on-dst - 2>&1; echo "[exit $?]"
echo; echo "################ B-rename: rename differing local files first, then --resync (path1)"
rc check "$L" "$R" --differ "$SPIKE/out/differ.txt" >/dev/null 2>&1; cat "$SPIKE/out/differ.txt"
while read -r f; do mv "$L/$f" "$L/${f%.txt}.local-before-link.txt"; done < "$SPIKE/out/differ.txt"
bs --resync | filt
tree "$L"; tree "$R"; tree "$T"
bs | filt | tail -3
