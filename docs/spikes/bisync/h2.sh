#!/bin/bash
# Scenario H (part 2): what happens on the run after an interruption. usage: h2.sh SPIKE SIGNAL VARIANT
#  VARIANT: base  (baseline flags: --resilient --recover --max-lock 15m)
#           nolock (baseline but without --max-lock)
#           plain  (no --resilient, no --recover)
#           expire (baseline, but lock file edited to be expired first)
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?}; SIG=${2:?}; VAR=${3:?}; source "$DIR/lib.sh"
"$DIR/h1.sh" "$SPIKE" "$SIG" > "$SPIKE/out/h1-$SIG.txt" 2>&1
sed -n 1,4p "$SPIKE/out/h1-$SIG.txt"
L=/proc/self/cwd/s13/local; R=/proc/self/cwd/s13/remote; T=/proc/self/cwd/s13/trash; W="$SPIKE/work/s13"
echo "--- remote after interruption:"; ls "$SPIKE/s13/remote" | tr '\n' ' '; echo; grep -h "exit" "$SPIKE/out/h-run1.log"
sed 's/\x1b\[[0-9;]*m//g' "$SPIKE/out/h-run1.log" | grep -E "Interrupt|signal|Terminat|Stopping|Failed|ERROR|NOTICE|lock" | cut -c1-220 | head
case $VAR in
 expire) for f in $W/*.lck; do python3 -I - "$f" <<'PY'
import json,sys
p=sys.argv[1]; d=json.load(open(p)); d["TimeExpires"]="2020-01-01T00:00:00+07:00"; json.dump(d,open(p,"w"))
PY
 done ;;
esac
echo "################ second run: variant $VAR"
case $VAR in
 plain)  CMD="--workdir $W --check-access --check-filename $MARK --backup-dir1 $T --create-empty-src-dirs --use-json-log -v" ;;
 nolock) CMD="$(BASEFLAGS | sed 's/--max-lock 15m//')" ;;
 *)      CMD="$(BASEFLAGS)" ;;
esac
rc bisync "$L" "$R" $CMD 2>&1 | pretty | grep -vE "Setting --ignore|Comparison|checking for diffs|changes:|Modified|Validating|Synching" | cut -c1-260; echo "[exit ${PIPESTATUS[0]}]"
echo "--- local/remote files:"; ls -la "$SPIKE/s13/local" "$SPIKE/s13/remote" | grep -vE "^total|^d" | awk '{print $5, $9}' | tr '\n' ';'; echo
echo "--- workdir:"; ls "$W"
echo "--- third run (baseline):"; rc bisync "$L" "$R" $(BASEFLAGS) 2>&1 | pretty | grep -E "error|notice|STATS|Bisync" | cut -c1-200; echo "[exit ${PIPESTATUS[0]}]"
