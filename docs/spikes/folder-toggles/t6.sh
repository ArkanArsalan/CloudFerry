#!/bin/bash
# Q6: detecting and linking new top-level folders
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/../bisync/lib.sh"; source "$DIR/ft.sh"
fr 6; mkmark "$RL" "$RR"; seed; filt root "${ROOTF[@]}"; ROOT=$F; filt unit "${FOLDF[@]}"; UF=$F
echo "== detection: new cloud folder Cloud1, new local folder Loc1 (also dot-folder, folder with space)"
mk $RR/Cloud1/c.txt; mk "$RL/Loc1/l.txt"; mk "$RL/My Folder/m.txt"; mkdir $RL/.hid
echo "cloud:"; rc lsf --dirs-only "$R"; echo "local:"; rc lsf --dirs-only "$L"
echo "== Loc1 only local: link as a unit"
mkdir $RR/Loc1; mkmark $RL/Loc1 $RR/Loc1; ulink loc1 "$L/Loc1" "$R/Loc1" "$UF"; trees | grep -E "Loc1"
echo "== Cloud1 only in cloud: link as a unit"
mkdir $RL/Cloud1; mkmark $RL/Cloud1 $RR/Cloud1; ulink cloud1 "$L/Cloud1" "$R/Cloud1" "$UF"; trees | grep -E "Cloud1"
echo "== same new folder on both sides with a differing file and unique files (Both)"
mk $RL/Both/same.txt "L version"; mk $RR/Both/same.txt "R version longer"; mk $RL/Both/lonly.txt; mk $RR/Both/ronly.txt
mkmark $RL/Both $RR/Both; mv $RL/Both/same.txt $RL/Both/same.local-copy.txt
ulink both "$L/Both" "$R/Both" "$UF"; trees | grep Both
echo "== root unit meanwhile ignores all of them"; unit root "$L" "$R" "$ROOT" --resync --resync-mode path2 >/dev/null; unit root "$L" "$R" "$ROOT"
