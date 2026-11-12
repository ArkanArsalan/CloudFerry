#!/bin/bash
# Scenario M: wall-clock of bisync runs for N small files in 100 directories (local to local; no network, so this is the floor)
DIR=$(cd "$(dirname "$0")" && pwd); SPIKE=${1:?spike dir}; source "$DIR/lib.sh"
for N in 1000 10000; do
  fresh 26; marker
  python3 -I - "$SPIKE/s26/local" "$N" <<'PY'
import sys,os
root,n=sys.argv[1],int(sys.argv[2])
for d in range(100): os.makedirs(f"{root}/d{d:03d}",exist_ok=True)
for i in range(n):
    with open(f"{root}/d{i%100:03d}/f{i:05d}.txt","w") as f: f.write(f"file {i}\n"*3)
PY
  t() { local s=$(date +%s.%N); "$@" >/dev/null 2>&1; local rcode=$?; echo "$(echo "$(date +%s.%N) - $s" | bc) s (exit $rcode)"; }
  echo "######## M: $N files in 100 dirs"
  echo -n "first link (--resync, copies everything to remote): "; t rc bisync "$L" "$R" $(BASEFLAGS) --resync
  echo -n "no-change run 1 (baseline flags, -v json): "; t rc bisync "$L" "$R" $(BASEFLAGS)
  echo -n "no-change run 2: "; t rc bisync "$L" "$R" $(BASEFLAGS)
  echo -n "no-change run, no -v, no json log: "; t rc bisync "$L" "$R" --workdir "$W" --check-access --check-filename "$MARK" --max-delete 25 --backup-dir1 "$T" --resilient --recover --max-lock 15m --create-empty-src-dirs
  echo "x" > "$L/d005/changed.txt"; echo -n "one new file local: "; t rc bisync "$L" "$R" $(BASEFLAGS)
  echo -n "no-change after that: "; t rc bisync "$L" "$R" $(BASEFLAGS)
  echo -n "rclone lsf -R of one side (listing cost alone): "; t rc lsf -R "$L"
  echo "log lines in a no-change run: $(rc bisync $L $R $(BASEFLAGS) 2>&1 | wc -l)"
  echo "workdir size: $(du -sh $W | cut -f1)"
done
