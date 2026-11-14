#!/bin/bash
# Q1: root-files unit with a fixed filter; top-level folders come and go without "filters changed"
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/../bisync/lib.sh"; source "$DIR/ft.sh"
fr 1; mkmark "$RL" "$RR"; seed; for i in 1 2 3 4 5 6 7 8; do mk $RL/r$i.txt; mk $RR/r$i.txt; done; filt root "${ROOTF[@]}"; echo "filters:"; cat "$F"
ulink root "$L" "$R" "$F"
echo "== later: new top-level folders on both sides, Docs removed locally, subdir edits, root edits"
mk $RL/NewLocal/x.txt; mk $RR/NewCloud/y.txt; mkdir $RL/EmptyDir; rm -r $RL/Docs; echo edit > $RL/Work/w1.txt
rm $RL/a.txt; mk $RR/c.txt "from cloud"; mk $RL/d.txt "from local"
unit root "$L" "$R" "$F"
trees
echo "== stale partial file and md5 check"; ls $WD/root | grep -i filt
