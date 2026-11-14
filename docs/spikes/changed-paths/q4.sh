#!/bin/bash
# Q4 Candidate B: per-unit narrowing. 2000 files in 10 folders (200 each). Whole-pair run vs run of only the unit with the change.
D=$(cd "$(dirname "$0")" && pwd); SPIKE=${SPIKE:-/tmp/cf-cp-spike}; source "$D/../bisync/lib.sh"; source "$D/lib2.sh"
fresh 6; marker; W0=$W
for d in $(seq -w 1 10); do mkdir "$L/d$d" "$R/d$d"; echo m > "$L/d$d/$MARK"; echo m > "$R/d$d/$MARK"; for i in $(seq 1 200); do echo "content $d $i" > "$L/d$d/f$i.txt"; done; done
# --- whole-pair state (workdir w0)
printf -- '- *.partial\n+ /.cloudferry-marker\n' > $SPIKE/out/f_whole.txt
FL="--check-access --check-filename $MARK --create-empty-src-dirs --compare size,modtime --max-delete 25 --backup-dir1 $T --resilient --recover --conflict-resolve newer --suffix-keep-extension"
run() { local w=$1 f=$2; shift 2; local t0; t0=$(now); rc bisync "$L" "$R" $FL --workdir "$w" --filters-file "$f" "$@" >$SPIKE/out/r.log 2>&1; local x=$?; echo "exit $x  $(elapsed $t0)  listed: $(sed 's/\x1b\[[0-9;]*m//g' $SPIKE/out/r.log | grep -o 'Listed [0-9]*' | head -1)  $(sed 's/\x1b\[[0-9;]*m//g' $SPIKE/out/r.log | grep -c ' - Path[12] ') change lines"; }
rcopy() { rc rcat /dev/null 2>/dev/null; }
echo "== link whole pair"; run "$W0-whole" $SPIKE/out/f_whole.txt --resync >/dev/null; mkdir -p $W0-whole; run "$W0-whole" $SPIKE/out/f_whole.txt --resync
echo "== whole pair: no-op x3"; for i in 1 2 3; do run $W0-whole $SPIKE/out/f_whole.txt; done
echo "== whole pair: 1 file changed in d03 (x3, new change each time)"; for i in 1 2 3; do echo "e$i" > "$L/d03/f$i.txt"; run $W0-whole $SPIKE/out/f_whole.txt; done
# --- unit state: one workdir + filters per folder
for d in $(seq -w 1 10); do printf -- '- *.partial\n+ /d%s/**\n- **\n' $d > $SPIKE/out/f_d$d.txt; mkdir -p $W0-d$d; done
printf -- '- *.partial\n+ /.cloudferry-marker\n- /*/\n- /*/**\n' > $SPIKE/out/f_root.txt; mkdir -p $W0-root
echo "== link 11 units (root + d01..d10)"; t0=$(now); run $W0-root $SPIKE/out/f_root.txt --resync | tail -1; for d in $(seq -w 1 10); do run $W0-d$d $SPIKE/out/f_d$d.txt --resync >/dev/null; done; echo "link all: $(elapsed $t0)"
echo "== unit no-ops: all 11 serial (cost of a full unit cycle)"; t0=$(now); run $W0-root $SPIKE/out/f_root.txt; for d in $(seq -w 1 10); do run $W0-d$d $SPIKE/out/f_d$d.txt; done | sort | uniq -c | head -3; echo "cycle: $(elapsed $t0)"
echo "== 1 file changed in d03, ONLY unit d03 runs (x3)"; for i in 4 5 6; do echo "e$i" > "$L/d03/f$i.txt"; run $W0-d03 $SPIKE/out/f_d03.txt; done
echo "== correctness: other units still see nothing; remote has the change; full unit cycle clean"
cmp $L/d03/f6.txt $R/d03/f6.txt && echo "d03/f6 identical both sides"; for d in $(seq -w 1 10); do run $W0-d$d $SPIKE/out/f_d$d.txt; done | awk '{print $1,$2}' | sort | uniq -c
echo "== a change in a unit that does NOT run is not lost: edit d07, run only d03, then d07 on the 'poll timer'"
echo "late" > "$L/d07/f1.txt"; run $W0-d03 $SPIKE/out/f_d03.txt; cmp -s $L/d07/f1.txt $R/d07/f1.txt || echo "d07 not yet on remote (expected)"; run $W0-d07 $SPIKE/out/f_d07.txt; cmp $L/d07/f1.txt $R/d07/f1.txt && echo "d07 synced by its own run"
echo "== a file at root while only d03 runs"; echo r > "$L/rootfile.txt"; run $W0-d03 $SPIKE/out/f_d03.txt; [ -e $R/rootfile.txt ] || echo "rootfile not touched by unit run (expected)"; run $W0-root $SPIKE/out/f_root.txt; [ -e $R/rootfile.txt ] && echo "root unit synced it"
