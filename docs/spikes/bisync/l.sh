#!/bin/bash
# Scenario L: case and unicode (filesystem here is case-sensitive; iCloud is not, cannot be simulated)
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
sh() { strip | cut -c1-200; }
linked 25
echo upper > "$L/Report.txt"; echo lower > "$L/report.txt"; mkdir "$SPIKE/s25/local/Docs" "$SPIKE/s25/local/docs"; echo a > "$L/Docs/a.txt"; echo b > "$L/docs/b.txt"
echo "######## L1: Report.txt + report.txt (+ Docs/ docs/) on local only"
bs | short | grep -E "Copied|WARN|^(error|notice)|STATS|exit" | sh; tree "$R" | sh | grep -iE "report|docs"
echo "######## L2: remote adds REPORT.TXT while local has Report.txt/report.txt (case-variant of existing)"
echo "REMOTE UPPER" > "$R/REPORT.TXT"; bs | short | grep -E "Copied|WARN|^(error|notice)|STATS|exit" | sh; tree "$L" | sh | grep -i report
echo "######## L3: with --ignore-case-sync (does it change anything on a case-sensitive FS?)"
echo X > "$L/Case.txt"; echo Y > "$R/case.txt"; bs --ignore-case-sync | short | grep -E "Copied|WARN|^(error|notice)|STATS|exit" | sh; tree "$L" | sh | grep -i "case"; tree "$R" | sh | grep -i "case"
echo "######## L4: NFC vs NFD of the same name: local NFC 'é' (U+00E9) vs remote NFD 'e'+U+0301"
echo nfc > "$L/$(printf 'caf\xc3\xa9').txt"; echo nfd > "$R/$(printf 'cafe\xcc\x81').txt"
bs | short | grep -E "Copied|WARN|^(error|notice)|STATS|exit" | sh; ls "$L" | grep -a caf | od -c | head -4; ls "$R" | grep -a caf | od -c | head -4
