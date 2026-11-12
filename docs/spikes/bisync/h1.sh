#!/bin/bash
# Scenario H: interruption. usage: h1.sh SPIKE SIGNAL   (KILL|TERM|INT)
SPIKE=${1:?spike dir}; SIG=${2:?signal}; case $SIG in KILL|TERM|INT|TERM2) ;; *) echo "signal must be KILL, TERM, INT or TERM2"; exit 2;; esac; source "$(dirname "$0")/lib.sh"
sh() { strip | cut -c1-260; }
linked 13
head -c 100000000 /dev/urandom > "$SPIKE/s13/local/big1.bin"; head -c 100000000 /dev/urandom > "$SPIKE/s13/local/big2.bin"; echo small > "$SPIKE/s13/local/small.txt"
echo "remote-side new file" > "$SPIKE/s13/remote/fromremote.txt"
echo "################ H-$SIG: start bisync with --bwlimit 4M, send SIG$SIG after 3 s"
# rclone is started as a background child that exec's rclone, so $! is rclone's own PID; only that PID is ever signalled
( rc_exec bisync "$L" "$R" $(BASEFLAGS) --bwlimit 4M > "$SPIKE/out/h-run1.log" 2>&1 ) & PID=$!
sleep 3
echo "rclone pid=$PID"
T0=$(date +%s); case $SIG in TERM2) kill -TERM "$PID"; sleep 2; kill -TERM "$PID";; *) kill -"$SIG" "$PID";; esac; for i in $(seq 1 60); do kill -0 "$PID" 2>/dev/null || break; sleep 1; done; echo "seconds from SIG$SIG until process gone: $(( $(date +%s) - T0 ))"; kill -0 "$PID" 2>/dev/null && { echo "STILL RUNNING, sending KILL"; kill -9 "$PID"; }
wait "$PID"; echo "[exit $?]" >> "$SPIKE/out/h-run1.log"
sed 's/\x1b\[[0-9;]*m//g' "$SPIKE/out/h-run1.log" | grep -vE "Setting --ignore|Comparison|^\{|^\}|Modtime|Size\"|Checksum|HashType|NoSlow|SlowHash|DownloadHash" | grep -E "ERROR|NOTICE|WARN|exit|Copied|signal|lock|interrupt|Interrupt|Stopping|Failed" | sh | tail -15
echo "--- files after interruption:"; tree "$L" | sh; tree "$R" | sh; echo "--- workdir:"; ls -la "$W" | sed 's|^|  |' | sh
for f in "$W/"*.lck; do [ -e "$f" ] && { echo "--- lock file $f:"; cat "$f"; echo; }; done
