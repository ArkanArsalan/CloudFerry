#!/bin/bash
# Q1: what limits a bisync run to given paths? --files-from / --include / filter-change behaviour. Local dirs only.
SPIKE=${SPIKE:-/tmp/cf-cp-spike}; source "$(dirname "$0")/../bisync/lib.sh"
echo "== flags mentioning paths/listing in bisync help"; rc bisync --help | grep -E -- "--(files-from|include|max-age|resync-mode|fast-list|check-sync|recover)" | cut -c1-110
linked20 1; cnt
echo "== plain no-op run"; raw --check-access --check-filename $MARK --create-empty-src-dirs | short
echo "== edit f01 locally, run with --files-from listing only f01.txt (dry-run FIRST: nothing deleted?)"
echo "edited" > "$L/f01.txt"; echo "f01.txt" > $SPIKE/out/ff.txt
raw --check-access --check-filename $MARK --create-empty-src-dirs --files-from $SPIKE/out/ff.txt --dry-run | short; cnt
echo "== real run with --files-from"
raw --check-access --check-filename $MARK --create-empty-src-dirs --files-from $SPIKE/out/ff.txt | short; cnt
echo "== next full bisync (no files-from)"
raw --check-access --check-filename $MARK --create-empty-src-dirs | short; cnt
echo "== --include f01.txt on a fresh edit: filters changed -> resync demanded?"
echo "edited2" > "$L/f02.txt"
raw --check-access --check-filename $MARK --create-empty-src-dirs --include f02.txt | short; cnt
echo "== filters-file changed between runs"
printf -- '+ /f02.txt\n- *\n' > $SPIKE/out/flt.txt
raw --check-access --check-filename $MARK --create-empty-src-dirs --filters-file $SPIKE/out/flt.txt | short; cnt
