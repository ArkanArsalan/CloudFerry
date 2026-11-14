# Spike T-0.2.6: changed-paths sync (FR-13, R4)

rclone 1.75.2, local directories only, private empty config, scripts and evidence in `docs/spikes/changed-paths/`
(`q1.sh`..`q5.sh`, `lib2.sh`, output in `evidence/`; they reuse `docs/spikes/bisync/lib.sh`). No Go code changed.
Question: can a sync of a few known changed local paths avoid a full two-sided scan and still leave the next full
bisync with nothing to do and no conflict (FR-13 (b))?

## Verdict

| Candidate | FR-13 (a) no remote listing | FR-13 (b) next full bisync clean | Safe | Verdict |
|---|---|---|---|---|
| Limit bisync with `--files-from` / `--include` / filters | n/a | n/a | NO: unlisted files read as deleted | **NO-GO** |
| A. side-channel `copyto`, unguarded | yes | yes | NO: overwrites a remote edit, no conflict copy | **NO-GO** |
| A'. `copyto` guarded by a one-file remote stat against the last bisync listing, then the poll does the full bisync | yes (1 stat + 1 upload) | yes (measured) | yes, with two limits below | **CONDITIONAL GO** |
| B. per-unit bisync (folder-toggle units) | no: lists the unit, not one path | yes | yes | **GO, but a speed-up only, not FR-13 (a)** |
| `--fast-list`, `--no-traverse`, `--ignore-listing-checksum`, `--check-sync=false`, `--max-age`, `--max-depth` | no effect on scope, or unsafe | | `--max-age`/`--check-sync=false` unsafe | **NO** |

Recommendation: A' for single-file create/modify events (FR-13 (a)), B as the general fallback once folder toggles
exist, plain full bisync for everything else. Detail and limits below. Anything marked UNVERIFIED needs the real iCloud.

## Q1. What exists in 1.75.2 (evidence/q1.txt, q1b.txt)

- `bisync --help` lists no path-limiting option of its own. The filter flags (`--files-from`, `--files-from-raw`,
  `--files-from0`, `--include`, `--include-from`, `--max-age`, `--max-depth`) are inherited and accepted, but they only
  shape the listings. `--max-lock` is only lock expiry. `--recover` and `--resilient` only handle interrupted runs.
  `--compare` chooses size/modtime/checksum. `--resync-mode` works only with `--resync`. There is no cached-listing or
  "changed paths" input. (No bisync documentation is installed offline; this is from `--help` and behaviour.)
- `--files-from` with one changed file: bisync lists only that file, so every other file reads as **deleted on both
  sides** ("19 of 21 deleted"). Without the marker in the list, `--check-access` aborts and the saved listings are gone
  ("Must run --resync"). With the marker listed, only `--max-delete` stopped it (exit 1, nothing deleted). On a unit or
  folder where the listed share is above the guard percent it would delete. `--max-age` behaves the same (199 of 211
  deleted, aborted by the guard). `--include` and a changed `--filters-file` demand a `--resync` ("filters file md5 hash
  not found"). All of these are in D-024's never-pass list for good reason: NO.

## Q2. Candidate A: unguarded `copyto` (evidence/q2.txt)

200 files, 10 folders, D-024 invocation. Edit a file, `rclone copyto --no-traverse` it to the remote (rclone keeps the
mtime), then a full bisync:
- Remote untouched: bisync sees the change on both sides, finds "0 differences", copies nothing, exit 0. The next run
  says "No changes found". New file: same. So (b) holds for the uncontended case. Timing: copyto 0.04 s, then bisync
  0.06 s (bisync still does its full scan; nothing is saved unless that run is postponed).
- Remote file ALSO edited (older mtime) before the copyto: copyto overwrites it, bisync reports 0 differences, no
  conflict copy exists anywhere. The reference run without copyto keeps both (`f1.conflict1.txt` on both sides).
  **Silent loss of the remote edit = breaks I-series data safety.** NO-GO unguarded. `copyto --immutable` did not
  stop it either in this test (the remote file was replaced; the copyto exit code was not captured), so it is no guard.

## Q3. Candidate A': guarded copyto (evidence/q3.txt)

Guard per changed file: `rclone lsjson --stat <remote file>` (one lookup, no listing), compare size and modtime
(nanoseconds) with that file's line in bisync's saved `*.path2.lst`. Copy only if equal, or if the file is absent on the
remote and absent from the listing. Otherwise do a full bisync. Results:
- remote unchanged, edit: guard SAFE, copyto 0.03 s, next full bisync 0.05 s finds 0 differences, the one after "No
  changes found" (FR-13 (b) met); new file, absent on remote: same.
- remote edited too: guard UNSAFE, full bisync gives the normal `conflict1` copies, nothing lost.
- new on both sides, remote file deleted meanwhile: UNSAFE, falls back to full bisync.
- Limit 1, a window: a remote edit between the stat and the copyto is lost (tested). It is a few hundred ms wide, but
  not zero. A full bisync has the same race against its own listing; the difference is that it detects it at the end
  or keeps both. Bezon's call whether that residual is acceptable for FR-13.
- Limit 2, it reads rclone's private listing format (`# bisync listing v1`), so it needs the D-026 style version gate
  and a fallback to full bisync when the format or file is missing, older than the last successful run, or a run ended
  in error (`.lst-err`). An own record of "remote state at last sync" would avoid this but costs more code.
- It handles only create/modify of single files. Deletes, renames, directory changes and anything the guard cannot
  prove go to a full bisync. Conflict loser files, hardlinks, and the marker are never candidates.
- UNVERIFIED on iCloud: that `lsjson --stat` gives a modtime equal to the one bisync stored (iCloud modtime
  precision and whether a re-upload keeps our mtime; `--compare size,modtime` relies on it today), the real cost of one
  stat call, and whether a copyto overwrite on iCloud behaves like a plain upload (new item id).

## Q4. Candidate B: per-unit bisync (evidence/q4.txt)

2000 files in 10 folders, whole pair vs 11 units (root + 10 folders), each its own workdir and filters file (D-040).
Local disk, a floor, one change per run:

| Run | Time |
|---|---|
| whole pair, no-op | 0.075 s |
| whole pair, 1 file changed | 0.095 s |
| only the unit with the change | 0.049 s (about half) |
| all 11 units, no-op (a full cycle) | 0.49 s (about 6.5x the whole-pair no-op) |

Correctness: the unit run copies the change, the other units then find nothing, a change in a unit that did not run
waits and is synced by that unit's own run, and a root file is untouched by a folder unit and picked up by the root
unit. Each unit is a full D-024 bisync, so conflict and trash handling are unchanged. It narrows the scan to about 200
of 2000 entries per side by construction (not measured as time on iCloud, UNVERIFIED), but it still lists that whole
unit on both sides, so FR-13 (a) ("without listing the whole remote") is met only for the part of the remote outside
the unit. The cost: every poll cycle runs 11 bisyncs instead of 1 (login, lock and listing round trips each),
so the poll interval, not the event path, pays. It also needs the folder-toggle feature (T-0.2.10 design) first.

## Q5. Other options (evidence/q5.txt)

- `--no-traverse`: bisync prints "does not support it. It will be ignored." No effect.
- `--fast-list`: accepted, same state identity, next run clean; only helps if the backend has ListR. iCloud: UNVERIFIED
  (probably not). Not a path limiter; harmless but unproven, do not add.
- `--ignore-listing-checksum`: accepted, clean. Irrelevant to scope; not adopted.
- `--check-sync=false`: ran clean here but turns off the final listing comparison, a safety check. NO (D-024).
- `--max-age`, `--max-depth`: filter the listings; `--max-age` makes old files look deleted (see Q1). NO.

## Recommendation for the Planner

1. Do not use bisync flags to narrow a run. Nothing in 1.75.2 does it safely.
2. FR-13 (a)+(b) is reachable only by A' (guarded copyto, full bisync left to the normal poll). It satisfies (b)
   with evidence and never silently overwrites, apart from the narrow stat-to-copy window (Limit 1) and rclone's
   private listing format (Limit 2). If Bezon does not accept those, re-scope under FR-13 (c): "safety wins", and FR-13
   becomes "debounced single full bisync" plus B's per-unit runs.
3. Whichever is chosen, the event path never copies by itself unless the guard says SAFE; every other case falls
   back to a full bisync. A test for the "remote changed" case (Q3 #3) must be pinned, like the golden invocation.
4. Real-iCloud check before implementing A' or counting on B's speed-up: listing cost per entry, `lsjson --stat` cost
   and modtime fidelity, overwrite semantics.
