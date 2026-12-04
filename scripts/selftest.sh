#!/usr/bin/env bash
# CloudFerry sandbox self-test. Runs the real built binary end to end against a
# throw-away fake HOME and a local directory standing in for the cloud (an rclone
# "alias" remote called cfsandbox in the sandbox's own rclone config).
# It never touches your real config, state, rclone remotes or iCloud.
#
#   scripts/selftest.sh [--app] [--keep DIR] [--verbose]
set -euo pipefail
# has: grep -q on a pipe. It reads all input first: a plain `cmd | grep -q` quits at the
# first match, cmd then dies of SIGPIPE, and pipefail reports the match as a failure.
has() { local all; all=$(cat); grep -q "$@" <<<"$all"; }

usage() { sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'; }

APP=0 KEEP="" VERBOSE=0
while [ $# -gt 0 ]; do
	case "$1" in
	--app) APP=1 ;;
	--verbose) VERBOSE=1 ;;
	--keep)
		[ $# -ge 2 ] || { echo "--keep needs a directory" >&2; exit 2; }
		KEEP="$2"; shift ;;
	-h | --help) usage; exit 0 ;;
	*) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
	esac
	shift
done

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="$REPO/bin/cloudferry"
APPBIN="$REPO/app/build/bin/cloudferry-app"
REAL_HOME="${HOME:-}"
T0=$SECONDS

if [ ! -x "$BIN" ]; then
	echo "bin/cloudferry is missing, building it with make build"
	(cd "$REPO" && make build)
fi

# ---- sandbox ----------------------------------------------------------------
if [ -n "$KEEP" ]; then
	mkdir -p "$KEEP"
	SB="$(cd "$KEEP" && pwd)"
	if [ -n "$(ls -A "$SB")" ]; then
		echo "refusing to use $SB: it is not empty" >&2
		exit 2
	fi
else
	SB="$(mktemp -d "${TMPDIR:-/tmp}/cloudferry-selftest.XXXXXX")"
fi
HOME_DIR="$SB/home"
CLOUD="$SB/cloud"          # what rclone's alias remote cfsandbox: points at
CF_CLOUD="$CLOUD/CF"       # the pair's remote_path
RCCONF="$SB/rclone.conf"
CFG="$SB/xdg-config/cloudferry/config.toml"
mkdir -p "$HOME_DIR" "$CF_CLOUD" "$SB/xdg-config/cloudferry" "$SB/xdg-state" "$SB/xdg-data" "$SB/xdg-runtime" "$SB/xdg-cache"
chmod 700 "$SB/xdg-runtime"

export HOME="$HOME_DIR"
export XDG_CONFIG_HOME="$SB/xdg-config" XDG_STATE_HOME="$SB/xdg-state" XDG_DATA_HOME="$SB/xdg-data"
export XDG_RUNTIME_DIR="$SB/xdg-runtime" XDG_CACHE_HOME="$SB/xdg-cache"
export RCLONE_CONFIG="$RCCONF"
unset RCLONE_FORCE RCLONE_MAX_DELETE RCLONE_PASSWORD_COMMAND RCLONE_CONFIG_PASS

# HARD SAFETY: HOME must be the sandbox, and none of our dirs may be the real ones.
if [ "$HOME" != "$SB/home" ] || [ "$HOME" = "$REAL_HOME" ] || [ -z "$SB" ] || [ "$SB" = "/" ]; then
	echo "SAFETY: HOME is not the sandbox, refusing to run" >&2
	exit 3
fi
case "$XDG_CONFIG_HOME$XDG_STATE_HOME$XDG_DATA_HOME$XDG_RUNTIME_DIR" in
*"$REAL_HOME/.config"* | *"$REAL_HOME/.local"*) echo "SAFETY: XDG dirs are not in the sandbox" >&2; exit 3 ;;
esac

printf '[cfsandbox]\ntype = alias\nremote = %s\n' "$CLOUD" >"$RCCONF"
chmod 600 "$RCCONF"
if [ "$(rclone --config "$RCCONF" listremotes 2>/dev/null)" != "cfsandbox:" ]; then
	echo "SAFETY: the sandbox rclone config must list exactly cfsandbox:" >&2
	exit 3
fi

DAEMON_PID=""
APP_PID=""
stop_daemon() {
	if [ -n "$DAEMON_PID" ] && kill -0 "$DAEMON_PID" 2>/dev/null; then
		kill "$DAEMON_PID" 2>/dev/null || true
		for _ in $(seq 1 50); do kill -0 "$DAEMON_PID" 2>/dev/null || break; sleep 0.1; done
		kill -9 "$DAEMON_PID" 2>/dev/null || true
	fi
	DAEMON_PID=""
}
cleanup() {
	[ -n "$APP_PID" ] && kill "$APP_PID" 2>/dev/null || true
	stop_daemon
	# the sandbox may hold read-only dirs after a trash restore; make removal safe
	if [ -n "$KEEP" ]; then
		echo "sandbox kept in $SB"
	else
		chmod -R u+rwX "$SB" 2>/dev/null || true
		rm -rf "${SB:?}"
	fi
}
trap cleanup EXIT

# ---- helpers ----------------------------------------------------------------
NPASS=0 NFAIL=0 NSKIP=0
pass() { NPASS=$((NPASS + 1)); printf 'PASS  %s\n' "$1"; }
fail() { NFAIL=$((NFAIL + 1)); printf 'FAIL  %s\n' "$1"; }
skip() { NSKIP=$((NSKIP + 1)); printf 'SKIP  %s\n' "$1"; }
# check "step name" "reason" cmd...: PASS when the command succeeds
check() {
	local name="$1" why="$2"
	shift 2
	if "$@"; then pass "$name: $why"; else fail "$name: NOT TRUE: $why"; fi
}
cf() {
	[ "$VERBOSE" = 1 ] && echo "  \$ cloudferry $*" >&2
	"$BIN" "$@"
}
# cfq: like cf, output captured in $OUT, never fails the script
OUT=""
cfq() { OUT="$(cf "$@" 2>&1)" && return 0 || return 0; }
# wait_for SECONDS cmd...: poll every 0.2 s
wait_for() {
	local limit=$(($1 * 5))
	shift
	for _ in $(seq 1 "$limit"); do
		if "$@" >/dev/null 2>&1; then return 0; fi
		sleep 0.2
	done
	return 1
}
exists() { [ -e "$1" ] || [ -L "$1" ]; }
absent() { ! exists "$1"; }
has_content() { [ -f "$1" ] && [ "$(cat "$1")" = "$2" ]; }
count_files() { find "$1" -type f ! -name '.cloudferry-marker' 2>/dev/null | wc -l; }
sync_count() { cf log --kind sync -n 500 2>/dev/null | grep -c ' sync ' || true; }
pair_idle() { cf status sb 2>&1 | has 'state: *idle'; }
# do_sync: ask the daemon to sync and wait until a new sync run has finished
do_sync() {
	local n0
	n0="$(sync_count)"
	cf sync "$@" sb >/dev/null 2>&1 || true
	wait_for 40 sh -c "[ \"\$(cd '$SB' && HOME='$HOME' XDG_CONFIG_HOME='$XDG_CONFIG_HOME' XDG_STATE_HOME='$XDG_STATE_HOME' XDG_DATA_HOME='$XDG_DATA_HOME' XDG_RUNTIME_DIR='$XDG_RUNTIME_DIR' '$BIN' log --kind sync -n 500 | grep -c ' sync ')\" -gt $n0 ]" || return 1
	wait_for 40 pair_idle
}
# settle: let the watcher's own syncs finish
settle() { sleep 2.5; wait_for 40 pair_idle || true; }
mode_of() { stat -c %a "$1"; }
private() { # no group/other access
	local m
	m="$(mode_of "$1")"
	[ "${m: -2}" = "00" ]
}

# ---- 1. daemon, no config ---------------------------------------------------
echo "sandbox: $SB"
rm -f "$CFG"
"$BIN" run >"$SB/daemon.log" 2>&1 &
DAEMON_PID=$!
if wait_for 15 grep -q 'CloudFerry is running' "$SB/daemon.log"; then
	cfq status
	if kill -0 "$DAEMON_PID" 2>/dev/null && echo "$OUT" | has -i 'no config file'; then
		pass "1 daemon without config: runs, status answers with the set-up hint"
	else
		fail "1 daemon without config: status said: $(echo "$OUT" | head -2 | tr '\n' ' ')"
	fi
else
	fail "1 daemon without config: did not start in 15 s: $(head -c 200 "$SB/daemon.log")"
fi
stop_daemon

# ---- 2. home-mode pair + fake home -----------------------------------------
cat >"$CFG" <<TOML
[daemon]
rclone_config = "$RCCONF"

[[pair]]
name = "sb"
home_mode = true
provider = "icloud"
remote = "cfsandbox"
remote_path = "CF"
debounce = "1s"
max_wait = "2s"
TOML
chmod 600 "$CFG"
H="$HOME_DIR"
mkdir -p "$H/Documents/Work/deep" "$H/Documents/Bulk" "$H/Pictures" "$H/Downloads" "$H/Other" "$H/.ssh"
echo "readme" >"$H/Documents/readme.txt"
echo "work" >"$H/Documents/Work/plan.txt"
echo "deep" >"$H/Documents/Work/deep/d.txt"
echo "umlaut" >"$H/Documents/Work/Übersicht für Ärzte (Ünï).txt"
echo "spaces" >"$H/Documents/my file with spaces.txt"
for i in $(seq 1 14); do echo "bulk $i" >"$H/Documents/Bulk/b$i.txt"; done
echo "pic" >"$H/Pictures/p.jpg"
echo "dl" >"$H/Downloads/setup.bin"
echo "other" >"$H/Other/o.txt"
echo "top1" >"$H/top1.txt"
echo "top2" >"$H/top 2 ñ.txt"
echo "SECRET-KEY" >"$H/.ssh/id_fake"
chmod 600 "$H/.ssh/id_fake"
echo "alias ll=ls" >"$H/.bashrc"
"$BIN" run >"$SB/daemon.log" 2>&1 &
DAEMON_PID=$!
if wait_for 15 sh -c "'$BIN' status sb 2>&1 | grep -q 'daemon running'"; then
	pass "2 home-mode pair: config written, daemon up, fake home populated"
else
	fail "2 home-mode pair: daemon did not show the pair: $(cf status 2>&1 | head -3 | tr '\n' ' ') $(head -c 300 "$SB/daemon.log")"
fi

# ---- 3. folders home --------------------------------------------------------
cfq folders home sb
LIST="$OUT"
if echo "$LIST" | has '^Documents' && echo "$LIST" | has '^Other' && echo "$LIST" | has '^Pictures' &&
	echo "$LIST" | has '^Downloads' && echo "$LIST" | has 'files in your home' &&
	! echo "$LIST" | has '\.ssh\|\.bashrc'; then
	pass "3 folders home: lists visible folders and the files entry, no hidden entries"
else
	fail "3 folders home: unexpected list: $(echo "$LIST" | tr '\n' '|')"
fi
# sizes: the list has a NOTE column; the CLI shows "N file(s)" for the files entry only
if echo "$LIST" | grep -Eqi '[0-9]+ ?(B|KB|KiB|MB|bytes)\b'; then
	pass "3b folders home shows sizes"
else
	skip "3b folders home sizes: the CLI list has no size column (only the files entry shows a file count); the API may carry sizes but the CLI does not print them"
fi

# ---- 4. switch on Documents -------------------------------------------------
if cfq folders home on --yes sb Documents && echo "$OUT" | has 'is on'; then
	:
fi
if exists "$CF_CLOUD/Documents/readme.txt" && exists "$CF_CLOUD/Documents/Work/deep/d.txt" &&
	exists "$CF_CLOUD/Documents/Work/Übersicht für Ärzte (Ünï).txt" && exists "$CF_CLOUD/Documents/my file with spaces.txt"; then
	pass "4a switch on Documents: all files, subfolders, spaces and non-ASCII names are in the cloud"
else
	fail "4a switch on Documents: files missing in the cloud: $(echo "$OUT" | tail -2 | tr '\n' ' ') cloud=$(cd "$CF_CLOUD" && find . | head -20 | tr '\n' ' ')"
fi
if absent "$CF_CLOUD/.ssh" && absent "$CF_CLOUD/.bashrc" && absent "$CF_CLOUD/Other" && absent "$CF_CLOUD/Pictures" && absent "$CF_CLOUD/Downloads" &&
	! grep -rq 'SECRET-KEY' "$CLOUD"; then
	pass "4b nothing from .ssh, .bashrc, Other, Pictures, Downloads is in the cloud"
else
	fail "4b data that was not switched on reached the cloud: $(cd "$CLOUD" && find . | tr '\n' ' ')"
fi

# ---- 5. home files ----------------------------------------------------------
cfq folders home files on --yes sb
if exists "$CF_CLOUD/top1.txt" && exists "$CF_CLOUD/top 2 ñ.txt" && absent "$CF_CLOUD/.bashrc" && absent "$CF_CLOUD/.ssh"; then
	pass "5 home files on: visible top-level files are in the cloud, hidden ones are not"
else
	fail "5 home files on: $(echo "$OUT" | tail -2 | tr '\n' ' ') cloud top=$(ls -A "$CF_CLOUD" | tr '\n' ' ')"
fi

if [ "$APP" = 1 ]; then
	if [ -x "$APPBIN" ]; then
		"$APPBIN" >"$SB/app.log" 2>&1 &
		APP_PID=$!
		echo "The app runs in the sandbox (fake home $HOME). Look around, then press Enter to continue."
		read -r _ || true
	else
		echo "--app: $APPBIN is not built (run make app); skipping the app"
	fi
fi
settle

# ---- 6. edits both ways -----------------------------------------------------
echo "local edit" >"$H/Documents/readme.txt"
if wait_for 20 has_content "$CF_CLOUD/Documents/readme.txt" "local edit"; then
	pass "6a local edit reaches the cloud"
elif do_sync && has_content "$CF_CLOUD/Documents/readme.txt" "local edit"; then
	pass "6a local edit reaches the cloud (after an explicit sync)"
else
	fail "6a local edit did not reach the cloud: cloud has '$(cat "$CF_CLOUD/Documents/readme.txt" 2>&1)'"
fi
echo "cloud edit" >"$CF_CLOUD/Documents/Work/plan.txt"
do_sync || true
if wait_for 10 has_content "$H/Documents/Work/plan.txt" "cloud edit"; then
	pass "6b cloud edit reaches the local folder after a sync"
else
	fail "6b cloud edit did not reach local: local has '$(cat "$H/Documents/Work/plan.txt" 2>&1)'"
fi
settle

# ---- 7. conflict: the newer version wins, the older goes to the trash (D-051) --
# The default is conflicts = "newest". Times are set explicitly: the cloud copy is
# newer, so the local version is the loser and must end in CloudFerry's trash.
echo "local version" >"$H/Documents/Work/deep/d.txt"
echo "cloud version" >"$CF_CLOUD/Documents/Work/deep/d.txt"
touch -d '2 hours ago' "$H/Documents/Work/deep/d.txt"
touch -d '1 hour ago' "$CF_CLOUD/Documents/Work/deep/d.txt"
do_sync || true
settle
do_sync || true # the second sync removes the renamed copy from the cloud
settle
nloc="$(find "$H/Documents/Work/deep" -type f | wc -l)"
ncld="$(find "$CF_CLOUD/Documents/Work/deep" -type f | wc -l)"
cfq trash list sb
TL7="$OUT"
if has_content "$H/Documents/Work/deep/d.txt" "cloud version" && has_content "$CF_CLOUD/Documents/Work/deep/d.txt" "cloud version" \
	&& [ "$nloc" = "$ncld" ] && ! ls "$H/Documents/Work/deep" | has 'conflict'; then
	pass "7a conflict: the newer (cloud) version won on both sides, no conflict copy left ($nloc file(s): $(ls "$H/Documents/Work/deep" | tr '\n' ' '))"
else
	fail "7a conflict: local has $(ls "$H/Documents/Work/deep" | tr '\n' ' ') d.txt='$(cat "$H/Documents/Work/deep/d.txt" 2>&1)', cloud has $(ls "$CF_CLOUD/Documents/Work/deep" | tr '\n' ' ')"
fi
RUN7="$(echo "$TL7" | awk '/Documents\/Work\/deep\/d.txt/ {print $1}' | sort | tail -1)"
if [ -n "$RUN7" ]; then
	cfq trash restore sb "$RUN7" "Documents/Work/deep/d.txt"
	RESTORED="$(find "$H/Documents/Work/deep" -name 'd.restored*.txt' | head -1)"
	if [ -n "$RESTORED" ] && has_content "$RESTORED" "local version"; then
		pass "7b the older (local) version is in the trash and restores with its content"
		rm -f "$RESTORED" # the next sync would upload it; keep the later steps simple
	else
		fail "7b trash restore of the older version: $(echo "$OUT" | head -2 | tr '\n' ' ')"
	fi
else
	fail "7b the older version is not in the trash: $(echo "$TL7" | tr '\n' '|')"
fi
cfq log --kind conflict
if echo "$OUT" | has 'replaced-cloud' && echo "$OUT" | has 'd.txt'; then
	pass "7c the log says the newer cloud version replaced the older one"
else
	fail "7c log --kind conflict: $(echo "$OUT" | head -3 | tr '\n' ' ')"
fi
settle

# ---- 8. deletes and the trash -----------------------------------------------
# CloudFerry's trash (FR-9, I3) holds what a SYNC removes or overwrites on this
# computer. A file you delete yourself is gone from the cloud copy (iCloud's own
# Recently Deleted holds it); a file deleted in the cloud goes to the local trash.
settle
rm -f "$H/Documents/my file with spaces.txt" "$H/Documents/Work/Übersicht für Ärzte (Ünï).txt"
do_sync || true
settle
if absent "$CF_CLOUD/Documents/my file with spaces.txt" && absent "$CF_CLOUD/Documents/Work/Übersicht für Ärzte (Ünï).txt"; then
	pass "8a 2 local deletes pass the guard and reach the cloud"
else
	fail "8a 2 local deletes did not reach the cloud"
fi
echo "second cloud-side file" >"$CF_CLOUD/Documents/Work/deep/e8.txt"
do_sync || true
settle
rm -f "$CF_CLOUD/Documents/Work/plan.txt" "$CF_CLOUD/Documents/Work/deep/e8.txt"
do_sync || true
settle
cfq trash list sb
TL="$OUT"
if absent "$H/Documents/Work/plan.txt" && echo "$TL" | has 'Documents/Work/plan.txt' && echo "$TL" | has -F "deep/e8.txt"; then
	pass "8b 2 cloud deletes pass the guard; both files left this computer through CloudFerry's trash (trash list shows them)"
else
	fail "8b cloud deletes: local plan.txt exists=$(exists "$H/Documents/Work/plan.txt" && echo yes || echo no); trash=$(echo "$TL" | tr '\n' '|')"
fi
RUNID="$(echo "$TL" | awk '/Documents\/Work\/plan.txt/ {print $1}' | sort | tail -1)"
if [ -n "$RUNID" ]; then
	cfq trash restore sb "$RUNID" "Documents/Work/plan.txt"
	if wait_for 10 has_content "$H/Documents/Work/plan.txt" "cloud edit"; then
		pass "8c trash restore: the file is back with its content"
	else
		fail "8c trash restore: file not back or wrong content; restore said: $(echo "$OUT" | head -2 | tr '\n' ' ')"
	fi
else
	fail "8c trash restore: no run id in trash list"
fi
settle

# ---- 9. delete guard --------------------------------------------------------
# make sure the 14 bulk files are in the cloud first
do_sync || true
settle
BEFORE="$(count_files "$CF_CLOUD/Documents/Bulk")"
for i in $(seq 1 12); do rm -f "$H/Documents/Bulk/b$i.txt"; done
sleep 1
do_sync || true
# the guard stops the sync: give the daemon time, then look at the cloud and at status
sleep 3
AFTER="$(count_files "$CF_CLOUD/Documents/Bulk")"
cfq status sb
ST="$OUT"
if [ "$BEFORE" = 14 ] && [ "$AFTER" = 14 ] && echo "$ST" | has -i 'delet\|blocked\|stopped\|confirm'; then
	pass "9a delete guard: 12 of 14 deletes held back (cloud still has $AFTER), status says: $(echo "$ST" | grep -i 'delet\|blocked\|stopped\|confirm' | head -1 | sed 's/^ *//')"
else
	fail "9a delete guard: cloud files before=$BEFORE after=$AFTER; status: $(echo "$ST" | tr '\n' '|')"
fi
do_sync --confirm-deletes || true
settle
AFTER2="$(count_files "$CF_CLOUD/Documents/Bulk")"
LOCAL2="$(count_files "$H/Documents/Bulk")"
if [ "$AFTER2" = 2 ] && [ "$LOCAL2" = 2 ]; then
	pass "9b sync --confirm-deletes applies the 12 deletes: cloud has $AFTER2 files left, local $LOCAL2"
else
	fail "9b after --confirm-deletes: cloud has $AFTER2, local $LOCAL2 (want 2 and 2)"
fi
# the same guard in the other direction: the cloud loses 12 of 14 files
for i in $(seq 1 14); do echo "again $i" >"$H/Documents/Bulk/c$i.txt"; done
do_sync || true
settle
cnt_local_before="$(count_files "$H/Documents/Bulk")"
for i in $(seq 1 12); do rm -f "$CF_CLOUD/Documents/Bulk/c$i.txt"; done
do_sync || true
sleep 3
if [ "$(count_files "$H/Documents/Bulk")" = "$cnt_local_before" ] && cf status sb 2>&1 | has -i 'too many deletes'; then
	pass "9c delete guard also stops mass deletes coming from the cloud (local files untouched)"
else
	fail "9c cloud-side mass delete: local has $(count_files "$H/Documents/Bulk") files (was $cnt_local_before); status: $(cf status sb 2>&1 | grep -i reason | head -1)"
fi
do_sync --confirm-deletes || true
settle
cfq trash list sb
NTRASH="$(echo "$OUT" | grep -c 'Bulk/c' || true)"
if [ "$NTRASH" -ge 12 ] && [ "$(count_files "$H/Documents/Bulk")" = "$((cnt_local_before - 12))" ]; then
	pass "9d --confirm-deletes applied it: the 12 files left this computer through the trash ($NTRASH in trash list)"
else
	fail "9d after --confirm-deletes: trash has $NTRASH Bulk/c files (want 12), local $(count_files "$H/Documents/Bulk")"
fi

# ---- 10. new folders --------------------------------------------------------
mkdir -p "$CF_CLOUD/FromPhone"
echo "iphone" >"$CF_CLOUD/FromPhone/img1.txt"
mkdir -p "$H/NewLocal"
echo "newlocal" >"$H/NewLocal/n.txt"
do_sync || true
settle
cfq folders home sb
FL="$OUT"
if has_content "$H/FromPhone/img1.txt" "iphone" && echo "$FL" | grep -E '^FromPhone +on' >/dev/null; then
	pass "10a new cloud folder: appears in the fake home and is on"
else
	fail "10a new cloud folder: local exists=$(exists "$H/FromPhone/img1.txt" && echo yes || echo no); list: $(echo "$FL" | grep -i FromPhone | tr '\n' ' ')"
fi
if echo "$FL" | grep -E '^NewLocal +off' >/dev/null && absent "$CF_CLOUD/NewLocal"; then
	pass "10b new local folder: listed off, not in the cloud"
else
	fail "10b new local folder: list: $(echo "$FL" | grep -i NewLocal | tr '\n' ' ') in cloud=$(exists "$CF_CLOUD/NewLocal" && echo yes || echo no)"
fi

# ---- 11. switch off ---------------------------------------------------------
cfq folders home off sb Documents
if exists "$H/Documents/readme.txt" && exists "$CF_CLOUD/Documents/readme.txt"; then
	pass "11a switch Documents off: local and cloud files both stay"
else
	fail "11a switch off lost files: local=$(exists "$H/Documents/readme.txt" && echo y || echo n) cloud=$(exists "$CF_CLOUD/Documents/readme.txt" && echo y || echo n); said: $(echo "$OUT" | head -2 | tr '\n' ' ')"
fi
rm -rf "$H/Documents"
do_sync || true
settle
if absent "$H/Documents" && exists "$CF_CLOUD/Documents/readme.txt"; then
	pass "11b switched off, deleted locally, synced: the folder does not come back, the cloud copy is untouched"
else
	fail "11b folder came back or the cloud lost it: local=$(exists "$H/Documents" && echo back || echo gone) cloud=$(exists "$CF_CLOUD/Documents/readme.txt" && echo kept || echo gone)"
fi

# ---- 12. link is refused ----------------------------------------------------
if out="$(cf link --yes sb 2>&1 </dev/null)"; then
	fail "12 link on a home-mode pair was accepted: $(echo "$out" | head -2 | tr '\n' ' ')"
else
	pass "12 link on a home-mode pair is refused: $(echo "$out" | head -1)"
fi

# ---- 13. private files ------------------------------------------------------
bad=""
for f in "$XDG_STATE_HOME/cloudferry/history.db" "$CFG"; do
	[ -e "$f" ] || { bad="$bad $f(missing)"; continue; }
	private "$f" || bad="$bad $f($(mode_of "$f"))"
done
for d in "$XDG_STATE_HOME/cloudferry"; do
	private "$d" || bad="$bad $d($(mode_of "$d"))"
done
for f in "$XDG_STATE_HOME"/cloudferry/journal*; do
	[ -f "$f" ] && { private "$f" || bad="$bad $f($(mode_of "$f"))"; }
done
if [ -z "$bad" ]; then
	pass "13 private files: history.db, config, state dir and journal are not group/world accessible"
else
	fail "13 files readable by others:$bad"
fi

# ---- summary ----------------------------------------------------------------
echo
echo "summary: $NPASS passed, $NFAIL failed, $NSKIP skipped in $((SECONDS - T0)) s"
[ "$NFAIL" -eq 0 ]
