#!/bin/bash
# Scenario K: filters, plus K2: stdout vs stderr of JSON log
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
sh() { strip | cut -c1-260; }
for fl in "--files-from $SPIKE/s23/list.txt" "--include *.txt" "--exclude *.swp" "--filter -_*.swp" "--include-from $SPIKE/s23/list.txt" "--exclude-from $SPIKE/s23/list.txt" "--filter-from $SPIKE/s23/list.txt" "--max-age 1d" "--min-size 1k" "--exclude-if-present .nosync"; do
  linked 23; echo k > "$L/keep.txt"; echo t > "$L/tmp.swp"; echo keep.txt > "$SPIKE/s23/list.txt"
  echo "################ K1: bisync with $fl"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" $fl 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Fatal|Bisync successful|critical|rror" | sh | head -4; echo "[exit ${PIPESTATUS[0]}]"
done
echo; echo "################ K2: --filters-file, valid rules; first link with it, then change it"
fresh 23; marker; echo a > "$L/a.txt"; echo b > "$L/b.swp"; echo c > "$L/c.tmp"; mkdir "$SPIKE/s23/local/skipdir"; echo s > "$L/skipdir/s.txt"
printf -- '- *.swp\n- skipdir/**\n+ **\n' > "$SPIKE/s23/filters.txt"
rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|Copied|filters|Filters" | sh; tree "$R" | sh
echo "--- workdir files:"; ls "$W" | sed 's/proc_self_cwd_s23_local..proc_self_cwd_s23_remote//' | tr '\n' ' '; echo
echo "--- normal run with unchanged filters file:"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | sh | head -3; echo "[exit ${PIPESTATUS[0]}]"
echo "--- change filters (add '- *.tmp'), normal run:"; printf -- '- *.swp\n- *.tmp\n- skipdir/**\n+ **\n' > "$SPIKE/s23/filters.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" --resilient --recover -v 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | grep -E "ERROR|NOTICE|WARN|ilter" | sh | head -8; echo "[exit ${PIPESTATUS[0]}]"
echo "--- run again (still changed? sticks?):"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" --resilient --recover 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | sh | head -3; echo "[exit ${PIPESTATUS[0]}]"
echo "--- workdir files:"; ls "$W" | sed 's/proc_self_cwd_s23_local..proc_self_cwd_s23_remote//' | tr '\n' ' '; echo
echo "--- revert filters file to the original, run:"; printf -- '- *.swp\n- skipdir/**\n+ **\n' > "$SPIKE/s23/filters.txt"
rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" --resilient --recover 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | sh | head -3; echo "[exit ${PIPESTATUS[0]}]"
echo "--- no --filters-file at all after having linked with one:"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --resilient --recover 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | sh | head -3; echo "[exit ${PIPESTATUS[0]}]"
echo "--- filters file hash location: "; ls "$W" | grep -i -E "hash|filter"; 
echo "################ K3: filter that excludes the marker or files that exist on one side only; a file matching a NEW exclude that already exists on both sides (does bisync delete?)"
fresh 23; marker; echo a > "$L/a.txt"; echo b > "$L/b.swp"
printf -- '+ **\n' > "$SPIKE/s23/filters.txt"; rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" >/dev/null 2>&1
printf -- '- *.swp\n+ **\n' > "$SPIKE/s23/filters.txt"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" 2>&1 | sed 's/\x1b\[[0-9;]*m//g' | sh | head -2; echo "[exit ${PIPESTATUS[0]}]"; ls "$L" "$R" | tr '\n' ' '; echo
echo "################ K4: JSON log goes to stderr or stdout?"
echo q > "$L/q.txt"; rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --filters-file "$SPIKE/s23/filters.txt" --resync --use-json-log -v >"$SPIKE/out/k-stdout.txt" 2>"$SPIKE/out/k-stderr.txt"; echo "stdout bytes: $(wc -c < $SPIKE/out/k-stdout.txt); stderr bytes: $(wc -c < $SPIKE/out/k-stderr.txt)"
