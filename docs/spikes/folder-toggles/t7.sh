#!/bin/bash
# Q7: move a file between two units
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/../bisync/lib.sh"; source "$DIR/ft.sh"
fr 7; mkmark "$RL" "$RR" "$RL/Work" "$RR/Work" "$RL/Docs" "$RR/Docs"; seed; filt unit "${FOLDF[@]}"; UF=$F
ulink work "$L/Work" "$R/Work" "$UF" >/dev/null; ulink docs "$L/Docs" "$R/Docs" "$UF" >/dev/null
echo "(units have 3 entries each; the 25 % guard trips on any 1-file delete, so these runs use --max-delete 60: see Q5)"
echo "== LOCAL move Work/work1.txt -> Docs/work1.txt, run Work unit first, then Docs"
mv $RL/Work/work1.txt $RL/Docs/work1.txt
unit work "$L/Work" "$R/Work" "$UF" --max-delete 60; echo "after Work unit, cloud: $(ls $RR/Work | tr '\n' ' ') | $(ls $RR/Docs | tr '\n' ' ')"; unit docs "$L/Docs" "$R/Docs" "$UF"; trashls
echo "== CLOUD move Work/work2.txt -> Docs/work2.txt, run Docs first, then Work"
mv $RR/Work/work2.txt $RR/Docs/work2.txt
unit docs "$L/Docs" "$R/Docs" "$UF"; unit work "$L/Work" "$R/Work" "$UF" --max-delete 60; trashls; trees | grep -E "w[12].txt"
