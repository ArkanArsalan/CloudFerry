#!/bin/bash
# Scenario R7 (review round): smoke test of the recommended invocation (RECFLAGS in lib.sh = DECISIONS D-024 minus --filters-file).
# Usage: ./r7.sh /tmp/new-spike-dir
#  R7a  pair linked WITHOUT --compare, then run with --compare size,modtime: does it demand a resync?
#  R7b  pair linked WITH --compare size,modtime (link flags of D-025), then normal runs: no change, new file, conflict, delete
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
G() { grep -E "too many|error \||exit|STATS|Deleted|Copied|Moved|critical|Must|Comparison|Compare|compare" | strip | cut -c1-200; }
rs() { echo "\$ rclone bisync L R <RECFLAGS> --filters-file F $*"; rc bisync "$L" "$R" $(RECFLAGS) --filters-file "$F" "$@" 2>&1 | pretty | G; echo "[exit ${PIPESTATUS[0]}]"; }
echo "######## R7a: linked without --compare, then the recommended run"
fresh 95; F="$SPIKE/s95/filters.txt"; printf -- '- *.partial\n+ **\n' > "$F"; marker; echo a > "$L/a.txt"
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs --filters-file "$F" >/dev/null 2>&1 || echo LINKFAIL
echo a2 > "$L/b.txt"; rs
echo "######## R7b: linked with --compare size,modtime, then normal runs"
fresh 96; F="$SPIKE/s96/filters.txt"; printf -- '- *.partial\n+ **\n' > "$F"; marker; echo a > "$L/a.txt"; echo r > "$R/r.txt"
rc bisync "$L" "$R" --workdir "$W" --resync --resync-mode path2 --check-access --check-filename "$MARK" --create-empty-src-dirs --compare size,modtime --filters-file "$F" --backup-dir1 "$T" >/dev/null 2>&1 || echo LINKFAIL
echo "--- no change"; rs
echo "--- new local file, new remote file"; echo n > "$L/n.txt"; echo m > "$R/m.txt"; rs
echo "--- conflict (both edited, local newer)"; echo L > "$L/a.txt"; touch -d '2026-05-02' "$L/a.txt"; echo RR > "$R/a.txt"; touch -d '2026-05-01' "$R/a.txt"; rs; ls "$L" | tr '\n' ' '; echo
echo "--- same size, different content, same mtime, NEW on both sides"; echo AAAA > "$L/s.txt"; echo BBBB > "$R/s.txt"; touch -d '2026-05-03' "$L/s.txt" "$R/s.txt"; rs; cat "$L/s.txt" "$R/s.txt" | tr '\n' ' '; echo
