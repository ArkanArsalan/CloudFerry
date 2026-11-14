#!/bin/bash
# Q1b: --files-from WITH the marker listed, so check-access passes: what does bisync do with the unlisted files?
SPIKE=${SPIKE:-/tmp/cf-cp-spike}; source "$(dirname "$0")/../bisync/lib.sh"
linked20 2; cnt
echo "edited" > "$L/f01.txt"; printf 'f01.txt\n.cloudferry-marker\n' > $SPIKE/out/ff.txt
echo "== --files-from (f01 + marker), with --max-delete 25 and backup-dir"
raw --check-access --check-filename $MARK --create-empty-src-dirs --max-delete 25 --backup-dir1 $T --files-from $SPIKE/out/ff.txt | short | grep -v "^$" | cut -c1-200 | head -12; cnt
echo "== same, no --max-delete (to see what the guard was protecting)"
linked20 3; echo "edited" > "$L/f01.txt"
raw --check-access --check-filename $MARK --create-empty-src-dirs --backup-dir1 $T --files-from $SPIKE/out/ff.txt | short | cut -c1-200 | head -8; cnt
echo "== then the next full bisync"
raw --check-access --check-filename $MARK --create-empty-src-dirs --max-delete 25 | short | cut -c1-200 | head -8; cnt
