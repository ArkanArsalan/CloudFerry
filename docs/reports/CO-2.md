# CO-2 Carry-over fixes (M-R2 QA, T-0.2.8)

- Per-file error paths skip the root object ".".
- Syncer engine result send: already safe (`done` is buffered, one run at a time); comment + test added.
- `folders disable`: a failure to move the fresh whole-pair listings aside is now reported, not ignored.
- Look-alike (NFC/NFD) names: a bounded background scan at daemon start (≤ 20 000 folders or 30 s, breadth first; skips ignored names, symlinks and other file systems; reuses the watcher's rules) finds clashes that existed before start. It never delays start-up or a sync.

Checks (Planner run): gofmt, vet (linux + windows), `go test ./...`: clean.
