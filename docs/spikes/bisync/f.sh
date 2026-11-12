#!/bin/bash
# Scenario F: --check-access
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
sh() { strip | cut -c1-250; }
SHOW() { grep -E "^(error|notice)|Checking access|Found|marker|Access|access|STATS|Copied|Deleted" | grep -v "Comparison" | sh; }
echo "################ F1: first link (--resync) when marker exists on only ONE side (local)"
fresh 18; echo marker > "$L/$MARK"; echo a > "$L/a.txt"; echo b > "$R/b.txt"
bs --resync | SHOW; tree "$L"|sh; tree "$R"|sh
echo "################ F1b: --resync, marker on NEITHER side"
fresh 18; echo a > "$L/a.txt"; echo b > "$R/b.txt"
bs --resync | SHOW
echo "################ F2: linked pair, marker deleted on remote only; normal run"
linked 18; rm "$R/$MARK"; bs | SHOW; tree "$R"|sh|grep -c marker
echo "################ F2b: marker deleted on local only"
linked 18; rm "$L/$MARK"; bs | SHOW
echo "################ F3: marker deleted from both sides"
linked 18; rm "$L/$MARK" "$R/$MARK"; bs | SHOW
echo "################ F4: marker present on both but in subdirectory only (not root)"
linked 18; rm "$L/$MARK" "$R/$MARK"; echo m > "$L/dir/$MARK"; echo m > "$R/dir/$MARK"; bs | SHOW
echo "################ F5: marker restored on the missing side (user fixes it) then run"
linked 18; rm "$R/$MARK"; bs >/dev/null; echo marker > "$R/$MARK"; bs | SHOW
echo "################ F6: marker created locally only AFTER link, remote has none: does it sync up (is marker synced as an ordinary file)?"
linked 18; rm "$L/$MARK" "$R/$MARK"; rc bisync "$L" "$R" --workdir "$W" --resync >/dev/null 2>&1; echo marker > "$L/$MARK"; rc bisync "$L" "$R" --workdir "$W" -v 2>&1 | grep -E "Copied|marker" | sh; tree "$R" | sh | grep marker
echo "################ F7: default filename RCLONE_TEST and filename without dot: works the same?"
fresh 18; echo a > "$L/a.txt"; echo t > "$L/RCLONE_TEST"; echo t > "$R/RCLONE_TEST"; rc bisync "$L" "$R" --workdir "$W" --resync --check-access -v 2>&1 | grep -E "ccess|RCLONE_TEST|Found" | sh
echo "################ F8: marker is excluded by a filters file? (marker must stay visible to check-access)"
fresh 18; echo "- $MARK" > "$SPIKE/s18/filters.txt"; marker; echo a > "$L/a.txt"; rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --filters-file "$SPIKE/s18/filters.txt" -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Found|ccess" | sh
echo "################ F9: marker deleted by *sync* (remote side deletes it; local still has it) -- covered by F2 (the run aborts before deleting). Then a second marker-less side after --force?"
linked 18; rm "$R/$MARK"; bs --force | SHOW; tree "$L" | sh | grep -c marker
