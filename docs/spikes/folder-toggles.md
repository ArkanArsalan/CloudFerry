# Spike T-0.2.10: folder toggles as sync units (FR-39, D-015)

rclone v1.75.2, local directories only (`bisync/lib.sh` isolation: `env -i`, private empty config, no remote names).
Every run uses the D-024 invocation (RECFLAGS in lib.sh + `--filters-file`); each unit has its own `--workdir`
and a fresh `--backup-dir1`. Run `bash tN.sh /tmp/cf-ftN` from `docs/spikes/folder-toggles/` (TMPDIR is unset here, so /tmp).
Scripts: `ft.sh` (helpers), `t1.sh`..`t7.sh`. Evidence: `folder-toggles/evidence/tN.txt` (trimmed output).

## Short answers

**Q1 Root-files unit (evidence/t1.txt). Works.** Filter lines (the pair's own ignore lines such as `- *.partial` come first):
```
- *.partial
- /*/
- /*/**
```
Link, then added a top-level folder on each side, removed one, edited inside folders, created an empty folder: the next
run exits 0 with **no "filters changed" error**; only root files moved (c.txt down, d.txt up, a.txt deleted in the cloud).
Folder contents and empty folders were never listed or touched. The filters file is constant, so its md5 never changes.
The marker (`/.cloudferry-marker`) stays in the unit because only directories are excluded.

**Q2 Marker (evidence/t2.txt). One marker per unit folder, on both sides.** `--check-access` looks for the check file
inside the unit's own paths: with the marker only in the pair root, a unit on `L/Work` <-> `R/Work` fails
("Failed to find any files named .cloudferry-marker", exit 7); with the marker on one side only it fails
("Path1 file not found in Path2"); with it on both sides the link and normal runs work. If the marker disappears from one
side later, the run aborts exit 7, retryable without resync under `--resilient` (safe stop). The root unit does not see the
Work marker (excluded with its folder), so there is no overlap.
Scheme: root unit uses `<pair>/.cloudferry-marker`; folder unit uses `<pair>/<Folder>/.cloudferry-marker`, created on
both sides (mtime preserved, as in D-025) before that unit's first link.

**Q3 Switch off / on (evidence/t3.txt).**
- Off: root unit stays quiet. Edits, a deleted file, new files and even `rm -r L/Work` while off: root unit says
  "No changes found" or only syncs root files, 0 deletes, 0 errors. Cloud copy is untouched.
- On with STALE listings (old workdir kept): (a) local folder gone: listing error, abort, nothing deleted
  (safe, but only by luck of the "directory not found" check); (b) folder recreated empty: "too many deletes
  (>25%, 2 of 3)" trips the guard; (c) folder restored from an old copy with a few edits: the old deletions are replayed
  as **cloud deletes** (`Deleted work1.txt` on Path2, not in our trash, because `--backup-dir1` covers Path1 only) and
  differing files get `conflict1/conflict2` copies, because the stale baseline has no meaning any more.
  Everything that happened while off is mis-read as a fresh intent.
- On with a FRESH link (listings moved aside, D-025 flow): 0 deletes, union of both sides, `check --combined` lists
  what differs, the differing file is renamed first (`work2.local-copy.txt`) so both versions survive. Files deleted
  locally while off come back from the cloud (the D-030 re-link note, shown to the user in the preview).
Decision: **switch-on always does a fresh first link** (move the old unit workdir to `failed-<ts>/`-style
`old-<ts>/`, never delete it). Cost is one `check` and one resync of one folder.

**Q4 Migration (evidence/t4.txt). Works, nothing moves.** Whole-pair state (200 files in F1..F5, 2 root files) linked and
synced clean, then retired (workdir moved to `engine/<pair>/whole-retired`, not deleted). Rule: for each unit, create the
marker on both sides (the only file written; it was also added on both sides), `rclone check --combined` shows only `=`,
`bisync --resync --resync-mode path2`. Result: 0 copy/delete lines in all 6 links, names/sizes/mtimes of both sides identical
before and after (markers excluded from the comparison), trash empty, then 6 normal no-op runs exit 0.
Time (local disk, a floor): whole pair no-op 0.04 s; linking 6 units 0.5 s total; 6 no-op unit runs 0.27 s (about
7x the whole-pair no-op, ~45 ms per unit run). Network cost UNVERIFIED: each unit run adds its own login/listing/lock
round trips on iCloud; the number of listed entries stays the same.
Marker note: units that start from a whole-pair state need the marker added in each folder first (Q2), or the link fails exit 7.

**Q5 --max-delete per unit (evidence/t5.txt, t7.txt).** The percent counts entries of the unit, marker included.
Whole pair (200 files), deleting 3 of the 4 files of Small: 3/200, guard silent, 3 cloud deletes. Same deletion in the
Small unit: "too many deletes (>25%, 3 of 5)", pair unit blocked, 0 deleted. Deleting 1 of 4 passes (20 %). Consequences:
(1) a per-unit guard is never weaker than the whole-pair guard (it catches "delete one whole folder", which a whole-pair
percentage lets through when the folder is under 25 % of the pair), (2) it is noisy for small units: units with fewer than
4 entries trip on a single deleted file (1 of 3 = 33 %; 1 of 5 = 20 % passes), and
a user tidying a 3-file folder gets a "confirm deletes" prompt. D-027 forbids a floor; this is Bezon's call (see risks).
A folder removed entirely on one side: listing error, abort, nothing deleted (any guard percent).

**Q6 New folders (evidence/t6.txt).** `rclone lsf --dirs-only <root>` prints `Name/` per top-level directory for both the
local dir and the (here local) remote root; it also lists dot-folders and names with spaces, so the engine needs a
policy for hidden folders and the ignore rules. A new folder is only a candidate (shown as "available, off") until the user
switches it on. Switching on = marker both sides, `check`, rename differing, resync path2. Verified: local-only folder
uploaded (1 copy, no duplicate), cloud-only folder downloaded, same-named folder on both sides with one differing file and one
unique file each: all 4 files exist on both sides, nothing lost or duplicated. The root unit ignored all of them throughout.

**Q7 Move between units (evidence/t7.txt).** Two units cannot see a move: it is delete + copy.
Local move `Work/a` -> `Docs/a`: Work unit deletes `a` in the cloud (**no trash**: `--backup-dir1` is the local side;
iCloud's Recently Deleted is the only copy), Docs unit uploads it. Cloud move: Docs unit downloads it, Work unit deletes the
local copy and it **goes to trash** (`trash/work-<run>/work2.txt`). Both orders ended with the file in the right place
in these runs; the only risk is a crash between the two unit runs (next run completes it; the file still exists on one side).
The delete leg also counts against that unit's guard (Q5).

## Recommended design

- **Units per pair:** `root` (files directly in the pair root) plus one unit per switched-on top-level folder. All units
  of a pair are serial, under the existing per-pair lock (I5: never two bisync runs on one pair at once).
- **Paths:** workdir `<state>/engine/<pair>/units/root/` and `<state>/engine/<pair>/units/<folder-id>/`;
  filters `<state>/filters/<pair>/root.txt` (the three lines above) and `<state>/filters/<pair>/<folder-id>.txt`
  (pair ignore rules only; root-anchored ignore rules like `/build` would then mean "inside this folder": translate or reject);
  trash `<data>/trash/<pair>/<unit>/<run-id>/` (one exclusive-mkdir run dir per unit run).
  `folder-id` = a safe encoding of the folder name (the name may contain spaces, dots, case-only differences).
- **Marker:** one `.cloudferry-marker` at the root and one in every switched-on folder, both sides, created before that
  unit's first link; never edited. A missing marker stops that unit only.
- **Run order within a pair:** `root` first, then folders in name order, one at a time, each a full D-024 invocation.
  A blocked unit (guard, access, relink) does not stop the others but the pair status reports "partly blocked"; no unit
  is retried in parallel. Reason for the order: it is deterministic; no order is safer for moves (Q7), both end consistent.
- **Switch on:** always the fresh first link (D-025/D-030 flow) for that folder; keep the old workdir as `old-<ts>`.
  **Switch off:** just stop running the unit, keep the local copy and the workdir (renamed, not deleted), never delete in the cloud.
- **Migration of an existing linked pair:** only right after a clean sync of the whole pair (a run that exits 0 and
  reports no changes, nothing blocked). Retire the whole-pair workdir (move aside), then for each folder create the marker on
  both sides and link the unit with `check` (all `=` expected; if anything else shows, stop and refuse), plus the root unit.
  Folders the user has not switched on get no unit; their files stay on both sides, simply no longer synced.
- **Detection:** list top-level directories on both sides each poll cycle (lsf --dirs-only), compare with known units.

## Risks

1. Small-unit delete guard noise (Q5): decision for Bezon (D-027 forbids a floor). Alternative that keeps strictness: keep the
   per-unit percent, but let the "confirm deletes" prompt be cheap for units with few entries.
2. Switch-on with stale state replays old deletes into the cloud, and cloud-side deletes are not in our trash (Q3/Q7).
   Mitigation: always fresh link.
3. Per-unit overhead on real iCloud (login, rate limits, listing round trips): UNVERIFIED, measure in the milestone test with a
   real account.
4. Filter portability: ignore patterns anchored at the pair root change meaning inside a unit; the root unit's three lines
   must never change (changing them forces a resync of every pair).
5. A folder renamed locally = a new top-level folder (old unit: folder missing, listing error, aborts; new one: needs
   switch-on and a first link); not tested end to end. UNVERIFIED.
6. Case-insensitive collisions between unit folders (`Work` vs `work` on iCloud), unit folders nested in other units,
   and symlinks as top-level folders: UNVERIFIED.
7. Cloud move + failed second unit leaves one file in two folders, or none locally, until the next run: safe but surprising.
8. Local disk only: all timings are a floor; iCloud error texts for network faults are still UNVERIFIED (D-034).
