#!/bin/bash
# Scenario H (part 3): two bisyncs on the same pair at the same time
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
linked 20; head -c 40000000 /dev/urandom > "$SPIKE/s20/local/big.bin"; echo new > "$SPIKE/s20/local/new.txt"
( rc bisync "$L" "$R" $(BASEFLAGS) --bwlimit 8M > "$SPIKE/out/h3-first.log" 2>&1; echo "[first exit $?]" >> "$SPIKE/out/h3-first.log" ) &
sleep 2
echo "second run while the first is active:"; rc bisync "$L" "$R" $(BASEFLAGS) 2>&1 | pretty | grep -E "^(error|notice)|ock" | strip | cut -c1-300; echo "[second exit ${PIPESTATUS[0]}]"
echo "lock file while first runs:"; cat "$W/"*.lck; echo
wait; tail -1 "$SPIKE/out/h3-first.log"; ls "$SPIKE/s20/remote" | tr '\n' ' '; echo; ls "$W" | tr '\n' ' '; echo
echo "third run:"; rc bisync "$L" "$R" $(BASEFLAGS) 2>&1 | pretty | grep -E "^(error|notice)|STATS"; echo "[exit ${PIPESTATUS[0]}]"
echo "### same pair with DIFFERENT workdirs concurrently (what if two processes use different state dirs?) not tested"
