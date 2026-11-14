# FX-1 Edges from the fault tests

1. **rclone dies with the daemon.** On Linux, rclone bisync children get `Pdeathsig = SIGTERM` (the same graceful stop as a cancel; the next run recovers via `--resilient --recover`). The OS thread is pinned during start (Go caveat). A killed daemon no longer leaves rclone running: the restart converges in about 4 s instead of waiting 30 s.
2. **Look-alike names (NFC vs NFD).** When a non-ASCII file changes, the daemon reads that one folder for siblings whose names are equal after NFC normalization. On a clash: notification (at most once a day per name), history error, both files marked `error` in the file status. Message: "Two files in <folder> have names that look the same (<name>). rclone can only sync one of them: rename one." Nothing is renamed. New dependency: golang.org/x/text (unicode/norm).

**Tests.** 6 new (incl. child dies with parent, by exact PIDs; e2e asserts the warning). Merged cleanly; gofmt, vet (linux + windows), `go test ./...` incl. e2e: clean (Planner run).

**Known limit.** A clash already on disk before the daemon starts is found when a file in that folder next changes.
