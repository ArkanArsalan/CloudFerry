# Spike #13: rclone and locking on Windows

Question: can rclone be stopped gently on Windows, and can two processes be kept from syncing at once?
**Answer: yes to both.** One finding about names that differ only in capitals needs work before Windows ships (§3).

Measured on GitHub's `windows-latest` (Windows Server 2025, administrator account) with rclone 1.75.2:
[run 52683905558](https://github.com/ArkanArsalan/CloudFerry/actions/runs/52683905558). The tests are
`TestWindows*` in `internal/engine/rclonecmd` and `cmd/cloudferry`. The run of the same kind of tests against the old
stubs fails: [run 52681892626](https://github.com/ArkanArsalan/CloudFerry/actions/runs/52681892626).

## 1. Proven

| Piece | How | Result |
|---|---|---|
| Gentle stop | Ctrl+Break to rclone's own process group during a 50 MB `bisync` at 1 MB/s | rclone reports `Graceful shutdown completed successfully`, exits with code 1 after 31.1 s, removes its `.lck` and partial file; the next run with `--resilient --recover` (no `--resync`) makes both folders equal |
| Lock of a running rclone | `ClearStaleLock` during that transfer | not removed |
| rclone ends with the daemon | job object with `KILL_ON_JOB_CLOSE`, parent killed | child ended after 7 ms |
| No window | daemon started with `DETACHED_PROCESS` and with `CREATE_NO_WINDOW` | no new visible window; Ctrl+Break reaches the child. A control with a new console does see a window |
| One process per pair | `LockFileEx` on the byte at offset 1<<30 | second process gets no lock, reads PID and role; free at once after the holder is killed |
| Stale lock | dead PID, and the PID of a program that is not rclone | removed |
| "Sync now" | named event `Local\CloudFerry-sync-<pid>` | delivered once per request |

Notes:
- **The stop takes 31 s, not under 15 s.** rclone gives running transfers 30 s; on Linux the same scenario takes
  31.0 s (D-028 already allows 35 s). The test limit is `DefaultStopTimeout` (35 s), so about 4 s remain.
- **`AllocConsole` cannot be used.** With Windows Terminal as the terminal program, `AllocConsole` followed by
  hiding the window left a `CASCADIA_HOSTING_WINDOW_CLASS` window on screen
  ([run 52682371447](https://github.com/ArkanArsalan/CloudFerry/actions/runs/52682371447)). A process without a
  console therefore starts `cmd.exe` with `CREATE_NO_WINDOW`, attaches to its console and ends it. If the daemon is
  itself started with `CREATE_NO_WINDOW`, this step is not needed.
- **No gap in the job.** The child starts suspended, is put in the job and only then resumed. A parent that dies in
  between leaves a suspended process that never runs.

## 2. Not proven

- Windows 10 (1809+) and Windows 11, and an account without administrator rights. Only Server 2025 ran.
- A whole `Runner.Sync` with a cancelled context: the tests call `startChild` and `terminate` with the product's
  arguments, but not the product's environment (`buildEnv` still drops Windows variables).
- A slow disk or network where the stop needs more than 35 s: rclone is then killed and the next run recovers.
- Ctrl+C in a terminal running `cloudferry run`, sign-out and shutdown of Windows.
- rclone calls that do not go through `startChild` (listing, version, cloud file actions) are not in the job, as they
  have no parent-death signal on Linux either.

## 3. Names that differ only in capitals

A cloud folder was made case sensitive with `fsutil file setCaseSensitiveInfo` and given `a.txt` and `A.txt`.

| Start | What `bisync` did | Outcome of the classifier |
|---|---|---|
| Both new | copied only `A.txt` to the computer, exit 0 | `DuplicateNames` on every run |
| `a.txt` already synced, `A.txt` added | **replaced the local file with `A.txt`**, old version in the trash, exit 7 | run 1 `NeedsRelink`, later runs `DuplicateNames` |
| The same in a folder with no other file | nothing (delete guard) | `DeleteGuard` |

The cloud was never changed and no version was lost. But the spec says the folder stops "before anything is
overwritten", and the existing signal cannot do that:
- it speaks only after the run has already replaced the local file;
- `duplicatePlace` (`cmd/cloudferry/app.go`) returns "" for iCloud and OneDrive, which drops the signal for them.

Windows therefore needs its own check of the cloud listing before `bisync` runs (plan task 5). Not tested: what a
re-link does in the `NeedsRelink` state; it must not be offered until that is known.
