# Spike T-0.1.2: rclone bisync behaviour (rclone v1.75.2)

Status: done 2026-11-12. **Revised after review on 2026-11-12.** Covers FR-4, FR-7, FR-8, FR-9, FR-10, FR-11, FR-38 and
PRD risks R3, R4, R7. The design decisions taken from this spike and its review are D-024 to D-028 in `docs/DECISIONS.md`.

What changed in this revision (the first version of this document was wrong or incomplete on these points):
- Conflict names: `--suffix-keep-extension` exists and gives `name.conflictN.ext` (the first version said there was no such option).
- `--max-delete` counts listing entries (files, marker, and directories with `--create-empty-src-dirs`), trips only when
  strictly greater, and is switched off by `--max-delete 100` and by `RCLONE_FORCE=true` in the environment. The claim that a
  folder of 3 files or fewer can never delete anything is removed.
- `--resilient` is required (the first version said it changed no outcome). `--recover` stays, its benefit is not shown.
- The `--resync` "out of sync" failure is deterministic (identical files with mtimes less than 1 s apart), not "intermittent under CPU load".
- Empty-side protection: bisync refuses only a completely empty or missing listing; one remaining file leaves only the delete guard.
- More causes of "Must run --resync": a file changed during the whole run, a directory replaced by a file, a full trash filesystem.
- New findings: trash on another filesystem (works, by copy then delete), a symlinked trash path is accepted and uploaded,
  a mount point inside the sync folder, backend flags change the state file names, a deleted `<filters>.md5` demands a resync,
  `.partial` files are copied in both directions, `file name too long` exits 1 on `--resync`.
- Unverified wording removed ("may need `--size-only`", untested trash filesystem); open questions extended (section 5).
- Scripts hardened and extended (`r1.sh` to `r7.sh`, `README.md`, trimmed `evidence/`), see section 6.

How claims are marked. **[D]** observed by the developer in the first round. **[R]** observed by the reviewer on 2026-11-12
(scripts `r1.sh`..`r6.sh` reproduce them; the developer re-ran them on 2026-11-12 and noted any difference). **[D+R]** both.
**[NT]** not tested or assumed. A claim without a tag in section 4 is [D]. Trimmed outputs are in `docs/spikes/bisync/evidence/`
(cited as E:name); the raw outputs of the first round were kept in a scratch directory that no longer exists and are not
committed: re-run the scripts to regenerate them.

Method and isolation: every rclone call goes through a wrapper (`lib.sh`) that runs `env -i` with a private `HOME`,
`XDG_*` and an empty `RCLONE_CONFIG` under the spike directory; `rclone listremotes` must print nothing and
`rclone config file` must print the spike's own `rclone.conf`, otherwise the script stops. No remote name with a colon was
ever passed, nothing outside the spike directory was touched, `--workdir` was always set.
One harness detail that matters for design (finding 12): bisync names its state files after the two paths, and the
spike directory path alone can be long (117 characters in the first round), so scenario directories are addressed as
`/proc/self/cwd/sN/local` (cwd = spike dir, same physical directories). In the logs below `local/` and `remote/` stand for those paths.

Terms: **Path1** = local folder, **Path2** = cloud folder (here a second local directory). "Resync" = `--resync`.
Exit codes are the process exit status of `rclone bisync`. "Entries" = items in a bisync listing (files, and directories when
`--create-empty-src-dirs` is set).

## 1. Summary

Most important first. CONFIRMED = matches the PRD/architecture; CHANGED = the PRD text must change; RISK = a trap
the runner/syncer must handle. Tags as defined at the top.

1. **RISK / CHANGED (FR-10b): no rclone setting gives "first link deletes nothing AND a file differing on both sides
   keeps both versions".** [D] Resync never deletes anything (CONFIRMED, also resurrects files deleted on one side), but for a
   file that differs it picks a winner and overwrites the loser. The Path2 (cloud) loser is lost for every
   `--resync-mode`; the Path1 (local) loser survives only if the cloud side wins and `--backup-dir1` is set (it lands in the
   trash dir). `--conflict-loser/--conflict-suffix` are ignored during resync. What works: before the resync, run
   `rclone check` to list differing files, rename the local copy of each (for example `a.txt` to `a.local-before-link.txt`),
   then resync. Both versions then exist on both sides. This is the link flow of D-025. `rclone check` needs `--download`
   when the two sides share no hash type; a size-only comparison would miss a same-size file with different content
   (hashes on real iCloud are [NT]). Details in section 4.B.
2. **RISK (FR-11, I1): one persistently failing file turns the pair into "needs resync".** [D+R] A copy error that survives
   bisync's 3 retries ends with `Bisync critical error ... Must run --resync to recover`, exit 7, even with `--resilient --recover`.
   Causes seen: an unreadable local file, a read-only destination, a file-vs-directory clash [D]; a file still being written during
   the whole run (3 retries, then needs resync; a single change in the middle of an upload is recovered by the retry that
   `--resilient` enables) [R]; a local directory replaced by a file (`partial file rename failed: can't move object - incompatible
   remotes`, exit 7) [R]; a trash filesystem that is full [R]. `--ignore-errors` does not help [R]. The next run then says
   `cannot find prior Path1 or Path2 listings` (exit 7) although its last line claims "retryable without --resync". Workaround:
   rename `*.lst-err` back to `*.lst` and delete `*.lst-new` in the workdir; the next run then worked in every test [D].
   That reaches into rclone's state files. Since the daemon must never resync, such a pair is repaired by that rename with
   limits or goes **blocked**: D-026.
3. **RISK (FR-11c): a stale lock is not cleared safely by rclone.** [D] After SIGKILL (or a second SIGTERM) the lock file stays,
   holds the dead PID, and blocks every run with exit 1 `prior lock file found` for the whole `--max-lock` time (default:
   never). When `--max-lock` finally expires, rclone deletes the lock and the run that follows fails with
   `cannot find prior Path1 or Path2 listings` (exit 7): resync demanded. Deleting the lock file by hand after checking the
   PID is dead recovered cleanly (4 of 4). The runner owns lock hygiene (read PID from the lock JSON, check it, delete the
   lock) and does not pass `--max-lock` (D-024 item 6). A live run renews its lock every `max-lock/2`.
4. **CHANGED (FR-7a): conflict copies are named `name.conflictN.ext` with `--suffix-keep-extension`** [R]: `report.conflict1.txt`,
   `archive.conflict1.tar.gz`, `dir/n.conflict1.txt`, `noext.conflict1`, `.conflict1.hidden`. Without the flag the suffix goes after the
   extension (`report.txt.conflict1`, `.hidden.conflict1`) [D]. The loser is kept on **both** sides. On an mtime tie the original name
   disappears and both versions become `report.conflict1.txt` and `report.conflict2.txt` (`.conflict1`/`.conflict2` without the flag) [D+R].
5. **CHANGED (FR-9): the trash directory must be unique per run.** [D] With a fixed `--backup-dir1` a second run overwrote the
   earlier trash copy of the same path (first copy lost). `--suffix` avoids it but a per-run directory is simpler
   (PRD already says `<run-time>`). The directory is created lazily (also missing parents) only if something is moved. rclone's overlap
   check is textual: a trash path inside the local folder is refused (exit 7), but a trash path that is a **symlink** into the local
   folder is accepted and its contents are uploaded on the next run [R], so CloudFerry must resolve the path itself (D-024 item 5).
   Only Path1 is backed up: files deleted or overwritten on the **cloud** side by a sync are not kept unless `--backup-dir2` is also given.
6. **CONFIRMED / CHANGED (FR-8): `--max-delete N` is a percent of listing entries on the side where the deletes happen.** [D+R]
   Entries are files, the marker, and directories when `--create-empty-src-dirs` is set (deleting a 5-file directory plus 1 file gave
   `7 of 25`; without the flag `6 of 21`). It aborts only when strictly greater: 1 of 4 = 25 % passes with `--max-delete 25`.
   Over the limit: exit 1, nothing deleted, listings untouched, and every following run trips again until the files are restored
   or `--force` is used. Default when the flag is omitted is 50 %. The guard can be switched off from outside: `--max-delete 100`
   (20 of 20 deleted, exit 0) [R], `RCLONE_FORCE=true` in the environment even with `--max-delete 25` on the command line (10 of 21
   deleted) [R]; `RCLONE_MAX_DELETE=100` replaces the 50 % default when the flag is absent (15 of 21 deleted), but a command-line
   `--max-delete` wins over it [D]. CloudFerry therefore validates the percent (1..99) and scrubs `RCLONE_*` (D-024 items 1, 3, D-027).
7. **PARTLY CONFIRMED (FR-8d): only a completely empty or missing listing is refused by bisync itself**, with or without `--check-access`
   and `--max-delete`: `Empty current Path1 listing. Cannot sync to an empty directory` or `directory not found`, exit 7, nothing deleted [D].
   If a single file remains (for example the marker) bisync does not refuse; only the delete guard protects (20 of 21: exit 1) [D+R].
   `--check-access` additionally aborts when the marker is missing on one or both sides (exit 7); it recovers by itself once the marker is back [D].
8. **RISK: exit codes do not identify the outcome.** [D+R] Exit 1 = max-delete tripped **and** lock held (and `file name too long` on
   `--resync`). Exit 7 = needs resync, access check failed, empty side, filters changed, persistent copy error, out-of-sync, and
   also retryable listing errors. Exit 2 = usage error. Killed by signal = 128+n. The runner must read the log text (table in section 3).
   The log has no machine-readable error code; JSON lines have only `level`, `msg`, `object`, `source`, `time`.
9. **RISK: `level":"error"` lines are not always failures.** [D] The conflict check logs `md5 differ` at error level while the run
   exits 0. Decide success from the exit code, then classify from specific messages, never from "any error line".
10. **RISK (FR-12): SIGKILL leaves `name.<hash>.partial` files, and they are synced as ordinary files.** [D+R] A 25 MB `.partial` was
   copied to the other side and stayed there; a stale `.partial` on the remote was also copied DOWN into the local folder, while the
   new upload reused the same `.partial` name on the remote [R]. `*.partial` joins the built-in ignore rules (PRD lists `*.part`, not
   `.partial`) from the very first link, because changing the filters file later forces a resync (K) (D-024 item 8).
11. **CONFIRMED / CHANGED (R4): filter flags are not rejected, and several settings are not tracked.** `--files-from`, `--include`,
   `--exclude`, `--include-from`, `--exclude-from`, `--max-age`, `--min-size`, `--exclude-if-present` were all accepted by bisync 1.75.2
   without any message and they make files vanish from one listing (empty-listing abort, or 6-of-7 "deletes") [D]. They are not
   tracked for change detection. Only `--filters-file` is checked: changing its content gives exit 7 `filters file has changed (must run
   --resync)` [D]; deleting the `<filters>.md5` file next to the filters file gives exit 7 `filters file md5 hash not found (must run
   --resync)` [R]. Environment variables `RCLONE_*` are also untracked and can change behaviour (finding 6). The PRD wording "does not
   accept `--files-from`" is wrong; the conclusion (do not use it) stands, and for a safer reason.
12. **RISK: long paths and backend flags break bisync state.** [D+R] State file names are the sanitized Path1 and Path2 joined, and
   `file name too long` aborts the run when the two paths together exceed about 240 characters: exit 1 on `--resync`, exit 7 on a normal
   run [R]. Passing a backend flag such as `--one-file-system` changes the state file names, so a pair linked without it then looks
   unlinked (exit 7) [R]: backend flags must be fixed before the first link (D-024: none). Keep engine state under a short path and
   test the real `~/CloudFerry` + `icloud:CloudFerry` lengths.
13. **RISK (R7): NFC vs NFD names.** `café.txt` created as NFC on one side and NFD on the other were treated as the same name; both
   versions were kept; one run ended exit 7 `path1 and path2 are out of sync` [D], another ended exit 0 with both renamed
   `.conflict1`/`.conflict2` [R]. `--ignore-case-sync` on a case-sensitive filesystem reported "Duplicate object found" and tripped
   the delete guard: do not use it [D]. Real iCloud case/Unicode behaviour cannot be simulated with local directories [NT].
14. **RISK: `--resync` fails deterministically when identical-content files have mtimes that differ by more than 0 and less than 1 s.** [R]
   `Modtime not equal in listing ... path1 and path2 are out of sync`, exit 7: 6 of 6 for 0.5 ms .. 999 ms; 1.0 s and 1.5 s pass. The failed
   resync has already equalised the mtimes, which is why one retry succeeds. The marker pair written about 1 ms apart is the usual
   trigger. Normal runs on a linked pair are not affected [R]. Whether the marker pair differs depends on the kernel's timestamp granularity,
   which is why it looked intermittent; the first-round explanation (CPU load) was wrong, and the developer's re-run of `flake.sh` gave 0 of 5
   failures because the two marker files happened to get equal timestamps. The link flow copies the marker with its mtime preserved and
   retries the resync once with a new trash dir (D-025).
15. **CONFIRMED (FR-5/FR-4 cost): a no-change run is cheap locally** [D]: 0.06 s for 1 000 files, 0.19 s for 10 000 files in 100 dirs.
   Network listing cost is not covered [NT].
16. **CONFIRMED: first run without `--resync` fails** [D] with exit 7 and `cannot find prior Path1 or Path2 listings` (no state is
   created), so "needs link" is detectable. But the same text appears later for the failure states in findings 2 and 3, so the
   runner should also keep its own "linked" flag and treat that text on a linked pair as "blocked, needs attention".
17. **CONFIRMED (FR-11b) with caveats: SIGTERM/SIGINT are graceful but slow, SIGKILL is rough; `--resilient` is required.** First SIGTERM:
   rclone stops new work, waits up to 30 s for running transfers, removes partial files, updates listings, exits 143, about 31 s in
   total [D]. That conflicts with the old PRD "clean within 10 s"; it is now D-028 (45 s). Second signal: immediate exit, lock and
   `.partial` left [D]. After SIGTERM/SIGINT (4 runs, 100 MB files) and after SIGKILL-with-lock-removed the next run recovered without
   resync, also without `--recover`/`--resilient` [D]. But `--resilient` is REQUIRED [R]: without it a listing error demands a resync;
   with it the next run recovers; the retry it enables recovered a file changed mid-upload. (The first version said the two flags changed
   no outcome; that was wrong for `--resilient`.) `--recover` is kept; its benefit is not demonstrated [D+R]. One early SIGTERM trial
   (40 MB files) ended with `*.lst-err` in the workdir (the state of finding 2); not reproduced, so "SIGTERM always leaves a clean
   state" is not established [D].
18. **CONFIRMED: edit on one side and delete on the other keeps the edit** [D] (copied back); identical content on both sides is not
   a conflict; deleting, renaming, empty dirs, spaces, unicode, leading dot, emoji, colon and 200-char names all synced. A
   rename is copy + delete (no rename tracking), a local symlink is skipped with a NOTICE; so are a FIFO and a symlink to a directory [D+R].
19. **RISK: a mount point inside the sync folder.** [R] Without `--one-file-system`, an inner mount that disappears makes its files
   look deleted and they are deleted on the other side when under the guard (3 of 24 deleted). With `--one-file-system`, a file on the
   other side under the mount path is downloaded into the mount point and deleted from the other side on the next run. Neither setting
   is safe; the guard is a mount-table scan before every run (D-024 item 7). Section 4.O.
20. **CONFIRMED / RISK (FR-9d): the trash may be on another filesystem.** [R] A local move then works by copy followed by delete; when the
   trash filesystem is full: `Not deleting source as copy failed`, the file is kept, then exit 7 needs resync (finding 2, D-026).
   A bare `Deleted` log line does not identify the side (per-run facts, section 3). Section 4.G.

## 2. Recommended invocations

These agree with D-024 (normal run) and D-025 (link). Flags marked [NT] were not exercised on a real cloud backend.

### 2.1 Normal sync (every poll and push)

```
rclone bisync LOCAL REMOTE
  --workdir STATE/engine/<pair>/<unit>      # short path (finding 12); never ~/.cache
  --conflict-resolve newer                  # newest mtime wins; tie = both renamed (no winner)
  --conflict-loser num --conflict-suffix conflict --suffix-keep-extension
                                            # loser kept as NAME.conflictN.EXT on both sides (finding 4)
  --max-delete <1..99>                      # percent of listing entries on the side where deletes happen; strictly greater aborts, exit 1
  --check-access --check-filename .cloudferry-marker   # marker (root, both sides) must exist or abort exit 7
  --backup-dir1 TRASH/<pair>/<run-id>       # local files deleted/overwritten by the sync go here; unique per run, resolved path outside LOCAL
  --resilient --recover                     # --resilient REQUIRED (finding 17); --recover kept, benefit not shown
  --create-empty-src-dirs                   # empty directories are created/deleted too
  --compare size,modtime                    # pinned: no dependence on backend hashes [NT on iCloud]
  --filters-file RULES                      # stable path, exists from the first link; content change forces a resync (K)
  --use-json-log -v --stats 1s              # JSON lines on stderr; stats line every second incl. per-file progress
```

Not passed (D-024): `--max-lock` (the runner clears stale locks itself, finding 3), `--one-file-system` and every other backend flag
(they change the state file names, finding 12), `--force` (except one user-confirmed run), `--resync` (except the link command),
`--files-from`, `--include`, `--exclude`, `--max-age`, `--min-size`, `--ignore-case-sync`, `--copy-links`/`-L`, `--links`,
`--check-sync=false`, `--dry-run` outside previews. The environment is built from scratch: every inherited `RCLONE_*` variable
is removed (`RCLONE_FORCE` switches the guard off, finding 6). The trash dir is created with an exclusive mkdir before the call, and
the mount table is scanned before every run (finding 19).
Changes from PRD 5.2: added `--workdir`, `--stats 1s`, `--suffix-keep-extension`, `--compare size,modtime`; dropped `--max-lock 15m`;
`--max-delete` is a percent of entries (as the PRD intended); `--backup-dir1` must be a fresh directory per run; `--filters-file`
must be fixed from day one (with `*.partial` in it).
Smoke test of this invocation locally (`r7.sh`, E:recommended-invocation): linked pair, no change, new files, conflict naming all as expected;
adding `--compare size,modtime` to a pair linked without it did not demand a resync on local directories; the same on a real
cloud backend is open (section 5).

### 2.2 First link and re-link (user-initiated only; never from the daemon) - D-025

Pre-steps (not rclone bisync flags):
1. Create the cloud folder if missing. Create the marker `.cloudferry-marker` locally and copy it to the cloud **with its mtime
   preserved** (resync fails with exit 7 `Access test failed` if either side lacks it: F1; and a marker pair with different mtimes is
   the usual trigger of the "out of sync" resync failure, finding 14).
2. Preview: `rclone check LOCAL REMOTE --combined - ` (B) with the same filters: `+` only local, `-` only cloud, `*` differ, `=` same. Exit 1
   when anything is not `=`. Use `--download` when the two sides share no hash type (size-only would miss a same-size file with
   different content). Use this, not `--resync --dry-run`, for the "to upload / to download / differing" summary. On a re-link also list
   the files deleted since the last sync that will come back (R3).
3. For every `*` file, rename the **local** copy to a name free on both sides (B shows `X.txt` to `X.local-before-link.txt`). Re-run the
   check after the confirmation; if a file differs again, rename again.

Then:

```
rclone bisync LOCAL REMOTE --resync --resync-mode path2
  --backup-dir1 TRASH/<pair>/<run-id>       # safety net: if a file still differs (race), the local version is kept
  --check-access --check-filename .cloudferry-marker --filters-file RULES
  --create-empty-src-dirs --compare size,modtime --workdir ... --use-json-log -v
```

`path2` (cloud wins) plus the local trash means a file that changed between the check and the resync costs nothing: the local
version is in the trash. With `--resync` (= `path1`) the cloud version would be overwritten and lost. After the pre-step
there is nothing left to lose, so both give the same result. If the run ends with `Modtime not equal ... out of sync` retry once with a
new trash dir (finding 14: the failed attempt equalised the mtimes). `--max-delete`, conflict flags and `--recover/--resilient` are
irrelevant for resync (resync deletes nothing and ignores conflict flags) and may be omitted. Use the same backend flags (none) as
normal runs.

## 3. Outcome detection

Always capture stderr (JSON lines; with `-vv` the first few lines are plain text, so the parser must tolerate non-JSON
lines). stdout is empty. "Text" means a substring of `msg` (ANSI colour codes are embedded in some messages; strip
`\u001b[...m` first).

| Outcome | Exit | Log signal (level, text) |
|---|---|---|
| Success, changes made | 0 | info `Bisync successful`; stats line with `transfers`/`deletes` |
| Success, nothing to do | 0 | info `No changes found`, then `Bisync successful` |
| Conflict resolved | 0 | notice `- WARNING  New or changed in both paths       - <path>`, info `The winner is: Path1` (field `object` = path), notice `- Path2    Renaming Path2 copy - <abs path>.conflictN.ext`, info `Moved (server-side) to: <name>.conflictN.ext` (with `--suffix-keep-extension`; `<name>.ext.conflictN` without). Free text only; no structured conflict field. "Files are equal" lines are not conflicts. |
| Tie conflict (equal mtime) | 0 | info `Winner cannot be determined as times are equal`; both `Renaming Path1 copy` and `Renaming Path2 copy` |
| Delete guard tripped | 1 | error with `object":"Safety abort"`, msg `too many deletes (>25%, 6 of 21) on Path1 "<dir>". Run with --force if desired.` (the count is listing entries; `7 of 25` with directories counted); notice `Failed to bisync: too many deletes`. Nothing deleted. |
| Lock held (other run or stale) | 1 | notice `Failed to bisync: prior lock file found: <file>.lck`; info `Valid lock file found. Expires at ...` and `Lockfile info` (JSON with `PID`, `TimeRenewed`, `TimeExpires`) |
| Usage / flag error | 2 | notice `Fatal error: invalid argument ...` / `unknown flag: --x` (malformed filter rule: exit 1, critical `Failed to initialise global options`) |
| Needs link / resync (no listings) | 7 | error `Bisync critical error: cannot find prior Path1 or Path2 listings`; last error line is either `Must run --resync to recover.` or `Error is retryable without --resync due to --resilient mode.` for the same state (finding 2/3) |
| Access check failed | 7 | error `Access test failed: Path1 count 1, Path2 count 0 - <marker>` (+ notice `Failed to find any files named ...` when both are 0), `Bisync critical error: check file check failed`. Recovers when the marker is back. |
| Empty or missing side | 7 | error `Empty current Path1 listing. Cannot sync to an empty directory: ...` or `Local file system at <dir>: error reading source root directory: directory not found` |
| Filters file changed | 7 | error `Bisync critical error: filters file has changed (must run --resync): <file>`; or `filters file md5 hash not found (must run --resync): <file>` when `<file>.md5` was deleted |
| Listing error (retryable) | 7 | error `There were errors while building listings. Aborting as it is too dangerous to continue.`; next run after the cause is fixed succeeded without resync |
| Persistent copy error | 7 | error `Failed to copy: <reason>` x4, notice `Received error: ... retrying as --resilient is set. Retry 3/3`, error `Bisync critical error: <reason>`, `Must run --resync to recover.` Treat as needs-attention (finding 2). Reasons seen: `permission denied`; `can't copy - source file is being updated (size changed from A to B)` (file written during the whole run); `partial file rename failed: can't move object - incompatible remotes` (directory replaced by a file); `Not deleting source as copy failed: preallocate: file too big for remaining disk space` + `Couldn't move into backup dir` + `Bisync critical error: failed to delete 1 files` (trash filesystem full) |
| Out of sync | 7 | error `path1 and path2 are out of sync, run --resync to recover` (NFC/NFD; `--resync` with identical files whose mtimes differ by less than 1 s, preceded by `Modtime not equal in listing`) |
| Trash dir overlaps | 7 | error `destination and parameter to --backup-dir mustn't overlap` |
| Path too long | 1 on `--resync`, 7 otherwise | error containing `file name too long` (finding 12) |
| Interrupted | 130 / 143 / 137 | info `Signal received: terminated`, notice `Attempting to gracefully shutdown`, `Graceful shutdown completed successfully`, notice `Failed to bisync with N errors: last error was: context canceled`. SIGKILL: no log. |
| File skipped | 0 | notice `Can't follow symlink without -L/--copy-links` (object = path) |
| Network offline / auth failure | not tested | cannot be produced with local directories |

Per-run facts for the status/history layer: copies = info `Copied (new)` or `Copied (replaced existing)` with `object` and
`size`; deletes = info `Deleted` with `object` (it does **not** identify the side: with the trash on another filesystem a local move logs `Copied (new)` +
`Deleted` + `Moved into backup dir`, see G, so a deleted file counts as a cloud delete only when no `Moved into backup dir` line follows for it); local files moved to trash = info `Moved into backup dir`
with `object`; totals = the last JSON line that has a `stats` object (`bytes`, `checks`, `deletes`, `transfers`, `errors`,
`serverSideMoves`, `renames`, `fatalError`, `retryError`). In a dry-run (J, B) the same lines say `Skipped copy as --dry-run
is set` with an extra field `skipped`.

## 4. Scenarios

The raw outputs of the first round are not committed (re-run the scripts to regenerate them: `docs/spikes/bisync/README.md`); the
excerpts below are trimmed to the relevant lines, and trimmed outputs of the review-round findings are in `docs/spikes/bisync/evidence/`.
All first-round baseline runs used `bs` = `bisync L R --conflict-resolve newer --conflict-loser num --conflict-suffix conflict
--max-delete 25 --check-access --check-filename .cloudferry-marker --backup-dir1 TRASH --resilient --recover --max-lock 15m
--create-empty-src-dirs --use-json-log -v --workdir WORK` (the experiment baseline, not the recommendation of section 2), unless stated.
Untagged lines are [D]; [R] marks what the reviewer observed.

### A. First run without --resync

Command: `bs` on a fresh pair with marker on both sides, `a.txt` local only, `b.txt` remote only.
Observed (exit **7**):
```
error | Bisync critical error: cannot find prior Path1 or Path2 listings, likely due to critical error on prior run
        Tip: here are the filenames we were looking for. Do they exist? Path1: <workdir>/<p1>..<p2>.path1.lst ...
error | Bisync aborted. Error is retryable without --resync due to --resilient mode.     (without --resilient: "Must run --resync to recover.")
notice | Failed to bisync: bisync aborted
```
Nothing was copied, the workdir stayed empty (no lock left). Note the misleading "retryable" wording under `--resilient`:
retrying never helps here. Conclusion: exit 7 plus that text is the "needs link" signal; the same text appears for the
blocked states in 2 and 3.

### B. First link with --resync when both sides have files

Seed (`seed_both`): `only-local.txt`, `only-remote.txt`, `docs/l.txt` (local), `docs/r.txt` (remote), `same.txt` (identical,
same mtime), `samecontent-difftime.txt` (same content, mtime differs), `diff-local-newer.txt` (local is newer),
`diff-remote-newer.txt` (remote is newer, also longer). Command per mode:
`bs --resync` / `bs --resync --resync-mode <mode>`, trash empty beforehand.

Result of the two differing files (every mode exit 0, **deletes=0**, both sides identical afterwards, follow-up normal run
`No changes found`, files only on one side were copied to the other in all modes, `same*` files untouched except an mtime
update on Path2 for `samecontent-difftime.txt`):

| Mode | diff-local-newer survives | diff-remote-newer survives | Other version |
|---|---|---|---|
| plain `--resync` = `path1` | local | local | **cloud versions overwritten and lost**; nothing in trash |
| `path2` | cloud | cloud | local versions in `--backup-dir1` (trash) |
| `newer` | local (newer) | cloud (newer) | cloud loser lost (diff-local-newer); local loser in trash (diff-remote-newer) |
| `older` | cloud (older) | local (older) | local loser in trash; cloud loser lost |
| `larger` | cloud (23 B) | cloud (31 B) | both local versions in trash |
| `smaller` | local | local | both cloud versions lost |

Rules visible in the table: the Path2 loser is always lost unless `--backup-dir2` is given; the Path1 loser is kept in
`--backup-dir1` when Path2 wins. `--conflict-loser/--conflict-suffix` were passed in all of these runs and produced no
`.conflict` file. Trash layout: relative path kept (`TRASH/diff-remote-newer.txt`).
Log lines: `Copied (new)`, `Copied (replaced existing)`, `Moved (server-side)` (loser to trash), mode-specific
`Path2 is older. Path1: ... Path2: ...` / `Path2 is larger. Path1: 22, Path2: 23`.

**Both-sides backup:** `--resync-mode newer --backup-dir1 TRASH --backup-dir2 BK2` kept both losers (local loser in TRASH,
cloud loser in BK2), but `BK2` must be on the cloud remote and outside the cloud folder (a `--backup-dir2` inside Path2 gave exit 7
`source and parameter to --backup-dir mustn't overlap`). That is a second folder in the cloud, against FR-38c; not tested on iCloud.

**Pre-step that does satisfy FR-10b (observed):**
```
$ rclone check L R --combined -
+ only-local.txt            # missing on cloud       (also logged at ERROR level on stderr: "file not in ...")
- only-remote.txt           # missing locally
* diff-local-newer.txt      # content differs
* diff-remote-newer.txt
= same.txt   = samecontent-difftime.txt   = .cloudferry-marker
[exit 1]                    # exit 1 whenever there is any non-"=" line
$ rclone check L R --differ out.txt      # just the differing names, one per line
```
`samecontent-difftime.txt` is `=` (hash compare), so an mtime-only difference is not renamed. After renaming the two local
files to `*.local-before-link.txt` and running `bs --resync`: exit 0, deletes=0, local and remote each contain
`diff-local-newer.txt` (cloud content), `diff-local-newer.local-before-link.txt` (local content), same for the other file; trash empty.
[NT] `rclone check` against iCloud (hash availability). Where the two sides share no hash type, `rclone check --download` is the safe option; a size-only comparison would miss a same-size file with different content. On the new-on-both-sides case with local files the conflict check did compare md5 and found the difference (`md5 differ`, R7 in E:recommended-invocation).

**`--resync --dry-run`** (exit 0): prints notice lines per file, e.g.
```
notice | - Path2    Resync is copying files to         - Path1
notice | Skipped copy as --dry-run is set (size 12) | obj=only-remote.txt | skipped=copy
notice | Skipped update modification time as --dry-run is set (size 13) | obj=samecontent-difftime.txt | skipped=update modification time
notice | Skipped copy as --dry-run is set (size 22) | obj=diff-remote-newer.txt | skipped=copy       # listed under Path1 -> Path2
notice | STATS bytes=101 checks=14 deletes=0 errors=0 transfers=6
```
It changes nothing (directory diff before/after: identical) and leaves only `*.path1.lst-dry`/`*.path2.lst-dry` in the
workdir; a normal run afterwards still fails exit 7 (not linked). It is **not** a usable preview: a new file, a file that
will overwrite a different one and an mtime update all read `Skipped copy`, and which side overwrites which is only implied by the
section header. Use `rclone check` for the FR-10a summary.

Other first-link cases (exit 0, deletes=0): local has 3 files and cloud only the marker: uploaded. Local only the marker and cloud has
3 files: downloaded (B3-a/b). Re-link on a linked pair: a file deleted locally and one deleted remotely were **both resurrected**
by `--resync` (B3-c): confirms R3. A directory on one side and a file with the same name on the other: exit 7 `Failed to copy: mkdir
local/x: not a directory`, nothing deleted (B3-e).

### C. Normal sync after link

Linked pair, each step then `bs --max-delete 80`. All steps exit 0.
- New local file, new remote file, new nested local dirs, new empty dir: copied/created on the other side (`Made directory`, `Making directory`).
- Edit local, edit remote: propagated; the overwritten local file (`redit.txt`, old content) went to the trash.
- Delete local: `Deleted` on cloud, **not** in trash (trash only covers Path1). Delete remote: local file moved to trash (`rdel.txt`).
- Rename local file: `Copied (new) new-name.txt` + `Deleted old-name.txt` (no rename tracking, a large file would be re-uploaded).
  Rename local dir: new dir copied, old files deleted, `Removing directory`. Rename on the cloud side: copy to local, old local file to trash.
- Empty directory created locally: created in the cloud; removed locally: removed in the cloud; removed in the cloud: removed locally.
- Names that worked and were byte-identical on the other side: `with space.txt`, `résumé – 日本語.txt`, `.dotfile`, `.config.d.txt`,
  NFD `café-nfd.txt` (bytes `e` `0xCC 0x81` preserved), `colon:name.txt`, `emoji-😀.txt`, `trailing-space.txt ` (trailing space), a 204-character name,
  `dir with space/in.txt`.
- Symlink `link-to-edit`: `notice | Can't follow symlink without -L/--copy-links | obj=link-to-edit`, not synced, exit 0.
- Directories show up as `WARNING New or changed in both paths - dir` notices when both sides touched a directory (noise).

### D. Conflicts

Linked pair; `touch -d` to set mtimes. Command `bs`, all exit 0.

| Case | Result |
|---|---|
| Both edited, local newer (5 files: `.txt`, no extension, `.tar.gz`, `.hidden`, nested) | Without `--suffix-keep-extension`: local content keeps `report.txt`; cloud content becomes `report.txt.conflict1`, `archive.tar.gz.conflict1`, `.hidden.conflict1`, `noext.conflict1`, `dir/n.txt.conflict1`. The loser is then copied to the winner's side: **both names exist on both sides**. Trash empty. |
| Same, with `--suffix-keep-extension` [R] | `report.conflict1.txt`, `archive.conflict1.tar.gz`, `dir/n.conflict1.txt`, `noext.conflict1`, `.conflict1.hidden` (E:conflict-suffix). |
| Both edited, remote newer | Mirror image: local content becomes `report.txt.conflict1`, cloud content keeps the name; both sides have both. |
| Identical new content, different mtimes (existing files and a new file on both sides) | No rename. `Files are equal but will copy anyway to update modtime (will not rename)` / `Files are equal! Skipping`; the check logs `0 differences found`. |
| Same mtime, different content | `Winner cannot be determined as times are equal`; **no file keeps the original name**: Path1 copy becomes `report.txt.conflict1`, Path2 copy `report.txt.conflict2`, both on both sides. With `--suffix-keep-extension` [R]: `report.conflict1.txt` and `report.conflict2.txt`. |
| Edited locally, deleted remotely | The edit wins and is copied back to the cloud (`Copied (new) report.txt`). Nothing lost. |
| Edited remotely, deleted locally | The edit wins and is copied back locally. |
| Same file conflicting twice | `report.txt.conflict1` (first run), `report.txt.conflict2` (second run); earlier conflict files are stable and not touched again. |
| New file with different content on both sides | Same as edit conflict: newer keeps the name, older becomes `newboth.txt.conflict1`. |

How a program sees a conflict: no field marks it. Use the notice `- WARNING  New or changed in both paths  - <path>` followed by
`The winner is: PathN` (JSON field `object` = path relative to the root) and `Renaming PathN copy - <absolute path>.conflictN`
(path only inside `msg`), or the info line `Moved (server-side) to: <name>.conflictN` with `object` = original name.
`WARNING New or changed in both paths` also appears for identical files and directories, so only `Renaming ... copy` / `winner`
proves a real conflict. Name rule for FR-7a: with `--suffix-keep-extension` `NAME.conflictN.EXT` (`report.conflict1.txt`, `archive.conflict1.tar.gz`, `dir/n.conflict1.txt`,
`noext.conflict1`, `.conflict1.hidden`) [R]; without the flag the suffix goes **after** the extension (`NAME.EXT.conflictN`). N = lowest unused number per file.

### E. Delete guard

Pair with `f01..f20` + marker = 21 files per side. Run `bs`.
- Delete 5 local files (23.8 %), `--max-delete 25`: runs, deletes 5 remote files (`deletes=5`), exit 0.
- Delete 6 (28.6 %): exit **1**
  `error | too many deletes (>25%, 6 of 21) on Path1 "local/". Run with --force if desired. | obj=Safety abort`
  `notice | Failed to bisync: too many deletes`; local 15 files, remote 21 files, nothing deleted anywhere. Running again without
  changes: identical exit 1 and message (stays blocked; listings `.lst` kept, a `.lst-new` is left). After copying the 6 files
  back locally the next run was exit 0 with no resync.
- `--force`: the same 6 deletions were executed on the cloud side, exit 0. Cloud-side deletions are not backed up (trash=0).
- 6 files deleted on the **cloud** side: same abort naming Path2 (`>25%, 6 of 21) on Path2 "remote/"`), exit 1.
- Units: 1 file deleted of 21 with `--max-delete 4` -> abort `(>4%, 1 of 21)`; with `--max-delete 0` -> abort; with `--max-delete 5` -> runs.
  So it is a **percent of the entries in that side's prior listing** (a count of 4 would have passed). Another test: 3 local deletes
  (3 of 21) with 100 new files on the cloud side and `--max-delete 10`: abort `(>10%, 3 of 21)`; new files do not enter the denominator.
- **What counts as an entry [R]** (E:max-delete): files, the marker, and directories when `--create-empty-src-dirs` is set. 4 directories x 5 files + marker
  (21 files, 4 directories), deleting one directory with its 5 files plus one more file = 6 files: `too many deletes (>25%, 7 of 25)` (the deleted directory
  counts); the same tree without `--create-empty-src-dirs`: `6 of 21`. (The first-round example `6 of 21` was files only.)
- **Strictly greater [R]:** 3 files + marker = 4 entries, 1 deleted = 25 %: runs, exit 0 (`deletes=1`). The guard is a percentage, so it does not forbid
  small deletes by itself: in a 4-entry folder 1 delete passes and 2 (50 %) trip it.
- **`--max-delete 100` disables the guard [R]:** all 20 files deleted (20 of 20), exit 0, the cloud side keeps only the marker.
- **Environment [R, E:max-delete]:** `RCLONE_FORCE=true` in the environment with `--max-delete 25` on the command line: 10 of 21 deleted, exit 0 (guard off). The
  developer's re-run (`r1.sh`) also showed that `RCLONE_MAX_DELETE=100` replaces the 50 % default when no `--max-delete` flag is given (15 of 21 deleted, exit 0;
  without the variable `>50%, 15 of 21` aborts), but that a command-line `--max-delete 25` wins over it (aborted at 10 of 21). The reviewer's
  `RCLONE_MAX_DELETE` run had no command-line flag and only 10 of 21 (under the 50 % default), so it did not by itself show the variable disabling the guard.
- Flag omitted: default threshold 50 % (`>50%, 11 of 21` aborted; 10 of 21 ran).
- Local folder emptied completely (all files incl. marker), with `--check-access`: exit 7 `Empty current Path1 listing. Cannot sync to an
  empty directory`, remote untouched. Same without `--check-access`, with or without `--max-delete`. Local folder removed: exit 7
  `error reading source root directory: directory not found`. Only a completely empty or missing listing is refused by bisync itself. If one file is left
  (for example the marker re-created) bisync does not refuse; only the guard stops it: exit 1 `too many deletes (>25%, 20 of 21)` (re-checked by `r1.sh` R1e [D+R]).
- Cloud folder emptied or removed (with and without `--check-access`): exit 7 `Empty current Path2 listing`, local untouched. Re-creating the empty folder
  and running again: same exit 7. Workdir state after the empty/missing-side aborts was not inspected, and I did not run a follow-up after restoring
  the files in those cases (only for the max-delete abort).

### F. --check-access

- Marker name `.cloudferry-marker` (leading dot) works; so do `RCLONE_TEST` and a custom name. Created as plain files, content irrelevant.
- Must exist on **both** sides, also for `--resync` (F1: only local -> exit 7 `Access test failed: Path1 count 1, Path2 count 0 - .cloudferry-marker`;
  F1b: neither -> notice `Failed to find any files named .cloudferry-marker` + same error, exit 7).
- On a linked pair, marker deleted on one side or both: exit 7 `Access test failed ...`, nothing deleted (the delete of the marker is not
  propagated because the check aborts first). Marker restored on the missing side: next run exit 0 (marker copied back), no resync.
- The check counts markers **anywhere in the tree** (`Found 1 matching ".cloudferry-marker" files on both paths` with the marker only in `dir/`),
  so the guarantee is only as good as the marker's location being the root; counts must match on both sides.
- The marker is an ordinary synced file (F6: created locally only, it was copied up). With `--filters-file` that excludes it, check-access fails
  (F8): the marker must not be excluded.
- `--force` does not bypass the access check: with the marker missing remotely, `bs --force` printed the same `Access test failed` abort (F9, exit 7). Treat the marker as mandatory.

### G. Local trash (`--backup-dir1`)

- Files deleted locally by a sync (cloud deleted them) and files overwritten locally (cloud edit) are moved into TRASH keeping the relative path:
  `TRASH/victim.txt`, `TRASH/dir/sub/s.txt`, `TRASH/dir2/d2.txt`, `TRASH/edit.txt` (old content). Log: `Moved (server-side)` + `Moved into backup dir` (`object` = path).
  Empty directories are not moved, they are removed (`Removing directory`). No `--suffix` needed.
- Second run with the same TRASH and the same relative path: **the first trash copy was overwritten** (`victim.txt` held "victim v2", "victim" gone).
  With `--suffix -<epoch> --suffix-keep-extension` the second copy became `victim-1794428327.txt` and the first survived. Per-run directory recommended.
- TRASH inside the local folder: exit 7 `destination and parameter to --backup-dir mustn't overlap`. TRASH inside the cloud folder: exit 7 `source and parameter ... mustn't overlap`.
  The overlap check is **textual** [R]: a TRASH path that is a symlink pointing into the local folder was accepted (`Moved into backup dir`, file landed in `local/.t/`), and on the
  next run `.t/victim.txt: Copied (new)` uploaded it to the cloud (E:symlinked-trash). The engine must resolve the trash path (symlinks included) before the check.
- TRASH path whose parents do not exist: created (`nonexistent/deep/trash/victim.txt`), exit 0. If the run moves nothing, the directory is not created.
- **TRASH on a different filesystem [R]** (tmpfs inside `unshare -rm`, E:trash-other-fs, `r5.sh`): works, by copy then delete. A local file deleted by the cloud side logged `Copied (new)` +
  `Deleted` + `Moved into backup dir` and landed in the trash; an overwritten local file logged `Copied (new)` (old content to the trash) + `Deleted` + `Copied (new)` (new content). So a bare
  `Deleted` does not identify the side. **Trash filesystem full** (tmpfs 4 kB, 100 kB file deleted on the cloud side): `Failed to copy: preallocate: file too big for remaining disk space`,
  `Not deleting source as copy failed`, `Couldn't move into backup dir`, `Bisync critical error: failed to delete 1 files`, exit 7; the local file was kept (nothing lost). The developer's re-run
  found the next run (with space again) exit 0 and copying the file back, so here the state was not left unlinked; the per-file-error rule (finding 2) still applies to other copy failures.
- Cloud-side removals/overwrites by a sync (`Deleted` on Path2, `Moved (server-side)` of the cloud loser in resync) are not kept unless `--backup-dir2` is set.

### H. Interruption and recovery

Setup: linked pair, two 100 MB (and earlier 40 MB) random files plus `small.txt` and a remote-only file, `bs --bwlimit 4M`, signal after 3 s.
- **SIGKILL** (exit 137): remote has `big1.bin.<hash>.partial` (about 12 MB) and `big2.bin.<hash>.partial`; the small files had been copied. Workdir: `<pair>.lck` (JSON
  `{"Session","PID","TimeRenewed","TimeExpires"}`), `path1.lst`, `path2.lst` (old, intact) and `path1.lst-new`/`path2.lst-new`.
  Next run (baseline flags): exit **1** `prior lock file found` (PID is dead, lock not expired; same without `--max-lock`: `TimeExpires` is year 2226). Third run: same.
  With the lock edited to be expired (and again with a real `--max-lock 2m` wait of 130 s): rclone logs `Lock file found, but it expired ... Will delete it and proceed`, then exit 7
  `cannot find prior Path1 or Path2 listings` and the workdir shows `*.lst-err`: resync demanded. Renaming `*.lst-err` to `*.lst` and removing `*.lst-new` made the next run succeed
  (it then copied the files). With the lock file deleted by hand: the next run succeeded **even with plain flags (no `--recover`, no `--resilient`)**, `Copied (new) big1.bin`, exit 0, and the third run was a no-change run.
- The `.partial` files from SIGKILL are real files in the tree: when the large file was removed before the recovery run, the leftover
  `big.bin.9692a348.partial` (25 MB) was copied to the other side and stayed there (finding 10). When the file is retried, a new `.partial` is written and renamed; the old one still stays.
  [R] A stale remote `.partial` was also copied DOWN into the local folder, while the new upload reused the same `.partial` name on the remote (the developer's `h6.sh` re-run showed the copy down: `big.bin.<hash>.partial` appeared locally).
- **SIGTERM / SIGINT** (exit 143 / 130): `Signal received: terminated`, `Attempting to gracefully shutdown. (Send exit signal again for immediate un-graceful shutdown.)`;
  with two 100 MB transfers at 4 MB/s it took **31 s** to exit (30 s grace), then `Removing partially written file on error`, `Graceful shutdown completed successfully`, lock removed,
  `.lst` updated to what really happened, exit 143. No partial files left. Next run: with and without `--recover/--resilient` exit 0 and the files were uploaded.
  Two SIGTERMs 2 s apart: exit within 3 s, **lock and `.partial` files left**, same state as SIGKILL.
  Runner rule: send SIGTERM and wait about 35 s before SIGKILL; after SIGKILL treat it as the stale-lock case. The ~31 s graceful stop conflicts with the old PRD NFR "clean within 10 s"; it is now D-028 (45 s: SIGTERM, wait up to 35 s, then SIGKILL, `TimeoutStopSec=45`).
- **Concurrent runs**: second `bisync` on the same pair while the first transfers: exit **1**, `Valid lock file found. Expires at ... (14m58s from now)`, `Failed to bisync: prior lock file found: <file>`; first run unaffected (exit 0). Lock JSON contains the PID.
- `--max-lock` (min 2m): a live run renews its lock every `max-lock/2` (TimeRenewed advanced every 60 s with `--max-lock 2m` through a 195 s run). I did not manage to start a second process while a run was
  longer than the lock lifetime (the test run finished 15 s too early), so "a long live run is not taken over" rests on the renewal evidence only.
- Not tested: kill during the final listing-update stage (cannot be timed reliably); `--recover` therefore has no demonstrated effect in my tests (kept, D-024). `--resilient` is different: without it a listing error demands a resync, with it the next run recovers (I, finding 17).

### I. Exit codes seen

| Exit | Seen for |
|---|---|
| 0 | success, no changes, dry-run, symlink skipped, conflict resolved, recovered runs |
| 1 | `too many deletes` (max-delete), `prior lock file found`, `malformed rule` filter (CRITICAL at init), failed `rclone check` (differences), `file name too long` on `--resync` [R] |
| 2 | invalid flag value, unknown flag |
| 7 | every "critical error": no prior listings, access test failed, empty/missing side, filters changed (or its `.md5` missing), listing error, persistent copy error, out of sync, backup-dir overlap, `file name too long` on a normal run [R] |
| 130, 137, 143 | killed by SIGINT, SIGKILL, SIGTERM (shell convention; a Go `ExitError` shows the signal) |

`rclone bisync --help` and `rclone help flags` document **no** exit codes for bisync (only `--error-on-no-transfer` "Sets exit code 9"). The general rclone codes
(3 directory not found, 4 file not found, 5 temporary error, 6 less serious error, 8 transfer limit, 9 no transfer) were **not** observed from bisync: directory-not-found came out as 7.
Conclusion: classify by exit code first (0 ok / non-zero fail), then by the log text in section 3. Network-down and auth errors could not be produced locally; with a remote they may map to other codes. Assumed, not verified.

Per-file errors (I1): unreadable local file (chmod 000) with another good file in the run: `Failed to copy: ... permission denied`, `not deleting files as there were IO errors`, 3 retries
(`Received error: ... retrying as --resilient is set. Retry n/3`), then `Bisync critical error` and `Must run --resync to recover.`, exit 7. The good file **was** copied. Next run: exit 7 `cannot find prior listings`.
Same for a read-only destination dir and for a local directory replacing a remote file ([R] `partial file rename failed: can't move object - incompatible remotes`, exit 7, E:dir-replaced-by-file), and for a file that keeps changing during the whole run ([R] 3 retries, then `Must run --resync`; one change in the middle of an upload was recovered by the retry that `--resilient` enables, E:resilient). `--ignore-errors` does not help [R]. Recovery by `mv *.lst-err *.lst; rm *.lst-new` worked every time (also with the bad file still in place: the other
files synced and the run failed again for the bad file). A listing error (remote subdirectory with mode 000) is different: exit 7 `Error is retryable without --resync` and the next run after chmod succeeded unaided, only because `--resilient` was set [R]: without `--resilient` the same listing error ends `Must run --resync to recover` and the next run says `cannot find prior listings` (E:resilient).

### J. JSON log

Command: `bs --stats 1s --bwlimit 15M` with a copy, a delete, a conflict and a 30 MB transfer. All keys of a log line: `time, level, msg, source` plus optionally `object`, `objectType`, `size`, `skipped`, `stats`.
```
{"level":"info","msg":"Copied (new)","size":7,"object":"c.txt.conflict1","objectType":"*local.Object","source":"operations/copy.go:382"}
{"level":"info","msg":"Deleted","object":"del.txt","objectType":"*local.Object","source":"operations/operations.go:581"}
{"level":"info","msg":"Moved (server-side) to: c.txt.conflict1","object":"c.txt","source":"operations/operations.go:493"}
{"level":"notice","msg":"- WARNING  New or changed in both paths       - c.txt","object":null,"source":"bisync/deltas.go:391"}
{"level":"notice","msg":"- Path2    Renaming Path2 copy                - /proc/self/cwd/s22/remote/c.txt.conflict1","object":null,"source":"bisync/resolve.go:318"}
{"level":"error","msg":"md5 differ","object":"c.txt","source":"bisync/checkfn.go:86"}      <- exit was 0
{"level":"error","msg":"Failed to copy: failed to open source object: open local/locked.txt: permission denied","object":"locked.txt","source":"operations/copy.go:349"}
```
Progress/stat line (every `--stats` interval at info level; also one final line), `msg` is the human text, the data is in `stats`:
```
{"level":"info","msg":"\nTransferred: 15.059 MiB / 28.610 MiB, 53% ...","stats":{"bytes":15790105,"totalBytes":30000025,"checks":20,"totalChecks":..,"deletes":0,"deletedDirs":0,
 "errors":0,"fatalError":false,"retryError":false,"transfers":4,"totalTransfers":5,"renames":1,"serverSideMoves":1,"speed":0,"eta":null,"elapsedTime":0.99,"listed":32,
 "transferring":[{"name":"big.bin","size":30000000,"bytes":15790080,"percentage":52,"speed":15978265,"speedAvg":0,"eta":null,"srcFs":"...","dstFs":"..."}]}}
```
`transferring` is present only while something is transferring. Reliable fields: files transferred (`transfers`, plus `Copied` lines), deleted (`deletes`, `Deleted` lines), per-file progress (`stats.transferring[].name/bytes/size/percentage`),
error count (`stats.errors`, `fatalError`). **Only free text**: conflicts (see D), which side a line refers to (`Path1`/`Path2` inside `msg`), the reason for an abort (message strings), trash moves are structured only as `object` on `Moved into backup dir`.
Options compared: without `-v` the JSON log has no per-file lines at all (copies are not shown; exit 0 prints nothing). `--stats 1s --stats-log-level NOTICE --stats-one-line` (no `-v`) gives only two lines with a `stats` object and a one-line `msg`
(`10.027 MiB / 19.073 MiB, 53%, 0 B/s, ETA -`), no file names. Adding `-v` gives the per-file info lines too (21 info + 2 notice lines for 2 changed files). `-vv` adds ~100 debug lines and its first lines are plain
text (`2026/11/12 ... DEBUG : Setting --config ...`), i.e. not JSON. The JSON log goes to **stderr**; stdout is empty. A no-change run at `-v` is 14 lines.

### K. Filters

- Direct flags: none rejected. Each was run on a linked pair (re-linked per flag), exit status/behaviour: `--files-from list` (list names a file that
  does not exist) -> exit 7 `Empty current Path2 listing`; `--include *.txt` -> exit 7 access test failed (marker no longer visible); `--exclude *.swp` -> exit 0 (silently
  applied); `--include-from` -> exit 7 empty listing; `--exclude-from` -> exit 0; `--max-age 1d` -> exit 1 `too many deletes (>50%, 6 of 7)` (old files look deleted); `--min-size 1k` -> exit 7 empty listing;
  `--exclude-if-present .nosync` -> exit 0. A malformed `--filter`/`--filter-from` rule is a global error: exit 1 `CRITICAL: Failed to initialise global options: ... malformed rule`.
  No message says "not supported by bisync". The delete guard / empty-listing guard caught the destructive ones, which is luck rather than design. Settings that bisync does not track
  also include `RCLONE_*` environment variables [R] (see E).
- `--filters-file F` (rules `- *.swp`, `- skipdir/**`, `+ **`): first run logs `Using filters file F` and `Storing filters file hash to F.md5` (**next to the filters file**, not in the workdir; keep the
  file path stable and writable). Excluded files were not copied. Unchanged file: exit 0.
- Changed filters file (added `- *.tmp`) on a linked pair: exit **7** `Bisync critical error: filters file has changed (must run --resync): F`, repeated on every run; reverting the file content made it
  pass again (hash compared). **Dropping `--filters-file` altogether on a pair that was linked with one: exit 0, no message** (the removal is not detected).
- A filter added after files exist on both sides does not delete anything (files remained on both sides, K3), but the resync demand still applies.
- **Deleting `F.md5` [R]** (the hash file next to the filters file): exit 7 `Bisync critical error: filters file md5 hash not found (must run --resync): F` (E:filters-md5), also when F itself changed at the same time. The filters file and its `.md5` are state and are never deleted (D-024 item 8).

### L. Case and unicode

Case-sensitive filesystem, so iCloud's case-insensitivity is **not** simulated and R7 stays open.
- `Report.txt` + `report.txt` and `Docs/` + `docs/` created locally: all copied to the other (case-sensitive) side, exit 0, no collision. `REPORT.TXT` created on the cloud side: copied down as a third file.
- `--ignore-case-sync` with `Case.txt` local and `case.txt` remote and the existing `Report.txt/report.txt/Docs/docs` pairs: notices `Duplicate object found in source - ignoring`, then `too many deletes (>25%, 4 of 13)`, exit 1.
- NFC `café.txt` (U+00E9) local vs NFD `café.txt` (`e` + U+0301) remote: treated as the same name; both versions kept. In the first-round run: `md5 differ`, conflict, local copy renamed `café.txt.conflict1`,
  then `error | Path1 file not found in Path2 - café.txt`, `Bisync critical error: path1 and path2 are out of sync, run --resync to recover`, exit 7 [D]. In another run [R] it ended exit 0 with both
  versions renamed `.conflict1`/`.conflict2`. So the outcome is not stable; real iCloud normalisation is [NT].

### M. Timing (local to local, warm cache, 100 directories)

| Files | first link (`--resync`, copies all) | no-change run (baseline flags) | no-change, no `-v`/JSON | one new file | `rclone lsf -R` of one side |
|---|---|---|---|---|---|
| 1 000 | 0.15 s | 0.056 s | 0.058 s | 0.072 s | 0.040 s |
| 10 000 | 0.87 s | 0.19 s | 0.19 s | 0.30 s | 0.051 s |

Workdir size 304 KB / 2.7 MB. This is the floor: no network and no iCloud listing latency; a poll against iCloud will be dominated by listing the remote.

### N. Other findings that affect data safety

All also listed in the Summary: copy-error forces resync (2), stale lock then resync (3), trash overwrite (5), `.partial` leftovers synced in both directions (10), filter flags silently accepted, filters removal undetected and untracked environment (11, K), name-length limit and backend flags (12), NFC/NFD (13), the deterministic resync failure (14), mount inside the folder (19), full trash filesystem (20),
error-level lines that are not errors (9), `--ignore-case-sync` (13). Additionally: cloud-side deletions and overwrites are not recoverable by bisync (only Path1 has a trash unless `--backup-dir2`); the conflict-resolution tie case removes the original name (both versions renamed); the
`Bisync aborted. Error is retryable without --resync` line is printed even when the state really needs a resync.
Resolved in review [R]: the `--resync` failure I saw three times in the first round is the deterministic sub-second mtime case of finding 14, not CPU load.

### O. Mount inside the sync folder [R]

Run inside `unshare -rm` with a tmpfs on `<local>/inner` holding `m1.txt`..`m3.txt`, plus 20 files and the marker (E:mount-inside, `r6.sh`; the developer re-ran it).
- **Linked without `--one-file-system`, then the mount disappears** (the directory stays, empty): the normal run lists `File was deleted - inner/m1.txt` (m2, m3) and deletes them on the
  cloud side (`deletes=3`, exit 0; 3 of 24 entries, under the 25 % guard). A larger mount would trip the guard (or, with the guard off, be deleted).
- **Normal run with `--one-file-system` added to a pair linked without it:** exit 7 `cannot find prior Path1 or Path2 listings` (state file names change with backend flags, finding 12).
- **Linked with `--one-file-system`:** the mount is not listed, so its files are not synced. A file that exists on the cloud side under the mount path (`inner/r.txt`) is downloaded
  **into the mount point** (run 1: `Copied (new) inner/r.txt`, local `inner` shows m1..m3 and r.txt), and on the next run it is "deleted locally" (the flag hides it from the local listing)
  and deleted from the cloud side (`Deleted inner/r.txt`, exit 0).
Conclusion: neither setting is safe. CloudFerry scans the mount table before every run and blocks the pair if any mount point lies inside the local folder (D-024 item 7); it passes no
`--one-file-system`.

## 5. Open questions and things not tested

All of these are [NT]; local directories cannot answer them.
- Real iCloud (`iclouddrive`) behaviour: hashes for `rclone check` and for bisync's comparison, **modtime precision** (it decides how often the sub-second `--resync` failure of finding 14 and equal-mtime ties occur),
  server-side move for `--backup-dir2`, case-insensitivity, rate limits, Recently Deleted, `.partial` naming for uploads.
- **Same-size, different-content detection on a remote without hashes:** a size,modtime comparison cannot see an edit that keeps size and mtime; bisync's conflict check did compare md5 locally (R7), what it does on a remote without hashes is unknown.
- **Behaviour with a partial remote listing** (a listing that silently misses entries, for example after a backend error that rclone does not report): files would look deleted; only the delete guard stands in the way.
- **Clock skew** between this machine and the cloud: `--conflict-resolve newer` and the mtime comparison depend on it.
- **Whether adding `--compare size,modtime` to an already linked pair forces a resync** on a real backend. On local directories it did not (E:recommended-invocation, R7a); with different default comparison settings (for example hashes) it may.
- Network-offline and auth-failure exit codes and messages (FR-11d); whether they are "retryable" in bisync's sense (listing errors were, copy errors were not).
- Kill during the final listing update; what `--recover` actually fixes (no case found where it mattered). `--resilient` is required (finding 17).
- Two bisyncs on the same pair using different `--workdir` (the lock lives in the workdir, so that would bypass it).
- A second process started while a run is older than `--max-lock` (moot: CloudFerry does not pass `--max-lock`).
- Whether leaving a stale `*.partial` in the cloud is cleaned up when it is excluded by the filters file.
- Changed-paths sync (FR-13, spike T-0.2.6) and folder toggles (T-0.2.10): not part of this spike. Note for T-0.2.6: bisync accepts `--files-from` silently and misbehaves (finding 11).
- Decisions taken from this spike and its review: D-024 (invocation, forbidden flags, environment, outcome detection, trash, locks, mounts, ignores), D-025 (link flow), D-026 (recoverable per-file failure), D-027 (strict delete guard), D-028 (45 s shutdown).

## 6. Re-running

See `docs/spikes/bisync/README.md` for the safety rules and how to run a script (`./a.sh /tmp/some-new-dir`). Never point the scripts at a real remote.
`lib.sh` defines the isolation wrapper: it accepts only a new directory under `${TMPDIR:-/tmp}` (never under `$HOME`), creates a sentinel file, and refuses to run unless
`rclone listremotes` prints nothing and `rclone config file` prints `SPIKE_DIR/rclone.conf`. Scripts: `a` first run; `b`, `b2`, `b3` first link / dry-run / backup-dir2 / check+rename / resurrect; `c` normal ops; `d` conflicts;
`e`, `e2` delete guard and empty/missing side; `f` check-access; `g` trash; `h1`..`h6` interruption, locks, partial files (the interrupting scripts start rclone as a background child and signal only its exact PID; nothing is ever signalled by pattern);
`i`, `i2` exit codes and per-file errors; `j`, `j2` JSON log; `k` filters; `l` case/unicode; `m` timing; `flake` the resync probe.
Review round: `r1` delete guard details and environment, `r2` suffix and `--resilient`, `r3` changing files, symlinked trash, filters md5, special files, `r4` mtime/resync, backend flag, path length,
`r5` trash on another filesystem (needs `unshare -rm`), `r6` mount inside the folder (needs `unshare -rm`), `r7` smoke test of the recommended invocation. `evidence/` holds trimmed outputs.
