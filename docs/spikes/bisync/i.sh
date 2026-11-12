#!/bin/bash
# Scenario I: exit codes (and per-file errors)
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
sh() { strip | cut -c1-250; }
ERRS() { grep -E "^(error|notice|warning)" | grep -vE "Comparison" | sh; }
code() { echo "==> exit code $1: $2"; }
echo "################ I1: unreadable local file (chmod 000), new on local"
linked 19; echo secret > "$L/locked.txt"; chmod 000 "$L/locked.txt"; echo ok > "$L/fine.txt"
bs | ERRS; code "${PIPESTATUS[0]}" "(see [exit] line above)"; tree "$R" | sh | grep -E "fine|locked"
echo "--- I1b: fix permission and run again (resilient)"; chmod 644 "$L/locked.txt"; bs | ERRS; tree "$R" | sh | grep -E "fine|locked"
echo "################ I2: unreadable REMOTE directory (listing error)"
linked 19; echo x > "$R/dir/new.txt"; chmod 000 "$SPIKE/s19/remote/dir"
bs | ERRS; chmod 755 "$SPIKE/s19/remote/dir"
echo "--- I2b: after fixing permissions"; bs | ERRS | tail -4
echo "################ I3: unwritable destination (remote dir read-only), local has a new file to upload"
linked 19; chmod 555 "$SPIKE/s19/remote"; echo up > "$L/upload.txt"; bs | ERRS; chmod 755 "$SPIKE/s19/remote"
echo "--- I3b: next run after fixing"; bs | ERRS | tail -3; tree "$R" | sh | grep upload
echo "################ I4: bad flag value"
rc bisync "$L" "$R" --workdir "$W" --conflict-resolve bogus 2>&1 | tail -2 | sh; echo "[exit ${PIPESTATUS[0]}]"
echo "################ I5: unknown flag"
rc bisync "$L" "$R" --workdir "$W" --nope 2>&1 | tail -2 | sh; echo "[exit ${PIPESTATUS[0]}]"
echo "################ I6: path1 does not exist, with --resync"
fresh 19; marker; rc bisync "$SPIKE/s19/nonexist" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE" | sh; echo "[exit ${PIPESTATUS[0]}]"
echo "################ I7: --resync-mode given without --resync"
linked 19; rc bisync "$L" "$R" --workdir "$W" --resync-mode newer 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Resync|resync" | sh | head -4; echo "[exit ${PIPESTATUS[0]}]"
echo "################ I8: --dry-run on a linked pair with changes (preview of a normal sync)"
echo n > "$L/n.txt"; rm "$L/report.txt"; bs --dry-run | grep -E "notice|STATS|exit" | sh; ls "$R" | tr '\n' ' '; echo
echo "--- is bisync state changed by a normal dry-run?"; bs | grep -E "Copied|Deleted|STATS" | sh
echo "################ I9: filter-less run when a dir is in place of a file (type change)"
linked 19; rm "$L/noext"; mkdir "$L/noext"; echo in > "$L/noext/f"; bs | ERRS; tree "$R" | sh | grep noext
