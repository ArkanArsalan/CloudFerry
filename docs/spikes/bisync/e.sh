#!/bin/bash
# Scenario E: delete guard
SPIKE=${1:?spike dir}; source "$(dirname "$0")/lib.sh"
F='^info \| (- Path|Checking|There was)|notice|error|STATS|\[exit|Safety|delete'
echo "################ E1: 20 files + marker = 21 files per side. Delete 5 local files (5/21 = 23.8%), --max-delete 25"
linked20 11; for i in 01 02 03 04 05; do rm "$L/f$i.txt"; done
bs | grep -E "$F|Deleted" ; cnt
echo "################ E2: delete 6 local files (6/21 = 28.6%)"
linked20 11; for i in 01 02 03 04 05 06; do rm "$L/f$i.txt"; done
bs | grep -E "$F|Deleted"; cnt
echo "--- E2b: next normal run right after the abort (no --force), same state"
bs | grep -E "$F|Deleted"; cnt
echo "--- E2c: workdir files after abort"; ls -la "$W" | sed 's|^|  |'
echo "--- E2d: user restores the files locally (cp from remote) and runs again"
for i in 01 02 03 04 05 06; do cp -p "$R/f$i.txt" "$L/"; done
bs | grep -E "$F|Deleted"; cnt
echo "################ E3: delete 6 local files then run with --force"
linked20 11; for i in 01 02 03 04 05 06; do rm "$L/f$i.txt"; done
bs --force | grep -E "$F|Deleted"; cnt; tree "$T"
echo "################ E4: delete 6 files on REMOTE side (6/21)"
linked20 11; for i in 01 02 03 04 05 06; do rm "$R/f$i.txt"; done
bs | grep -E "$F|Deleted"; cnt
echo "################ E5: units: 1 deletion with --max-delete 4 and --max-delete 0 and --max-delete 5 (is it percent or count?)"
for md in 4 0 5; do linked20 11; rm "$L/f01.txt"; echo "--- max-delete $md (1 of 21 deleted = 4.76%)"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --max-delete $md --resilient --recover -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Deleted|delete" | cut -c1-220; echo "[exit ${PIPESTATUS[0]}]"; cnt; done
echo "################ E6: both sides: 1 file deleted local, many new files remote (denominator?): local deletes 3 of 21, remote adds 100 files, max-delete 10"
linked20 11; for i in 01 02 03; do rm "$L/f$i.txt"; done; for i in $(seq 1 100); do echo n$i > "$R/new$i.txt"; done
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --max-delete 10 -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Deleted|delete|Safety" | cut -c1-220; echo "[exit ${PIPESTATUS[0]}]"; cnt
