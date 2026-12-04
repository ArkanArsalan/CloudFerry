#!/usr/bin/env bash
# CloudFerry sandbox test of newer features (part of `make selftest`), with the real built binary: auto-start (D-052),
# rename and switch of the cloud folder (D-054), sign out (D-053). Own-config mode
# like a real install; a local folder is "iCloud". Never touches real dirs or keyring.
set -uo pipefail
# has: grep -q on a pipe. It reads all input first: a plain `cmd | grep -q` quits at the
# first match, cmd then dies of SIGPIPE, and pipefail reports the match as a failure.
has() { local all; all=$(cat); grep -q "$@" <<<"$all"; }
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"; BIN="$REPO/bin/cloudferry"
[ -x "$BIN" ] || (cd "$REPO" && make build)
REAL_HOME="$HOME"
SB="$(mktemp -d /tmp/cfnf.XXXXXX)"
export HOME="$SB/home" XDG_CONFIG_HOME="$SB/xc" XDG_STATE_HOME="$SB/xs" XDG_DATA_HOME="$SB/xd"
export XDG_RUNTIME_DIR="$SB/xr" XDG_CACHE_HOME="$SB/xk"
export DBUS_SESSION_BUS_ADDRESS="unix:path=$SB/no-bus"   # no Secret Service: the real keyring is never reached
unset RCLONE_CONFIG RCLONE_FORCE RCLONE_MAX_DELETE RCLONE_PASSWORD_COMMAND RCLONE_CONFIG_PASS
mkdir -p "$HOME" "$XDG_CONFIG_HOME/cloudferry" "$XDG_STATE_HOME" "$XDG_DATA_HOME" "$XDG_CACHE_HOME" "$XDG_RUNTIME_DIR" "$SB/cloud/CF"
chmod 700 "$XDG_RUNTIME_DIR"
[ "$HOME" != "$REAL_HOME" ] && case "$HOME" in /tmp/cfnf.*) true ;; *) false ;; esac || { echo "SAFETY: not a sandbox"; exit 3; }
C="$SB/cloud"; H="$HOME"; RC="$XDG_CONFIG_HOME/cloudferry/rclone.conf"; CFG="$XDG_CONFIG_HOME/cloudferry/config.toml"
cat >"$RC" <<EOF
[cf-sb]
type = alias
remote = $C
apple_id = me@example.com
password = FAKE-OBSCURED
trust_token = FAKE-TOKEN
cookies = FAKE-COOKIE

[other]
type = local
password = KEEP-ME
EOF
chmod 600 "$RC"
[ "$(rclone --config "$RC" listremotes | tr '\n' ' ')" = "cf-sb: other: " ] || { echo "SAFETY: sandbox rclone config"; exit 3; }
cat >"$CFG" <<EOF
[[pair]]
name = "sb"
home_mode = true
provider = "icloud"
remote_path = "CF"
debounce = "1s"
max_wait = "2s"
EOF
mkdir -p "$H/Documents/Work" "$H/Pictures" "$H/.ssh"
echo readme >"$H/Documents/readme.txt"; echo plan >"$H/Documents/Work/plan.txt"; echo pic >"$H/Pictures/p.jpg"
echo top >"$H/top.txt"; echo SECRET >"$H/.ssh/id"

SOCK="$XDG_RUNTIME_DIR/cloudferry/daemon.sock"; P=0 F=0
pass() { P=$((P+1)); echo "PASS  $*"; }
fail() { F=$((F+1)); echo "FAIL  $*"; }
api() { curl -s --unix-socket "$SOCK" -X "$1" "http://x$2" ${3:+-H 'Content-Type: application/json' -d "$3"}; }
fstate() { api GET /v1/pairs/sb/home-folders | python3 -c "
import sys,json; d=json.load(sys.stdin); fs=d if isinstance(d,list) else d.get('folders',[])
if '$1'=='': print((d.get('root_files') or {}).get('state','missing') if isinstance(d,dict) else 'missing')
else: print(next((f.get('state','') for f in fs if f.get('name')=='$1'),'missing'))"; }
waitstate() { for _ in $(seq 1 60); do s=$(fstate "$1"); case " $2 " in *" $s "*) echo "$s"; return 0 ;; esac; sleep 1; done; echo "$s"; return 1; }
tree() { (cd "$1" 2>/dev/null && find . -type f ! -name '.cloudferry-marker' | LC_ALL=C sort | xargs -r -d '\n' sha256sum) | sha256sum | cut -c1-16; }
ltree() { (cd "$H" && find Documents Pictures Music top.txt -type f 2>/dev/null | LC_ALL=C sort | xargs -r -d '\n' sha256sum) | sha256sum | cut -c1-16; }
waitfile() { for _ in $(seq 1 30); do [ -e "$1" ] && return 0; sleep 1; done; return 1; }

"$BIN" run >"$SB/daemon.log" 2>&1 & DPID=$!
trap 'kill $DPID 2>/dev/null; wait $DPID 2>/dev/null' EXIT
for _ in $(seq 1 30); do grep -q 'CloudFerry is running' "$SB/daemon.log" && break; sleep 0.5; done
grep -q 'CloudFerry is running' "$SB/daemon.log" || { echo "daemon did not start"; tail "$SB/daemon.log"; exit 1; }

# A. auto-start (D-052), with the home files switched on first (the bug found in this run)
api POST /v1/pairs/sb/home-files/check '{}' >/dev/null
s=$(waitstate "" "on"); [ "$s" = on ] && waitfile "$C/CF/top.txt" && pass "A1 home files: clean check started by itself, top.txt is in the cloud" || fail "A1 home files state $s"
api POST /v1/pairs/sb/home-folders/Documents/check '{}' >/dev/null
s=$(waitstate Documents "on"); [ "$s" = on ] && waitfile "$C/CF/Documents/Work/plan.txt" && pass "A2 Documents: clean check started by itself while the home files are on (regression fixed)" || fail "A2 Documents state $s"
mkdir -p "$C/CF/Pictures"; echo "cloud pic" >"$C/CF/Pictures/p.jpg"; touch -d '2 days ago' "$C/CF/Pictures/p.jpg"
api POST /v1/pairs/sb/home-folders/Pictures/check '{}' >/dev/null
s=$(waitstate Pictures "checked on"); sleep 2; s=$(fstate Pictures)
[ "$s" = checked ] && [ "$(cat "$C/CF/Pictures/p.jpg")" = "cloud pic" ] && [ "$(cat "$H/Pictures/p.jpg")" = pic ] && pass "A3 Pictures: a file would be replaced, so it waits for Start; nothing changed" || fail "A3 Pictures state $s"
tok=$(api GET /v1/pairs/sb/home-folders | python3 -c "import sys,json; d=json.load(sys.stdin); print([f for f in d['folders'] if f['name']=='Pictures'][0]['check']['result']['token'])")
api POST /v1/pairs/sb/home-folders/Pictures/apply "{\"token\":\"$tok\"}" >/dev/null
s=$(waitstate Pictures on); [ "$s" = on ] && [ "$(cat "$C/CF/Pictures/p.jpg")" = pic ] && "$BIN" trash list 2>/dev/null | has 'p.jpg' && pass "A4 Start pressed: the newer (local) version won, the older cloud copy is in CloudFerry's trash" || fail "A4 Pictures after Start: $s"

# B. rename (D-054 a)
"$BIN" sync sb >/dev/null 2>&1; sleep 1
C0=$(tree "$C/CF"); L0=$(ltree)
out=$("$BIN" cloud-folder rename sb "CF Renamed" 2>&1); rc=$?
[ $rc = 0 ] && [ ! -e "$C/CF" ] && [ "$(tree "$C/CF Renamed")" = "$C0" ] && grep -q 'remote_path = "CF Renamed"' "$CFG" && pass "B1 rename: 'CF' is now 'CF Renamed' in the cloud, same files, settings updated" || fail "B1 rename rc=$rc: $out"
echo after >"$H/Documents/after.txt"; "$BIN" sync sb >/dev/null 2>&1
waitfile "$C/CF Renamed/Documents/after.txt" && [ ! -e "$C/CF" ] && pass "B2 next sync: a new file reaches the renamed folder; the old name is not recreated" || fail "B2 sync after rename"
! find "$H" "$C" -name '*conflict*' | has . && pass "B3 no conflict copies anywhere after the rename" || fail "B3 conflict copies appeared"
grep -q -- '--resync' "$SB/daemon.log" && fail "B4 a full re-compare ran after the rename" || pass "B4 no full re-compare was needed after the rename (sync records moved)"
"$BIN" cloud-folder rename sb "CF Renamed" >/dev/null 2>&1 && fail "B5 same name accepted" || pass "B5 renaming to the current name is refused"
mkdir -p "$C/Taken"; "$BIN" cloud-folder rename sb "taken" >/dev/null 2>&1 && fail "B6 existing name accepted" || pass "B6 renaming onto an existing folder (other capitals) is refused, nothing moved"; [ -d "$C/Taken" ] && [ -d "$C/CF Renamed" ] && rmdir "$C/Taken"

# C. switch (D-054 b)
L1=$(ltree); R1=$(tree "$C/CF Renamed")
out=$("$BIN" cloud-folder switch sb "CF New" 2>&1); rc=$?
[ $rc = 0 ] && [ -d "$C/CF New" ] && pass "C1 switch: 'CF New' is created in the cloud" || fail "C1 switch rc=$rc: $out"
s=$(waitstate Documents on); [ "$s" = on ] && waitfile "$C/CF New/Documents/after.txt" && pass "C2 Documents was checked again and started by itself: its files are in 'CF New'" || fail "C2 Documents state $s"
[ "$(tree "$C/CF Renamed")" = "$R1" ] && pass "C3 the old folder 'CF Renamed' is untouched" || fail "C3 old folder changed"
[ "$(ltree)" = "$L1" ] && pass "C4 no file on this computer changed or was deleted by the switch" || fail "C4 local files changed"

# D. sign out (D-053)
sleep 3; L2=$(ltree); N2=$(tree "$C/CF New")
out=$("$BIN" signout sb 2>&1); rc=$?
[ $rc = 0 ] && pass "D1 sign out succeeded" || fail "D1 signout rc=$rc: $out"
grep -qE 'FAKE-(OBSCURED|TOKEN|COOKIE)' "$RC" && fail "D2 a sign-in line is still in the config: $(grep FAKE "$RC")" || pass "D2 the password, trust token and cookies are gone from CloudFerry's iCloud settings"
grep -q 'apple_id = me@example.com' "$RC" && grep -q 'KEEP-ME' "$RC" && grep -q "remote = $C" "$RC" && pass "D3 everything else stays: the Apple ID, the connection, and another section's password" || fail "D3 too much removed"
echo out >"$H/Documents/while-out.txt"
"$BIN" sync sb >/dev/null 2>&1 && fail "D4 sync accepted while signed out" || pass "D4 Sync now is refused while signed out"
sleep 5; [ ! -e "$C/CF New/Documents/while-out.txt" ] && pass "D5 a change on this computer is not uploaded while signed out (watcher too)" || fail "D5 uploaded while signed out"
"$BIN" cloud-folder rename sb "X" >/dev/null 2>&1 || "$BIN" cloud-folder switch sb "X" >/dev/null 2>&1 && fail "D6 rename/switch accepted while signed out" || pass "D6 rename and switch are refused while signed out"
mkdir -p "$H/Music"; echo m >"$H/Music/m.txt"
api POST /v1/pairs/sb/home-folders/Music/check '{}' | has -i 'sign' && pass "D7 switching a new folder on is refused while signed out" || fail "D7 check accepted while signed out"
rm -rf "$H/Documents/while-out.txt" "$H/Music"
[ "$(ltree)" = "$L2" ] && [ "$(tree "$C/CF New")" = "$N2" ] && pass "D8 every file stays on this computer and in the cloud after sign out" || fail "D8 files changed"
"$BIN" status sb 2>&1 | has -i 'signed out' && pass "D9 status says: $("$BIN" status sb 2>&1 | grep -i 'signed out' | head -1 | sed 's/^ *//' | cut -c1-70)" || fail "D9 status: $("$BIN" status sb 2>&1 | head -4 | tr '\n' ' ')"
kill $DPID; wait $DPID 2>/dev/null
"$BIN" run >>"$SB/daemon.log" 2>&1 & DPID=$!; sleep 4
"$BIN" status sb 2>&1 | has -i 'signed out' && [ ! -e "$C/CF New/Documents/while-out.txt" ] && pass "D10 after a restart it is still signed out and nothing syncs" || fail "D10 after restart"
[ -e "$H/.ssh/id" ] && ! find "$C" -path '*.ssh*' | has . && pass "E1 hidden folders never left this computer" || fail "E1 hidden folder leaked"
kill $DPID 2>/dev/null; wait $DPID 2>/dev/null
echo; echo "summary: $P passed, $F failed"
case "$SB" in /tmp/cfnf.*) rm -rf "$SB" ;; esac
[ "$F" = 0 ]
