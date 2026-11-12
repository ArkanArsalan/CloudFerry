#!/bin/bash
# Scenario B (part 3): typical first links and re-link (resync) after deletions
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
sh() { strip | cut -c1-200; }
G() { grep -E "Copied|Deleted|Moved|^(error|notice)|STATS|exit" | sh; }
echo "######## B3-a: first link, local has 3 files, remote has only the marker (new cloud folder)"
fresh 27; marker; for i in 1 2 3; do echo l$i > "$L/l$i.txt"; done
bs --resync | G; tree "$R" | sh
echo "######## B3-b: first link, local empty (only marker), remote has 3 files (download-only first link)"
fresh 27; marker; for i in 1 2 3; do echo r$i > "$R/r$i.txt"; done
bs --resync | G; tree "$L" | sh
echo "######## B3-c: re-link: linked pair, user deletes a.txt locally (not yet synced), then someone runs --resync (path1): is the file resurrected? deleted remotely?"
linked 27; echo a > "$L/a.txt"; bs >/dev/null; rm "$L/a.txt"; rm "$R/report.txt"
bs --resync | G; tree "$L" | sh | grep -E "a.txt|report"; tree "$R" | sh | grep -E "a.txt|report"
echo "######## B3-d: re-link with --resync-mode path2 when local has newer unsynced edits"
linked 27; echo "local unsynced edit" > "$L/report.txt"; touch -d '2027-01-01' "$L/report.txt"
bs --resync --resync-mode path2 | G; tree "$L" | sh | grep report; echo "trash:"; tree "$T" | sh
echo "######## B3-e: resync when remote has a file in a dir and local has the same path as a FILE (type clash)"
fresh 27; marker; mkdir "$SPIKE/s27/remote/x"; echo in > "$R/x/f.txt"; echo "file named x" > "$L/x"
bs --resync | G; tree "$L" | sh; tree "$R" | sh
