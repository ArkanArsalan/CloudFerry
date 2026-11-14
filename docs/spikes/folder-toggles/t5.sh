#!/bin/bash
# Q5: --max-delete per unit vs whole pair
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/../bisync/lib.sh"; source "$DIR/ft.sh"
fr 5; mkmark "$RL" "$RR" "$RL/Small" "$RR/Small"; for i in 1 2 3 4; do mk $RL/Small/s$i.txt; mk $RR/Small/s$i.txt; done
for d in Big; do for i in $(seq 1 196); do mk $RL/$d/b$i.txt; mk $RR/$d/b$i.txt; done; done
printf '%s\n' "- *.partial" > $WD/u.filt
echo "== whole pair (1 filter, 200 files): delete 3 files of Small"; mkdir -p $WD/whole
rc bisync "$L" "$R" $(W=$WD/whole T=$T/x0 RECFLAGS) --filters-file $WD/u.filt --resync >/dev/null 2>&1; mkdir $T/x1
rm $RL/Small/s1.txt $RL/Small/s2.txt $RL/Small/s3.txt
rc bisync "$L" "$R" $(W=$WD/whole T=$T/x1 RECFLAGS) --filters-file $WD/u.filt 2>&1 | pretty | short; echo "files on R/Small: $(ls $RR/Small | wc -l)"
echo "== restore, per-unit (25 %): Small unit"; for i in 1 2 3; do cp -p $RR/Small/s$i.txt $RL/Small/ 2>/dev/null || mk $RL/Small/s$i.txt; done; ls $RR/Small | tr '\n' ' '; echo
rm -r $WD/whole; ulink small "$L/Small" "$R/Small" "$WD/u.filt" >/dev/null
rm $RL/Small/s1.txt $RL/Small/s2.txt $RL/Small/s3.txt
unit small "$L/Small" "$R/Small" "$WD/u.filt"; echo "files on R/Small: $(ls $RR/Small | wc -l)"
echo "== 1 of 4 in the unit (1/5 entries with marker = 20 %)"; for i in 1 2 3; do mk $RL/Small/s$i.txt; done; rm -r $WD/small; ulink small "$L/Small" "$R/Small" "$WD/u.filt" >/dev/null; rm $RL/Small/s1.txt
unit small "$L/Small" "$R/Small" "$WD/u.filt"
echo "== unit folder deleted entirely on one side"; rm -r $RL/Small; unit small "$L/Small" "$R/Small" "$WD/u.filt"
