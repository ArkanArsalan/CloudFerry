#!/bin/bash
# Scenario H (part 5): stale lock when --max-lock is NOT passed; removing the lock by hand after checking the PID
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
linked 28; NOLOCK=$(BASEFLAGS | sed 's/--max-lock 15m//'); head -c 60000000 /dev/urandom > "$SPIKE/s28/local/big.bin"; echo s > "$SPIKE/s28/local/small.txt"
( rc_exec bisync "$L" "$R" $NOLOCK --bwlimit 8M > "$SPIKE/out/h5.log" 2>&1 ) & PID=$!
sleep 3; kill -9 "$PID"; wait "$PID"
echo "lock after SIGKILL (no --max-lock):"; cat "$W/"*.lck; echo; echo "pid alive? $(kill -0 "$PID" 2>/dev/null && echo yes || echo no)"
echo "--- rerun without --max-lock:"; rc bisync "$L" "$R" $NOLOCK 2>&1 | pretty | grep -E "^(error|notice)|ock" | strip | cut -c1-220; echo "[exit ${PIPESTATUS[0]}]"
echo "--- after removing the lock file by hand (pid verified dead), rerun with baseline-minus-max-lock:"
rm -f "$W/"*.lck; rc bisync "$L" "$R" $NOLOCK 2>&1 | pretty | grep -E "^(error|notice)|Copied|STATS" | cut -c1-200; echo "[exit ${PIPESTATUS[0]}]"
echo "remote:"; ls -l "$SPIKE/s28/remote" | awk '{print $5,$9}' | tr '\n' ';'; echo
echo "--- leftover .partial files on remote after SIGKILL + recovery run? (none above means cleaned)"; find "$SPIKE/s28/remote" -name '*.partial'
