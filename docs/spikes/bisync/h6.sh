#!/bin/bash
# Scenario H (part 6): what happens to the *.partial left by SIGKILL when the file is no longer there / on later runs
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
linked 29; head -c 60000000 /dev/urandom > "$SPIKE/s29/local/big.bin"
( rc_exec bisync "$L" "$R" $(BASEFLAGS) --bwlimit 8M > "$SPIKE/out/h6.log" 2>&1 ) & PID=$!
sleep 3; kill -9 "$PID"; wait "$PID"; rm -f "$W/"*.lck
echo "remote right after SIGKILL:"; ls -l "$SPIKE/s29/remote" | awk '{print $5,$9}' | tr '\n' ';'; echo
rm "$SPIKE/s29/local/big.bin"   # user deleted the file before the next sync
echo "--- recovery run (file gone locally):"; rc bisync "$L" "$R" $(BASEFLAGS) 2>&1 | pretty | grep -E "^(error|notice)|Copied|Deleted|STATS|partial" | cut -c1-200; echo "[exit ${PIPESTATUS[0]}]"
echo "remote after:"; ls -l "$SPIKE/s29/remote" | awk '{print $5,$9}' | tr '\n' ';'; echo "; local:"; ls "$SPIKE/s29/local" | tr '\n' ' '; echo
echo "--- another run:"; rc bisync "$L" "$R" $(BASEFLAGS) 2>&1 | pretty | grep -E "^(error|notice)|Copied|Deleted|STATS" | cut -c1-200; echo "remote:"; ls "$SPIKE/s29/remote" | tr '\n' ' '; echo
