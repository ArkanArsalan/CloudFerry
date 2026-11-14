#!/bin/bash
# Q2 Candidate A: side-channel copyto of a changed file, then the normal (D-024) bisync. 200 files in 10 folders.
D=$(cd "$(dirname "$0")" && pwd); SPIKE=${SPIKE:-/tmp/cf-cp-spike}; source "$D/../bisync/lib.sh"; source "$D/lib2.sh"
echo "##### A1: local edit, copyto to remote (mtime kept by rclone), then full bisync"
big 4 10 20; echo "link done"; cnt
echo "-- baseline no-op"; full
echo "edited A1" > "$L/d03/f5.txt"
t0=$(now); rc copyto "$L/d03/f5.txt" "$R/d03/f5.txt" --no-traverse 2>&1 | tail -2; echo "copyto: $(elapsed $t0)"
echo "-- bisync after copyto"; full
echo "-- bisync again (FR-13 b)"; full; cnt; cmp "$L/d03/f5.txt" "$R/d03/f5.txt" && echo "same content"
echo; echo "##### A2: copyto of a NEW file, then bisync"
echo "brand new" > "$L/d04/new.txt"; rc copyto "$L/d04/new.txt" "$R/d04/new.txt" --no-traverse; full; full
echo; echo "##### A3: concurrent remote edit of the same file (older mtime than the local edit), then copyto"
echo "REMOTE edit" > "$R/d05/f1.txt"; touch -d '2020-01-01' "$R/d05/f1.txt"
echo "LOCAL edit" > "$L/d05/f1.txt"
rc copyto "$L/d05/f1.txt" "$R/d05/f1.txt" --no-traverse; echo "-- remote content now: $(cat $R/d05/f1.txt)"; full
echo "-- anywhere a copy of the REMOTE edit?"; grep -rl "REMOTE edit" "$S" || echo "NO: remote edit lost, no conflict copy"
echo; echo "##### A3b: same, but with plain bisync (no copyto) for reference"
echo "REMOTE edit" > "$R/d06/f1.txt"; touch -d '2020-01-01' "$R/d06/f1.txt"; echo "LOCAL edit" > "$L/d06/f1.txt"; full
grep -rl "REMOTE edit" "$S" | sed "s|$S/||"
echo; echo "##### A4: copyto --immutable / --ignore-existing as a guard (existing remote file)"
echo "x" > "$L/d07/f1.txt"; rc copyto "$L/d07/f1.txt" "$R/d07/f1.txt" --immutable 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | tail -3; echo "[exit $?]"; full
