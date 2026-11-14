#!/bin/bash
# Q4: migrate a clean whole-pair state to units, 200 files in 5 folders
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/../bisync/lib.sh"; source "$DIR/ft.sh"
fr 4; mkmark "$RL"; for d in F1 F2 F3 F4 F5; do for i in $(seq 1 40); do mk $RL/$d/f$i.txt "$d $i"; done; done; mk $RL/r1.txt; mk $RL/r2.txt
WHOLE=(--filters-file "$WD/whole.filt"); printf '%s\n' "- *.partial" > $WD/whole.filt
mkdir -p $WD/whole; cp $RL/$MARK $RR/ 
echo "== whole-pair link and one clean sync"
s=$(date +%s.%N); rc bisync "$L" "$R" $(W=$WD/whole T=$T/w0 RECFLAGS) "${WHOLE[@]}" --resync --resync-mode path2 >/dev/null 2>&1; mkdir $T/w1; rc bisync "$L" "$R" $(W=$WD/whole T=$T/w1 RECFLAGS) "${WHOLE[@]}" 2>&1 | pretty | short; e=$(date +%s.%N); echo "whole-pair link+sync: $(echo "$e - $s" | bc) s"
mkdir $T/w2; s=$(date +%s.%N); rc bisync "$L" "$R" $(W=$WD/whole T=$T/w2 RECFLAGS) "${WHOLE[@]}" >/dev/null 2>&1; e=$(date +%s.%N); echo "whole-pair no-op sync: $(echo "$e - $s" | bc) s"
before=$( (cd $RL; find . -type f ! -name .cloudferry-marker -printf '%p %s %T@\n' | sort; cd $RR; find . -type f ! -name .cloudferry-marker -printf '%p %s %T@\n' | sort) | md5sum)
mv $WD/whole $WD/whole-retired
echo "== link units right after the clean sync"
filt root "${ROOTF[@]}"; RF=$F; filt unit "${FOLDF[@]}"; UF=$F
s=$(date +%s.%N)
ulink root "$L" "$R" "$RF" | tee $WD/o.txt
for d in F1 F2 F3 F4 F5; do mkmark $RL/$d $RR/$d; ulink $d "$L/$d" "$R/$d" "$UF" 2>&1 | tee -a $WD/o.txt | grep -E "exit|^[+*-] "; done
e=$(date +%s.%N); echo "link 6 units: $(echo "$e - $s" | bc) s"
echo "copy/delete lines in all unit links:"; grep -ciE "copied|deleted|Queue (copy|delete)" $WD/o.txt
after=$( (cd $RL; find . -type f ! -name .cloudferry-marker -printf '%p %s %T@\n' | sort; cd $RR; find . -type f ! -name .cloudferry-marker -printf '%p %s %T@\n' | sort) | md5sum); [ "$before" = "$after" ] && echo "SIDES UNCHANGED (names, sizes, mtimes)" || echo "SIDES CHANGED"
echo "trash files: $(find $RT -type f | wc -l)"
echo "== one normal no-op run of all 6 units"
s=$(date +%s.%N); unit root "$L" "$R" "$RF" >/dev/null; for d in F1 F2 F3 F4 F5; do unit $d "$L/$d" "$R/$d" "$UF" >/dev/null; done; e=$(date +%s.%N); echo "6 no-op units: $(echo "$e - $s" | bc) s"
