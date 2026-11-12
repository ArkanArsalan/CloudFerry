#!/bin/bash
# Scenario H (part 4): is the lock renewed during a run that is longer than --max-lock? (min 2m)
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
linked 21; head -c 30000000 /dev/urandom > "$SPIKE/s21/local/big.bin"
ML=$(BASEFLAGS | sed 's/--max-lock 15m/--max-lock 2m/')
( rc_exec bisync "$L" "$R" $ML --bwlimit 150k > "$SPIKE/out/h4-first.log" 2>&1 ) & PID=$!
for t in 30 60 60 60; do sleep $t; echo "t+$t: $(date +%T) lock: $(cat "$W/"*.lck | sed 's/.*TimeRenewed/TimeRenewed/')"; done
echo "second run at $(date +%T):"; rc bisync "$L" "$R" $ML 2>&1 | pretty | grep -E "^(error|notice)|Valid|expired" | strip | cut -c1-200; echo "[second exit ${PIPESTATUS[0]}]"
kill -0 "$PID" 2>/dev/null && kill -TERM "$PID"; wait "$PID"; echo "[first exit $?]" >> "$SPIKE/out/h4-first.log"; tail -2 "$SPIKE/out/h4-first.log" | cut -c1-200
