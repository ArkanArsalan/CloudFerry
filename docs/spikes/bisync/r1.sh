#!/bin/bash
# Scenario R1 (review round): delete guard details. Usage: ./r1.sh /tmp/new-spike-dir
#  R1a  denominator counts listing entries: files + marker + directories (with --create-empty-src-dirs)
#  R1b  boundary: the guard trips only when strictly greater (1 of 4 = 25 % passes with --max-delete 25)
#  R1c  --max-delete 100 switches the guard off
#  R1d  RCLONE_FORCE in the environment switches the guard off even with --max-delete 25 on the command line;
#       RCLONE_MAX_DELETE: command line wins when given; without the flag see the 15-of-21 case
#  R1e  only the marker left on one side: bisync does not refuse, only the guard stops it
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
G() { grep -E "too many|Safety|exit|STATS|Deleted|Copied|Moved|Empty|empty" | strip | cut -c1-220; }
mk4x5() { fresh "$1"; marker; for d in a b c e; do mkdir "$L/$d"; for i in 1 2 3 4 5; do echo "$d$i" > "$L/$d/f$i"; done; done; }
echo "######## R1a: 4 dirs x 5 files + marker = 21 files (+4 dirs with --create-empty-src-dirs). Delete dir a (5 files) and b/f1 = 6 files"
mk4x5 70
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs >/dev/null 2>&1 || echo LINKFAIL
rmtree "$SPIKE/s70/local/a"; rm "$L/b/f1"; bs | G
echo "--- same tree, link and run WITHOUT --create-empty-src-dirs (expect 6 of 21)"
mk4x5 71
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" >/dev/null 2>&1 || echo LINKFAIL
rmtree "$SPIKE/s71/local/a"; rm "$L/b/f1"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --max-delete 25 -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | G; echo "[exit ${PIPESTATUS[0]}]"
echo "######## R1b: 3 files + marker = 4 entries; delete 1 (25 %), --max-delete 25"
fresh 72; marker; for i in 1 2 3; do echo "$i" > "$L/f$i"; done
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" >/dev/null 2>&1 || echo LINKFAIL
rm "$L/f1"; bs | G
echo "######## R1c: --max-delete 100, delete all 20 files (marker stays)"
linked20 73; for i in $(seq -w 1 20); do rm "$L/f$i.txt"; done; bs --max-delete 100 | G | tail -4; cnt
echo "######## R1d: environment variables, 10 of 21 files deleted, --max-delete 25 on the command line"
for envv in RCLONE_FORCE=true RCLONE_MAX_DELETE=100 NONE=x; do
  linked20 74; BASE=(--workdir "$W" --check-access --check-filename "$MARK" --max-delete 25 -v)
  for i in $(seq -w 1 10); do rm "$L/f$i.txt"; done
  echo "--- environment: $envv"; rc_env "$envv" rclone bisync "$L" "$R" "${BASE[@]}" 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | G | tail -3; echo "[exit ${PIPESTATUS[0]}]"; cnt
done
echo "--- RCLONE_MAX_DELETE=100 with NO --max-delete flag, 15 of 21 deleted (71 %, above the default 50 %): does the env var disable the guard?"
for envv in RCLONE_MAX_DELETE=100 NONE=x; do
  linked20 74; for i in $(seq -w 1 15); do rm "$L/f$i.txt"; done
  echo "--- environment: $envv"; rc_env "$envv" rclone bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | G | tail -3; echo "[exit ${PIPESTATUS[0]}]"; cnt
done
echo "######## R1e: local emptied except the marker (20 of 21 deleted), --max-delete 25"
linked20 75; for i in $(seq -w 1 20); do rm "$L/f$i.txt"; done; bs | G | tail -3
