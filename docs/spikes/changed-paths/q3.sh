#!/bin/bash
# Q3 Candidate A': GUARDED side-channel. For each changed local path: `lsjson --stat` the one remote file and compare size+modtime
# with the bisync path2 listing from the last run. Unchanged (or absent in both) -> copyto; otherwise fall back to a full bisync.
D=$(cd "$(dirname "$0")" && pwd); SPIKE=${SPIKE:-/tmp/cf-cp-spike}; source "$D/../bisync/lib.sh"; source "$D/lib2.sh"
# guard REL: prints SAFE or UNSAFE:<why>. Reads the saved path2 listing (rclone's private state file: format-dependent!)
guard() { local rel=$1 lst js; lst=$(ls "$W"/*.path2.lst | head -1)
  js=$(rc lsjson --stat --no-modtime=false "$R/$rel" 2>/dev/null) ; local rc_=$?
  python3 -I - "$lst" "$rel" "$rc_" "$js" <<'PY'
import sys,json,datetime
lst,rel,rcx,js=sys.argv[1],sys.argv[2],int(sys.argv[3]),sys.argv[4]
saved=None
for l in open(lst):
    if l.startswith("#"): continue
    p=l.split(None,5)
    if len(p)==6 and p[5].strip()==json.dumps(rel) and p[0]=="-": saved=(int(p[1]),p[4])
import re
def ns(t):  # RFC3339, any fraction length, Z / +hhmm / +hh:mm -> integer ns since epoch
    m=re.match(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:?\d\d)$",t)
    d,f,z=m.groups(); f=((f or "")+"000000000")[:9]
    z="+00:00" if z=="Z" else (z if ":" in z else z[:3]+":"+z[3:])
    return int(datetime.datetime.fromisoformat(d+z).timestamp())*10**9+int(f)
if rcx!=0: print("SAFE (absent on remote)" if saved is None else "UNSAFE: remote file gone"); sys.exit()
j=json.loads(js)
if saved is None: print("UNSAFE: exists on remote but not in last listing (new on both sides)"); sys.exit()
print("SAFE (remote unchanged)" if (j["Size"],ns(j["ModTime"]))==(saved[0],ns(saved[1])) else "UNSAFE: remote changed since last sync")
PY
}
big 5 10 20; full >/dev/null; echo "linked"
echo "#### 1 remote untouched"; echo "edit 1" > "$L/d01/f1.txt"; g=$(guard d01/f1.txt); echo "$g"; t0=$(now)
case $g in SAFE*) rc copyto "$L/d01/f1.txt" "$R/d01/f1.txt" --no-traverse;; esac; echo "copyto $(elapsed $t0)"; full; full
echo "#### 2 new local file, nothing remote"; echo n > "$L/d02/new.txt"; g=$(guard d02/new.txt); echo "$g"
case $g in SAFE*) rc copyto "$L/d02/new.txt" "$R/d02/new.txt" --no-traverse;; esac; full; full
echo "#### 3 remote edited too (older mtime): guard must refuse"; echo "REMOTE" > "$R/d03/f1.txt"; touch -d 2020-01-01 "$R/d03/f1.txt"
echo LOCAL > "$L/d03/f1.txt"; g=$(guard d03/f1.txt); echo "$g"; case $g in UNSAFE*) echo "-> full bisync"; full; ls $L/d03 | grep f1; grep -rl REMOTE "$S" | sed "s|$S/||";; esac
echo "#### 4 same name created new on BOTH sides"; echo L > "$L/d04/both.txt"; echo R > "$R/d04/both.txt"; g=$(guard d04/both.txt); echo "$g"
echo "#### 5 remote file deleted by someone else, local edited"; rm "$R/d05/f1.txt"; echo L > "$L/d05/f1.txt"; g=$(guard d05/f1.txt); echo "$g"
echo "#### 6 TOCTOU: remote edited between guard and copyto (inherent window)"; echo e > "$L/d06/f1.txt"; g=$(guard d06/f1.txt); echo "$g"
echo "RACE" > "$R/d06/f1.txt"; touch -d 2020-01-01 "$R/d06/f1.txt"; rc copyto "$L/d06/f1.txt" "$R/d06/f1.txt" --no-traverse; grep -rl RACE "$S" || echo "remote edit lost (window = time between lsjson and copyto)"
