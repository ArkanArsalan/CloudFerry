# helpers for the changed-paths spike (after sourcing ../bisync/lib.sh)
now() { date +%s.%N; }
elapsed() { awk -v a="$1" -v b="$(now)" 'BEGIN{printf "%.3f s", b-a}'; }
# big N DIRS FILES: linked pair; DIRS folders d01.. each with FILES files, plus marker; D-024 filters file; link with resync
FILT() { printf -- '- *.partial\n+ /.cloudferry-marker\n' > "$SPIKE/out/filters.txt"; echo "$SPIKE/out/filters.txt"; }
big() { FILT >/dev/null; fresh "$1"; marker
  for d in $(seq -w 1 "$2"); do mkdir "$L/d$d"; for i in $(seq 1 "$3"); do echo "content $d $i" > "$L/d$d/f$i.txt"; done; done
  rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs --compare size,modtime --filters-file "$(FILT)" >"$SPIKE/out/link.log" 2>&1 || echo "LINK FAILED"; }
# full: the D-024 invocation (RECFLAGS), output summarised
full() { local t0; t0=$(now); rc bisync "$L" "$R" $(RECFLAGS) --filters-file "$(FILT)" 2>&1 | tee "$SPIKE/out/last.json" | pretty | short | grep -vE "STATS|^info \| *$|Transferred|Elapsed|^info \| (Errors|Checks)" | cut -c1-160 | head -${HEADN:-12}; echo "[exit ${PIPESTATUS[0]}] $(elapsed $t0)"; }
