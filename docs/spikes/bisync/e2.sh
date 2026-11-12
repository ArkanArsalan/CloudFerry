#!/bin/bash
# Scenario E (part 2): missing/empty side, with and without --check-access; default max-delete
SPIKE=${1:?spike dir}; source "$(dirname "$0")/lib.sh"
run() { # label, extra flags
  rc bisync "$L" "$R" --workdir "$W" --resilient --recover -v "$@" 2>&1 | sed 's/\x1b\[[0-9;]*m//g; s|/proc/self/cwd/s11/||g' | grep -E "ERROR|NOTICE|Deleted|Safety|empty|Empty" | cut -c1-230; echo "[exit ${PIPESTATUS[0]}]"; cnt; }
echo "################ default --max-delete (not given): delete 11 of 21 locally (52%) then 10 (47.6%)"
for n in 11 10; do linked20 11; for i in $(seq -w 1 $n); do rm "$L/f$i.txt"; done; echo "--- deleted $n"; run --check-access --check-filename "$MARK"; done
echo "################ E7: LOCAL dir emptied (all files deleted, incl. marker), --check-access, max-delete 25"
linked20 11; find "$L" -type f -delete; run --check-access --check-filename "$MARK" --max-delete 25
echo "--- E7b: same, WITHOUT --check-access, max-delete 25"
linked20 11; find "$L" -type f -delete; run --max-delete 25
echo "--- E7c: same, without check-access, without max-delete flag"
linked20 11; find "$L" -type f -delete; run
echo "################ E8: LOCAL dir missing entirely (rmdir), with --check-access, then without"
linked20 11; rmtree "$SPIKE/s11/local"; run --check-access --check-filename "$MARK" --max-delete 25
echo "--- E8b: without check-access"; linked20 11; rmtree "$SPIKE/s11/local"; run --max-delete 25
echo "--- E8c: local replaced by an empty dir but marker file recreated by mistake (e.g. user restored it)"
linked20 11; find "$L" -type f -delete; echo marker > "$L/$MARK"; run --check-access --check-filename "$MARK" --max-delete 25
echo "################ E9: REMOTE dir missing / empty (broken login simulation)"
linked20 11; rmtree "$SPIKE/s11/remote"; run --check-access --check-filename "$MARK" --max-delete 25
echo "--- E9b: remote emptied, with check-access"; linked20 11; find "$R" -type f -delete; run --check-access --check-filename "$MARK" --max-delete 25
echo "--- E9c: remote emptied, without check-access, max-delete 25"; linked20 11; find "$R" -type f -delete; run --max-delete 25
echo "--- E9d: remote missing, without check-access"; linked20 11; rmtree "$SPIKE/s11/remote"; run --max-delete 25
echo "--- E9e: after E9d, recreate remote dir empty and run again w/o check-access (what happens next?)"; mkdir "$R"; run --max-delete 25
echo "################ E10: after a max-delete abort, change nothing and run with --resync? (not recommended; just to see) skipped"
