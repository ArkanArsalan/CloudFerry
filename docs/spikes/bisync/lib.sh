#!/bin/bash
# Shared helpers for the bisync spike scripts. Usage in a script:  SPIKE=<abs dir> source lib.sh
#
# SAFETY: this file is the only place that decides where scripts may write and how rclone is started.
#  - SPIKE must be an absolute path made only of [A-Za-z0-9._/-], strictly below ${TMPDIR:-/tmp}, never
#    below $HOME (or /home), without "..", and not a symlink. It must be new/empty or carry the sentinel file.
#  - rclone only ever runs through rc()/rc_exec(): empty environment (env -i), private HOME, private EMPTY config.
#  - Isolation is verified before anything else: `rclone listremotes` must print nothing and
#    `rclone config file` must be the private config. Otherwise the script stops.
#  - No remote names (nothing with a colon) are ever passed to rclone by these scripts.
#  - No process is ever signalled by name or pattern, only by the exact PID of a child started here.
set -u
die() { echo "REFUSING: $*" >&2; exit 1; }
: "${SPIKE:?set SPIKE to a new spike directory}"
[[ $SPIKE =~ ^/[A-Za-z0-9._/-]+$ ]] || die "SPIKE must be an absolute path matching ^/[A-Za-z0-9._/-]+\$"
case "$SPIKE" in */../*|*/..|*/./*|*/.|*//*|*/) die "SPIKE must be normalised (no .., ., //, trailing /)";; esac
TMPBASE=${TMPDIR:-/tmp}; TMPBASE=${TMPBASE%/}
[[ $TMPBASE =~ ^/[A-Za-z0-9._/-]+$ ]] || die "TMPDIR is not a plain absolute path"
case "$SPIKE" in "$TMPBASE"/?*) ;; *) die "SPIKE must be below $TMPBASE";; esac
case "$SPIKE" in /home|/home/*) die "SPIKE must not be under /home";; esac
if [ -n "${HOME:-}" ]; then case "$SPIKE" in "$HOME"|"$HOME"/*) die "SPIKE must not be under \$HOME";; esac; fi
SENTINEL=.cloudferry-spike
if [ -e "$SPIKE" ] || [ -L "$SPIKE" ]; then
  [ -d "$SPIKE" ] && [ ! -L "$SPIKE" ] || die "SPIKE exists and is not a plain directory"
  if [ ! -f "$SPIKE/$SENTINEL" ] && [ -n "$(ls -A "$SPIKE")" ]; then die "SPIKE exists, is not empty and has no $SENTINEL file"; fi
else
  mkdir -p "$SPIKE" || die "cannot create SPIKE"
fi
[ "$(cd -P "$SPIKE" && pwd -P)" = "$SPIKE" ] || die "SPIKE contains a symlink"
[ -f "$SPIKE/$SENTINEL" ] || echo "created by CloudFerry bisync spike scripts; safe to delete" > "$SPIKE/$SENTINEL"
CF_SELF=$(realpath -- "$0")
cd "$SPIKE" || exit 1
mkdir -p "$SPIKE/home" "$SPIKE/work" "$SPIKE/out"
: > "$SPIKE/rclone.conf"
# rc: run rclone in an empty environment. rc_exec: same but exec's (for "( rc_exec ... ) & PID=$!": the PID is rclone's own)
rc() {
  env -i PATH=/usr/bin:/bin HOME="$SPIKE/home" XDG_CONFIG_HOME="$SPIKE/home/.config" \
    XDG_CACHE_HOME="$SPIKE/home/.cache" RCLONE_CONFIG="$SPIKE/rclone.conf" rclone "$@"
}
rc_exec() {
  exec env -i PATH=/usr/bin:/bin HOME="$SPIKE/home" XDG_CONFIG_HOME="$SPIKE/home/.config" \
    XDG_CACHE_HOME="$SPIKE/home/.cache" RCLONE_CONFIG="$SPIKE/rclone.conf" rclone "$@"
}
# rc_env VAR=value ...: like rc but with extra environment variables (experiments with RCLONE_* settings)
rc_env() {
  env -i PATH=/usr/bin:/bin HOME="$SPIKE/home" XDG_CONFIG_HOME="$SPIKE/home/.config" \
    XDG_CACHE_HOME="$SPIKE/home/.cache" RCLONE_CONFIG="$SPIKE/rclone.conf" "$@"
}
if [ -n "$(rc listremotes)" ] || [ "$(rc config file | tail -1)" != "$SPIKE/rclone.conf" ]; then
  die "ISOLATION FAILED: listremotes not empty or wrong config file"
fi
# rmtree PATH: rm -rf, but only if PATH resolves to something strictly inside SPIKE
rmtree() {
  local p; p=$(realpath -m -- "$1") || return 1
  case "$p" in "$SPIKE"/?*) rm -rf -- "$p";; *) die "rmtree outside SPIKE: $1";; esac
}
# strip: remove the spike directory and /proc/self/cwd prefixes from output
strip() { sed "s|$SPIKE/||g; s|/proc/self/cwd/s[0-9]*/||g; s|/proc/self/cwd/||g"; }
# Namespace helpers for scripts that must mount things (tmpfs, inner mounts). Usage at the top of such a script,
# after sourcing lib.sh:   need_ns "$@"   (the script arguments)
# It re-runs the script inside `unshare -rm --propagation private` (a private mount namespace, nothing visible
# outside) or exits 0 ("SKIP") when unshare is unavailable. nsmount refuses to mount outside that namespace.
need_ns() {
  if [ "${CF_IN_NS:-}" = 1 ]; then
    [ "$(readlink /proc/self/ns/mnt)" != "${CF_ORIG_MNT_NS:-}" ] || die "not in a private mount namespace"
    return 0
  fi
  unshare -rm --propagation private true 2>/dev/null || { echo "SKIP: 'unshare -rm' is not available here"; exit 0; }
  exec env CF_IN_NS=1 CF_ORIG_MNT_NS="$(readlink /proc/self/ns/mnt)" unshare -rm --propagation private bash "$CF_SELF" "$@"
}
# nsmount [-o opts] DIR: mount a tmpfs on DIR (must be inside SPIKE, and we must be in the private namespace)
nsmount() {
  [ "${CF_IN_NS:-}" = 1 ] && [ "$(readlink /proc/self/ns/mnt)" != "${CF_ORIG_MNT_NS:-}" ] || die "nsmount outside private namespace"
  local opts=size=64m d; if [ "$1" = -o ]; then opts=$2; shift 2; fi
  d=$(realpath -m -- "$1"); case "$d" in "$SPIKE"/?*) ;; *) die "nsmount outside SPIKE: $1";; esac
  mount -t tmpfs -o "$opts" none "$d"
}
MARK=.cloudferry-marker
# fresh N: recreate $SPIKE/sN with local/ remote/ trash/ and an empty workdir. Sets S L R T W.
# NOTE: bisync names its listing files after the sanitized Path1 and Path2 strings, and fails with
# "file name too long" when both together exceed ~240 chars. $SPIKE can be long, so scenario dirs are addressed
# as /proc/self/cwd/sN/... (cwd is $SPIKE; same physical dirs, short names). Do not pass backend flags (state names change).
fresh() {
  [[ $1 =~ ^[0-9]+$ ]] || die "fresh needs a number"
  rmtree "$SPIKE/s$1"; rmtree "$SPIKE/work/s$1"
  mkdir -p "$SPIKE/s$1/local" "$SPIKE/s$1/remote" "$SPIKE/s$1/trash" "$SPIKE/work/s$1"
  S=/proc/self/cwd/s$1; W=$SPIKE/work/s$1; L=$S/local; R=$S/remote; T=$S/trash
}
marker() { echo marker > "$L/$MARK"; echo marker > "$R/$MARK"; }
# BASEFLAGS: the baseline used by the experiments (includes --max-lock 15m, which the final recommendation drops;
# experiments that need other flags pass them after it, the last occurrence wins). Printed one word per line;
# every value is a plain word, so unquoted $(BASEFLAGS) is safe here.
BASEFLAGS() { echo --conflict-resolve newer --conflict-loser num --conflict-suffix conflict --max-delete 25 --check-access --check-filename "$MARK" --backup-dir1 "$T" --resilient --recover --max-lock 15m --create-empty-src-dirs --use-json-log -v --workdir "$W"; }
# RECFLAGS: the recommended invocation of docs/DECISIONS.md D-024 minus --filters-file (needs a file); MAXD = percent
RECFLAGS() { echo --conflict-resolve newer --conflict-loser num --conflict-suffix conflict --suffix-keep-extension --max-delete "${MAXD:-25}" --check-access --check-filename "$MARK" --backup-dir1 "$T" --resilient --recover --create-empty-src-dirs --compare size,modtime --use-json-log -v --stats 1s --workdir "$W"; }
# pretty: JSON log lines -> "level msg" (ANSI stripped, stats lines shortened); other lines unchanged
pretty() { python3 -I -c '
import sys,json,re
for l in sys.stdin:
    l=l.rstrip("\n")
    try: d=json.loads(l)
    except Exception: print(l); continue
    m=re.sub(r"\x1b\[[0-9;]*m","",d.get("msg","")).strip()
    if "stats" in d and m.startswith("\nTransferred") or m.startswith("Transferred"):
        st=d["stats"]; m="STATS bytes=%s checks=%s deletes=%s errors=%s transfers=%s"%(st.get("bytes"),st.get("checks"),st.get("deletes"),st.get("errors"),st.get("transfers"))
    print(d.get("level","?"),"|",m.replace("\n"," / "), ("| obj="+d["object"]) if "object" in d else "", ("| skipped="+d["skipped"]) if "skipped" in d else "")
'; }
bs() { echo "\$ rclone bisync L R $(BASEFLAGS) $*"; rc bisync "$L" "$R" $(BASEFLAGS) "$@" 2>&1 | tee "$SPIKE/out/last.json" | pretty; echo "[exit ${PIPESTATUS[0]}]"; }
# raw: bisync with only explicit flags (plus workdir)
raw() { echo "\$ rclone bisync L R $*"; rc bisync "$L" "$R" --workdir "$W" "$@" 2>&1 | tee "$SPIKE/out/last.json" | pretty; echo "[exit ${PIPESTATUS[0]}]"; }
tree() { echo "--- tree $1"; (cd "$1" && find . -mindepth 1 \( -type f -printf '%p  [%s B] ' -exec sh -c 'head -c 40 "$1" | tr "\n" " "' _ {} \; -o -type d -printf '%p/ ' \) -exec echo \; | sort); }
trees() { tree "$L"; tree "$R"; [ -d "$T" ] && tree "$T"; }
# txt: show just message lines from json log, compact
msgs() { grep -E '"level"' | sed -E 's/"time":"[^"]*",?//; s/"source":"[^"]*",?//' ; }
# seed_both: the "both sides already have files" starting state used by scenario B
seed_both() {
  marker
  mkdir "$L/docs" "$R/docs"  # (GNU mkdir -p fails on /proc/self/cwd paths)
  echo "local only" > "$L/only-local.txt";  touch -d '2026-01-01 10:00:00' "$L/only-local.txt"
  echo "remote only" > "$R/only-remote.txt"; touch -d '2026-01-01 10:00:00' "$R/only-remote.txt"
  echo "L only in subdir" > "$L/docs/l.txt"; echo "R only in subdir" > "$R/docs/r.txt"
  echo "same" > "$L/same.txt"; cp -p "$L/same.txt" "$R/same.txt"
  echo "same content" > "$L/samecontent-difftime.txt"; echo "same content" > "$R/samecontent-difftime.txt"
  touch -d '2026-01-01 10:00:00' "$L/samecontent-difftime.txt"; touch -d '2026-02-01 10:00:00' "$R/samecontent-difftime.txt"
  echo "LOCAL version (newer)" > "$L/diff-local-newer.txt";  touch -d '2026-03-01 10:00:00' "$L/diff-local-newer.txt"
  echo "REMOTE version (older)" > "$R/diff-local-newer.txt"; touch -d '2026-01-01 10:00:00' "$R/diff-local-newer.txt"
  echo "LOCAL version (older)" > "$L/diff-remote-newer.txt";  touch -d '2026-01-01 10:00:00' "$L/diff-remote-newer.txt"
  echo "REMOTE version (newer, longer)" > "$R/diff-remote-newer.txt"; touch -d '2026-03-01 10:00:00' "$R/diff-remote-newer.txt"
}
# linked N: fresh pair, marker, a few base files, resync, so normal runs work
linked() {
  fresh "$1"; marker
  for f in report.txt noext archive.tar.gz .hidden; do echo "base $f" > "$L/$f"; touch -d '2026-01-01 10:00:00' "$L/$f"; done
  mkdir "$L/dir"; echo "base nested" > "$L/dir/n.txt"; touch -d '2026-01-01 10:00:00' "$L/dir/n.txt"
  rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs >"$SPIKE/out/link.log" 2>&1 || { echo "LINK FAILED"; sed "s/\x1b\[[0-9;]*m//g" "$SPIKE/out/link.log" | tail -5; }
}
# short: hide noise lines
short() { grep -vE "Setting --ignore|Bisyncing with Comp|lock file renewed|Validating listings|Synching Path|Checking access|Found 1 matching|Updating listings|Building Path|^info \| (\{|Bisync successful)|Set directory mod|Updated modification|Queue|no changes"; }
# linked20: linked pair with 20 files f01..f20 (+ marker)
linked20() { fresh "$1"; marker; for i in $(seq -w 1 20); do echo "content $i" > "$L/f$i.txt"; done
  rc bisync "$L" "$R" --workdir "$W" --resync --check-access --check-filename "$MARK" --create-empty-src-dirs >"$SPIKE/out/link.log" 2>&1 || { echo "LINK FAILED"; cp "$SPIKE/out/link.log" "$SPIKE/out/linkfail.log"; }; }
cnt() { echo "files: local=$(find "$L" -type f | wc -l) remote=$(find "$R" -type f | wc -l) trash=$(find "$T" -type f | wc -l)"; }
