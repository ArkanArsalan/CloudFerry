#!/bin/bash
# Q5: other flags on a linked pair (200 files). For each: one local edit, run with the flag, then a plain D-024 run must be a no-op.
D=$(cd "$(dirname "$0")" && pwd); SPIKE=${SPIKE:-/tmp/cf-cp-spike}; source "$D/../bisync/lib.sh"; source "$D/lib2.sh"
try() { local name=$1; shift; big 7 10 20; full >/dev/null; echo "edit" > "$L/d02/f3.txt"; echo "### $name"
  rc bisync "$L" "$R" $(RECFLAGS) --filters-file "$(FILT)" "$@" 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | pretty | grep -E "Safety|critical|Must run|Failed|too many|changes:|deleted|WARNING|Copied|Unsupported|not supported|flag" | cut -c1-150 | head -5; echo "[exit ${PIPESTATUS[0]}]"
  echo "-- next plain run:"; HEADN=3 full | grep -E "No changes|exit|critical|Safety"; cnt; }
try "--fast-list" --fast-list
try "--no-traverse" --no-traverse
try "--ignore-listing-checksum" --ignore-listing-checksum
try "--check-sync=false (D-024: never)" --check-sync=false
try "--max-age 1m (listing filter; D-024: never)" --max-age 1m
try "--max-depth 2" --max-depth 2
echo "### --max-age 1m when the files are OLD (the real case)"
big 7 10 20; touch -d '2024-01-01' "$L"/d*/f*.txt "$R"/d*/f*.txt; full >/dev/null; echo "edit" > "$L/d02/f3.txt"
rc bisync "$L" "$R" $(RECFLAGS) --filters-file "$(FILT)" --max-age 1m 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | pretty | grep -E "Safety|critical|Must run|Failed|too many|changes:|Copied" | cut -c1-150 | head -5
echo "-- next plain run:"; HEADN=14 full | grep -E "No changes|exit|critical|Safety|changes:|deleted|Copied"; cnt
