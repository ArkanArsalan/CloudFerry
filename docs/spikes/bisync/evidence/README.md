Trimmed evidence for the observations added in the 2026-11-12 review of docs/spikes/bisync.md.
Each file is a few lines of real rclone 1.75.2 output (local directory to local directory, isolated as in ../lib.sh),
with paths shortened (`local/` and `remote/` are the two sides) and noise lines removed.
"reviewer" = observed by the reviewer with his own scripts; the same scenarios are now scripted as ../r1.sh .. ../r6.sh.
Scripts: r1 delete guard, r2 suffix/resilient, r3 changing files/trash symlink/filters md5, r4 mtime/backend flag/path length,
r5 trash on another filesystem, r6 mount inside the folder (r5 and r6 need `unshare -rm`).
