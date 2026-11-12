#!/bin/bash
# Scenario J: JSON log samples
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
OUT="$SPIKE/out/J"; mkdir -p "$OUT"
linked 22
echo base > "$L/c.txt"; touch -d '2026-01-01' "$L/c.txt"; echo del > "$L/del.txt"; echo base > "$R/ignore"; rm "$R/ignore"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" >/dev/null 2>&1
echo "L edit" > "$L/c.txt"; touch -d '2026-05-02' "$L/c.txt"; echo "R edit" > "$R/c.txt"; touch -d '2026-05-01' "$R/c.txt"   # conflict
rm "$L/del.txt"                                                                                                      # delete
echo "new" > "$L/new.txt"                                                                                            # copy
head -c 30000000 /dev/urandom > "$L/big.bin"                                                                         # progress
echo "== run with -v --use-json-log --stats 1s --bwlimit 15M (normal, with copy+delete+conflict+progress)"
rc bisync "$L" "$R" $(BASEFLAGS) --stats 1s --bwlimit 15M > "$OUT/v.json" 2>&1; echo "[exit $?]"
wc -l "$OUT/v.json"
echo "== distinct 'level' values and keys:"; jq -r '.level' "$OUT/v.json" | sort | uniq -c; jq -r 'keys|join(",")' "$OUT/v.json" | sort | uniq -c
echo "== SAMPLE copy line:"; jq -c 'select(.msg=="Copied (new)")' "$OUT/v.json" | head -2
echo "== SAMPLE 'Moved into backup dir' / delete line:"; jq -c 'select(.msg|test("Deleted|backup dir"))' "$OUT/v.json" | head -3
echo "== SAMPLE conflict lines (msg containing 'winner' / 'Renaming' / 'WARNING'):"; jq -c 'select(.msg|test("winner|Renaming|WARNING|Moved \\(server-side\\) to"))|{level,msg,object,source}' "$OUT/v.json" | sed 's/\\u001b\[[0-9;]*m//g' | head -8
echo "== SAMPLE stats line (mid-transfer, with 'transferring'):"; jq -c 'select(.stats!=null and (.stats.transferring|length>0))' "$OUT/v.json" | head -1
echo "== SAMPLE final stats line:"; jq -c 'select(.stats!=null)' "$OUT/v.json" | tail -1
echo "== keys of stats object:"; jq -r 'select(.stats!=null)|.stats|keys|join(",")' "$OUT/v.json" | sort -u
echo "== keys of a 'transferring' entry:"; jq -c 'select(.stats!=null and (.stats.transferring|length>0))|.stats.transferring[0]' "$OUT/v.json" | head -1
echo "== how many stats lines in 8 s of transfer:"; jq -c 'select(.stats!=null)|.stats.elapsedTime' "$OUT/v.json" | tr '\n' ' '; echo
