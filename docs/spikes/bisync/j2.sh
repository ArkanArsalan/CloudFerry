#!/bin/bash
# Scenario J (part 2): quiet logging options; error sample; -vv sample
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
OUT="$SPIKE/out/J"
linked 22; head -c 20000000 /dev/urandom > "$L/big.bin"; echo n > "$L/n.txt"
echo "== A: --use-json-log (NO -v) --stats 1s --stats-log-level NOTICE --stats-one-line --bwlimit 10M"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --use-json-log --stats 1s --stats-log-level NOTICE --stats-one-line --bwlimit 10M > "$OUT/q.json" 2>&1; echo "[exit $?]"; wc -l < "$OUT/q.json"; jq -c '[.level,.msg,(.stats!=null)]' "$OUT/q.json" | sed 's/\\u001b\[[0-9;]*m//g' | cut -c1-260
echo "== B: same with -v (file names visible?) -- count of lines with .object:"
head -c 20000000 /dev/urandom > "$L/big2.bin"; echo m > "$L/m.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --use-json-log -v --stats 1s --stats-log-level NOTICE --stats-one-line --bwlimit 10M > "$OUT/qv.json" 2>&1; jq -c 'select(.object!=null)|[.level,.msg,.object]' "$OUT/qv.json" | head -5; echo "levels:"; jq -r .level "$OUT/qv.json" | sort | uniq -c
echo "== C: error sample (unreadable file)"; echo s > "$L/locked.txt"; chmod 000 "$L/locked.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --use-json-log -v > "$OUT/err.json" 2>&1; echo "[exit $?]"; jq -c 'select(.level=="error" or .level=="notice")|{level,msg,object,source}' "$OUT/err.json" | sed 's/\\u001b\[[0-9;]*m//g;s|/proc/self/cwd/s22/||g' | head -6 | cut -c1-330; chmod 644 "$L/locked.txt"
echo "== D: -vv: line count and what extra"; linked 22; echo z > "$L/z.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --use-json-log -vv > "$OUT/vv.json" 2>&1; wc -l < "$OUT/vv.json"; jq -r .level "$OUT/vv.json" | sort | uniq -c
echo "== E: with -v WITHOUT --use-json-log (text format; field order)"; echo y > "$L/y.txt"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | head -12 | cut -c1-160
echo "== F: default log (no -v) in JSON, what appears for a copy?"; echo w > "$L/w.txt"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --use-json-log 2>&1 | head -5 | cut -c1-200; echo "(exit ${PIPESTATUS[0]}; lines above, empty = silent)"
