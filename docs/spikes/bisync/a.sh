#!/bin/bash
# Scenario A: first run without --resync
SPIKE=${1:?spike dir}; source "$(dirname "$0")/lib.sh"
fresh 1; marker; echo one > "$L/a.txt"; echo two > "$R/b.txt"
bs; trees
echo "=== workdir after:"; find "$W" -type f | sed "s|$W/||"
echo "=== no JSON, plain"; raw --check-access --check-filename "$MARK" -v 2>&1 | cut -c1-600
echo "=== full text of the error message (JSON, escapes removed)"; jq -r 'select(.level=="error")|.msg' "$SPIKE/out/last.json" 2>/dev/null | sed 's/\x1b\[[0-9;]*m//g' | head -20
