#!/bin/bash
# Scenario D: conflicts
SPIKE=${1:?spike dir}; source "$(dirname "$0")/lib.sh"
edit() { echo "$2" > "$1"; touch -d "$3" "$1"; }
for case in "local-newer" "remote-newer" "identical" "same-mtime-differ" "edit-local-delete-remote" "edit-remote-delete-local"; do
  echo; echo "################ D: $case"
  linked 10
  case $case in
   local-newer)  edit "$L/report.txt" "LOCAL edit" '2026-05-02 10:00:00'; edit "$R/report.txt" "REMOTE edit" '2026-05-01 10:00:00'
                 edit "$L/noext" "LOCAL noext" '2026-05-02 10:00:00'; edit "$R/noext" "REMOTE noext" '2026-05-01 10:00:00'
                 edit "$L/archive.tar.gz" "LOCAL targz" '2026-05-02 10:00:00'; edit "$R/archive.tar.gz" "REMOTE targz" '2026-05-01 10:00:00'
                 edit "$L/.hidden" "LOCAL hidden" '2026-05-02 10:00:00'; edit "$R/.hidden" "REMOTE hidden" '2026-05-01 10:00:00'
                 edit "$L/dir/n.txt" "LOCAL nested" '2026-05-02 10:00:00'; edit "$R/dir/n.txt" "REMOTE nested" '2026-05-01 10:00:00';;
   remote-newer) edit "$L/report.txt" "LOCAL edit" '2026-05-01 10:00:00'; edit "$R/report.txt" "REMOTE edit" '2026-05-02 10:00:00';;
   identical)    edit "$L/report.txt" "SAME NEW" '2026-05-01 10:00:00'; edit "$R/report.txt" "SAME NEW" '2026-05-02 10:00:00'
                 edit "$L/noext" "SAME NEW" '2026-05-01 10:00:00'; cp -p "$L/noext" "$R/noext"
                 echo same > "$L/newboth.txt"; echo same > "$R/newboth.txt"; touch -d '2026-05-01 10:00:00' "$L/newboth.txt"; touch -d '2026-05-03 10:00:00' "$R/newboth.txt";;
   same-mtime-differ) edit "$L/report.txt" "LOCAL edit" '2026-05-01 10:00:00'; edit "$R/report.txt" "REMOTE edit!" '2026-05-01 10:00:00';;
   edit-local-delete-remote) edit "$L/report.txt" "LOCAL edit" '2026-05-02 10:00:00'; rm "$R/report.txt";;
   edit-remote-delete-local) edit "$R/report.txt" "REMOTE edit" '2026-05-02 10:00:00'; rm "$L/report.txt";;
  esac
  bs | short
  trees
done
echo; echo "################ D-repeat: conflict on same file twice (num suffix) + a new file created on both sides with different content"
linked 10
edit "$L/report.txt" "LOCAL edit 1" '2026-05-02 10:00:00'; edit "$R/report.txt" "REMOTE edit 1" '2026-05-01 10:00:00'
echo L > "$L/newboth.txt"; echo RR > "$R/newboth.txt"; touch -d '2026-05-01 10:00:00' "$L/newboth.txt";  touch -d '2026-05-02 10:00:00' "$R/newboth.txt"
bs | short
edit "$L/report.txt" "LOCAL edit 2" '2026-06-02 10:00:00'; edit "$R/report.txt" "REMOTE edit 2" '2026-06-01 10:00:00'
bs | short
trees
echo "--- third run, no changes: do .conflictN files stay stable?"; bs | short; tree "$L"
