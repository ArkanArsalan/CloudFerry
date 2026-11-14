#!/bin/bash
# Q2: where must the --check-access marker live for a folder unit
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/../bisync/lib.sh"; source "$DIR/ft.sh"
fr 2; mkmark "$RL" "$RR"; seed; filt work "${FOLDF[@]}"
echo "== A: marker only in the pair root, unit L/Work <-> R/Work"
ulink work "$L/Work" "$R/Work" "$F"
echo "== B: marker in Work on one side only"; mkmark $RL/Work
ulink work "$L/Work" "$R/Work" "$F"
echo "== C: marker in Work on both sides (link, then a normal run)"; mkmark $RR/Work
ulink work "$L/Work" "$R/Work" "$F"; mk $RL/Work/new.txt; unit work "$L/Work" "$R/Work" "$F"
echo "== D: marker later deleted on one side of the unit (normal run)"; rm $RR/Work/$MARK; unit work "$L/Work" "$R/Work" "$F"
echo "== E: does the root unit see the Work marker? (root filter)"; filt root "${ROOTF[@]}"; ulink root "$L" "$R" "$F"; trees | grep -c cloudferry-marker
