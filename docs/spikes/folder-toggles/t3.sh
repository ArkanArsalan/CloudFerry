#!/bin/bash
# Q3: switch a folder unit off and on
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/../bisync/lib.sh"; source "$DIR/ft.sh"
fr 3; mkmark "$RL" "$RR" "$RL/Work" "$RR/Work"; seed; filt root "${ROOTF[@]}"; cp "$F" $WD/root0.filt; ROOT=$F; filt work "${FOLDF[@]}"; WF=$F
ulink root "$L" "$R" "$ROOT" >/dev/null; ulink work "$L/Work" "$R/Work" "$WF" >/dev/null; echo linked
echo "== switched off; edits while off: L deletes w1, adds wl; R adds wr, edits w2; root file edited"
rm $RL/Work/work1.txt; mk $RL/Work/wl.txt local; mk $RR/Work/wr.txt cloud; echo "R edit" > $RR/Work/work2.txt; echo r2 > $RR/b.txt
unit root "$L" "$R" "$ROOT"; trees | grep -E "Work|b.txt"; trashls
echo "== off, then user deletes the whole local Work folder (to free space); root unit stays quiet"; rm -r $RL/Work
unit root "$L" "$R" "$ROOT"; echo "cloud Work still has: $(ls $RR/Work | tr '\n' ' ')"
echo "== ON with STALE listings, local Work missing"; cp -a $WD/work $WD/work-stale 2>/dev/null
unit work "$L/Work" "$R/Work" "$WF"
echo "== ON with STALE listings, local Work recreated EMPTY (marker only), default guard 25 %"; mkmark $RL/Work
unit work "$L/Work" "$R/Work" "$WF"; echo "cloud Work still has: $(ls $RR/Work | tr '\n' ' ')"
echo "== ON with STALE listings, local Work restored from an old backup (some files differ), guard raised to 90"; mk $RL/Work/work2.txt "L old"; mk $RL/Work/wl.txt local
unit work "$L/Work" "$R/Work" "$WF" --max-delete 90; trees | grep -E "Work|Deleted"
echo "== same situation but FRESH link (listings moved aside): nothing deleted, differing file handled by D-025 rename"
fr 33; mkmark "$RL" "$RR" "$RL/Work" "$RR/Work"; seed; filt work "${FOLDF[@]}"; WF=$F
ulink work "$L/Work" "$R/Work" "$WF" >/dev/null; mv $WD/work $WD/work-old
rm $RL/Work/work1.txt; mk $RL/Work/wl.txt local; mk $RR/Work/wr.txt cloud; echo "R edit" > $RR/Work/work2.txt; echo "L edit" > $RL/Work/work2.txt
mv $RL/Work/work2.txt $RL/Work/work2.local-copy.txt; echo "(renamed differing local file, as D-025/D-030 does)"
ulink work "$L/Work" "$R/Work" "$WF"; trees | grep Work; trashls
