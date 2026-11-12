#!/bin/bash
# Scenario G: local trash via --backup-dir1
SPIKE=${1:?spike dir}; source "$(dirname "$0")/lib.sh"
sh() { strip | cut -c1-240; }
setup() { linked 12; mkdir "$SPIKE/s12/local/dir/sub"; mkdir "$L/dir2"; echo "sub file" > "$L/dir/sub/s.txt"; echo "dir2 file" > "$L/dir2/d2.txt"; echo "victim" > "$L/victim.txt"; echo "edited-on-remote orig" > "$L/edit.txt"
  rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --create-empty-src-dirs >/dev/null 2>&1; }
echo "################ G1: remote deletes victim.txt + dir/sub/s.txt + whole dir2 ; remote edits edit.txt -> local side effects, TRASH outside local"
setup
rm "$R/victim.txt" "$R/dir/sub/s.txt"; rm -r "$R/dir2"; echo "edited on remote, longer" > "$R/edit.txt"; touch -d '2026-07-01 10:00:00' "$R/edit.txt"
bs --max-delete 80 | short | grep -vE "checking|changes:|Modified" | sh
tree "$L" | sh; echo "--- trash (with mtimes):"; (cd "$T" && find . -type f -printf '%p  mtime=%TY-%Tm-%Td %TH:%TM  ' -exec head -c 30 {} \; -exec echo \;); find "$T" -type d | sed "s|$T||" | sh
echo "################ G2: second run, same TRASH dir: same relative path removed again -> overwritten?"
echo "victim v2" > "$L/victim.txt"; bs >/dev/null   # re-create local, sync up
rm "$R/victim.txt"; bs --max-delete 80 | short | grep -E "Deleted|Moved|backup|STATS|exit" | sh
echo "--- trash content of victim.txt now:"; find "$T" -name 'victim*' -exec sh -c 'echo "$1: $(cat $1)"' _ {} \; | sh
echo "################ G2b: same but with --suffix and --suffix-keep-extension"
echo "victim v3" > "$L/victim.txt"; bs >/dev/null; rm "$R/victim.txt"; bs --max-delete 80 --suffix -$(date +%s) --suffix-keep-extension | short | grep -E "Deleted|Moved|STATS|exit|rror" | sh; tree "$T" | sh
echo "################ G3: TRASH inside the local sync dir"
linked 12; echo v > "$L/victim.txt"; bs >/dev/null; mkdir "$L/.trash"; rm "$R/victim.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --backup-dir1 "$L/.trash" --resilient -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Deleted" | sh; echo "[exit ${PIPESTATUS[0]}]"; tree "$L" | sh
echo "################ G4: TRASH is a path whose parent does not exist"
linked 12; echo v > "$L/victim.txt"; bs >/dev/null; rm "$R/victim.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --backup-dir1 "$SPIKE/s12/nonexistent/deep/trash" --resilient -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Deleted|Moved" | sh; echo "[exit ${PIPESTATUS[0]}]"; find "$SPIKE/s12" -path '*nonexistent*' | sed "s|$SPIKE/||"; tree "$L" | sh
echo "################ G5: TRASH given but sync deletes nothing locally (does it create the dir?), and TRASH = same as remote dir (overlap)"
linked 12; rmtree "$T"; echo x > "$L/new.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --backup-dir1 "$T" --resilient -v 2>&1 | grep -cE "ERROR"; ls -d "$T" 2>&1 | sh
echo "--- TRASH inside the remote (Path2) dir:"
linked 12; echo v > "$L/victim.txt"; bs >/dev/null; rm "$R/victim.txt"; mkdir "$R/.t"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --backup-dir1 "$R/.t" --resilient -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Deleted|Moved" | sh; echo "[exit ${PIPESTATUS[0]}]"
echo "################ G6: TRASH on a different filesystem than local (tmpfs /dev/shm is outside SPIKE, so skipped; same-fs only tested)"
