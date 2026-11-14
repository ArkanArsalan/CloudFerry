# FS-2 Per-file errors from rclone's JSON `object` field (FR-20 follow-up)

**What changed.** New `engine.Result.ErrorPaths`: pair-relative paths from error/critical JSON log lines that carry an `object` (real bisync output: already pair-relative on both sides; `*local.Fs` objects skipped; cleaned, de-duplicated, capped at 1000). The units merger prefixes them with the folder. The file-status tracker uses only these; the old guess from message text is removed (it could mark a file literally named after rclone's message). The NFC/NFD clash paths are still merged in.

**Tests.** 4 areas incl. a real rclone run with an unreadable temp file → exactly that file shows `error`. gofmt, vet (linux + windows), `go test ./...`: clean (Planner run).

**Note.** An unreadable file makes bisync abort with a critical IO error (pair outcome NeedsRepair, as before); the file is now marked `error` precisely.
