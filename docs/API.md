# CloudFerry daemon API v1

The one local API used by the CLI, the desktop app and (later) the Nautilus extension (FR-19). The daemon (`cloudferry run`) is the only source of truth; clients never read CloudFerry's state files directly.

## Transport

- HTTP/1.1 with JSON bodies over a unix socket: `$XDG_RUNTIME_DIR/cloudferry/daemon.sock` (fallback `<state>/run/daemon.sock`), directory 0700, socket 0600. Same user only.
- One daemon per user: if the socket exists and answers `GET /v1/health`, a second `run` refuses to start; a stale socket file (nobody answers) is removed.
- All paths below are under `/v1`. Request and response bodies are `application/json; charset=utf-8`. Times are RFC 3339 UTC.
- Errors: non-2xx status with `{"error": {"code": "<code>", "message": "<plain English>"}}`. Codes: `not_found`, `bad_request`, `conflict` (for example the pair is not in a state that allows the action), `unavailable` (HTTP 503, or 501 for a feature that is not built yet; for example the history store could not be opened), `internal`.
- The contract is pinned by tests in `internal/ipc`; any change to this file and to the types must go together.

## Types

```jsonc
// Pair
{
  "name": "test",
  "local": "/home/u/CloudFerryTest",
  "remote": "icloud:CloudFerry-Test",
  "provider": "icloud",
  "linked": true,
  "home_mode": true,        // only present (true) for a home mode pair (D-048): local is the home folder
  "paused": false,
  "state": "idle",          // unlinked | idle | pending | syncing | backoff | offline | auth-required | blocked | attention | error | paused
  "reason": "",             // plain English, empty when nothing to say
  "outcome": "OK",          // last engine outcome; "PartlyBlocked" goes with state "attention"
  "last_sync": "2026-11-14T10:00:00Z",   // last successful sync, null if never
  "last_attempt": "2026-11-14T10:00:00Z",
  "next_retry": null,
  "pending": 0,
  "conflicts": ["notes.conflict1.txt"],
  "would_delete": [],       // filled when blocked by the delete guard
  "skipped": [],            // folders not watched (other filesystem)
  "unreadable": [],
  "web_url": "https://www.icloud.com/iclouddrive/",
  "auth_help": "…",         // shown when state is auth-required
  // A locked keyring (own rclone config encrypted, key unreadable) shows state "backoff", outcome "KeyUnavailable" and a reason "…unlock your keyring…"; it retries by itself and deletes nothing.
  "auth_age_days": 3        // whole days since the sign-in was last confirmed (sync, link or login); null if unknown
}

// Event (one per line on the event stream)
{ "seq": 42, "time": "…", "pair": "test", "kind": "state" | "progress" | "transfer" | "conflict" | "error" | "notice" | "files", "data": { … } }
//   state:    data = Pair
//   progress: data = { "bytes": 1200, "total_bytes": 5000, "transfers": 1, "file": "notes.txt" }   (at most 1 per second per pair, not stored)
//   transfer: data = { "op": "upload" | "download" | "delete-local" | "delete-remote" | "conflict", "path": "notes.txt" }  (stored in history)
//   conflict: data = { "path": "notes.txt", "copy": "notes.conflict1.txt" }  (stored in history as kind "conflict": path = original, message = copy)
//   error:    data = { "message": "…" }
//   files:    data = { "pair": "test", "paths": ["/home/u/CloudFerry/a/b.txt", "/home/u/CloudFerry/a"], "all": false }  absolute paths whose state may have changed, with their parent folders up to the pair folder; sent within 500 ms of the change, bursts coalesced (about 2 per second at most); more than 500 paths: "all": true and no paths; not stored in history

// LoginStep (answer of both login endpoints)
{ "done": false, "state": "<rclone state, give it back to login/continue>",
  "question": { "name": "config_2fa", "help": "…", "secret": false, "default": "" },
  "error": "" }            // error: why the previous answer was not accepted; done: true has no other fields

// LinkPreview
{ "local": "/home/u/Fedora Link", "remote": "cf-icloud:Fedora Link",
  "uploads": ["a.txt"], "upload_count": 1,            // each list holds at most 200 names; *_count is the real total
  "downloads": ["c.txt"], "download_count": 1,
  "renames": [{"path": "x.txt", "local_becomes": "x.conflict1.txt"}], "rename_count": 1,   // both versions are kept
  "identical": 5, "created_remote": false, "size_only": false, "token": "…" }

// HistoryEntry
{ "id": 17, "time": "…", "pair": "test", "kind": "transfer" | "conflict" | "error" | "sync", "op": "upload", "path": "notes.txt", "message": "" }
```

State `attention` (folder mode only): the pair is idle, but one or more folders are stopped by the delete guard or are missing, and `reason` reads "folder X needs you: ...". The other folders keep syncing on changes and on the poll; automatic runs skip the stopped folders (they would only trip again). Only a user run (sync now, confirm-deletes) retries them. Switching the folder off, or restoring it and pressing sync now, clears it. `would_delete` lists the files the guard stopped.

## Endpoints

| Method and path | Purpose | Body / query | Response |
|---|---|---|---|
| `GET /v1/health` | is the daemon up | | `{"version": "…", "pid": 123}` |
| `GET /v1/status` | everything at once | | `{"daemon": {"version", "pid", "started"}, "pairs": [Pair], "setup_needed": bool}`; `setup_needed` is `true` (and `pairs` is `[]`) while no folder is configured: the daemon then runs and waits, and the app starts its first-run flow |
| `GET /v1/pairs/{name}` | one pair | | `Pair` |
| `POST /v1/pairs/{name}/sync` | sync now (user action); in folder mode it also retries folders that wait for you (guarded, not forced) | | `202 {}` |
| `POST /v1/sync` | sync now, all pairs | | `202 {}` |
| `POST /v1/pairs/{name}/pause` | pause; a running sync finishes; changes keep being recorded; survives restart | | `200 Pair` |
| `POST /v1/pairs/{name}/resume` | resume; triggers a sync | | `200 Pair` |
| `POST /v1/pairs/{name}/confirm-deletes` | allow ONE forced sync after a delete-guard stop (I4); `409 conflict` unless blocked by the guard, or in state `attention` with a folder the guard stopped (the force then reaches only the folders the guard stopped) | | `202 {}` |
| `POST /v1/pairs` | add a folder (provider icloud, CloudFerry's own rclone config, D-039). The new config text is validated by the same parser as the CLI and the runtime safety check on the resolved folder, then written atomically (temp + rename, 0600) and the pair starts **unlinked** without a restart. The folder is created (0755) if it does not exist but its parent must. `400` for any validation problem (nothing is written or created); `409` if a pair with that name exists, if the name was used before and still has sync state, if the config uses advanced mode (own rclone remotes: edit the file by hand) or the config file has problems | `{"name","local","remote_path"}` (all required), or with `"home_mode": true` (D-048) `{"name","remote_path","home_mode":true}` and `local` empty: the pair's local side is the user's home folder (config key `home_mode = true`, no `local`; the home folder is allowed only this way). Such a pair starts in folder mode with nothing switched on and counts as `linked` at once (every folder and the files in `~` get their own safe first link when switched on); the cloud folder is created by the first switch-on. `400` if `local` is given with `home_mode`. A pair set up the old way (`~/Fedora Link`) keeps working; `Pair.home_mode` is true for a home mode pair | `201 Pair` |
| `POST /v1/pairs/{name}/login/start` | sign in to iCloud for an own-config pair. The password is obscured with `rclone obscure -` (stdin) and written only, obscured, into CloudFerry's own rclone config; it never appears in argv or the environment, in logs, or in an answer, and is not kept after the call. It travels only over the 0600 socket. `400` if rclone or the cloud refuses (wrong password); `409` for an advanced-mode pair. On `done` the sign-in time is recorded and a linked pair is asked to sync | `{"apple_id","password"}` | `LoginStep` |
| `POST /v1/pairs/{name}/login/continue` | answer the question of the previous step (the 2FA code) | `{"state","answer"}` | `LoginStep` |
| `POST /v1/pairs/{name}/link/preview` | what the first link would do; read-only except the small `.cloudferry-marker` file added to both sides. Runs while no sync can start for the pair. `409` if the pair is linked already | | `LinkPreview` |
| `POST /v1/pairs/{name}/link/apply` | the first link (I1: the only API path that can lead to a resync). The engine re-runs the preview and refuses with `409` unless the token still matches; on success the state file says linked and the running syncer switches to linked in place (its first sync starts, no restart). A failure answers with the engine's message, the local files already renamed and where the incomplete link state was kept; no file is deleted and trying again is safe | `{"token"}` of a preview that was shown | `200 Pair` |
| `GET /v1/pairs/{name}/folders` | the pair's top-level folders from both sides (a local readdir and `rclone lsf --dirs-only` with the daemon's isolated config), without those matched by the pair's ignore patterns and without symlinks. Read-only, does not wait for a sync. `409` if the pair is not linked | | `{"mode": "whole"\|"units", "folders": [{"name","id","where","state","reason","outcome"}]}`; `where` is `local`, `cloud`, `both` or `none` (only remembered in the state); `state` is `on`, `off`, `new` (present, not decided yet, not synced) or `missing` (on, but absent on one side; nothing is deleted); in whole mode every folder is `on`; `outcome` is the last sync result of the folder's unit | 
| *(folder mode, D-046)* | A folder entry has `"home": true` for a home folder (synced in place). A full sync run (poll, start, Sync now; not a changed-paths run) switches on, by itself, a new top-level folder that exists on ONE side only (cloud-only or local-only inside the pair's local folder): a first link with nothing on the other side; it is skipped (stays `new`) if anything differs. A new folder on both sides stays `new` and asks (preview). Home folders are never switched on automatically | | |
| `POST /v1/pairs/{name}/folders/enable` | turn a linked whole-mode pair into folder mode (FR-39, D-040 (4)); `folders/disable` goes back. The daemon holds back other syncs, runs one normal (not forced) whole-pair sync that must end OK, then for the top folder's files and each folder not in `off` runs a link preview (this adds the `.cloudferry-marker` on both sides). Any difference (a file to upload, download or rename) refuses with `409` naming the folder and files; all previews must be clean before the first link is applied. Only after every link worked is the state saved and the whole-pair engine state moved to `whole-old-<time>` (never deleted). Any failure before that leaves the pair in whole mode as it was; unit work dirs left by an earlier failed attempt are moved aside to `<id>.old-<time>`, never reused. `409` also if the pair is blocked, paused, not linked or already in folder mode. User-started only (I1) | `{"off": ["Photos"]}` (folders to leave off; every other folder is on) | `{"linked": [...], "off": [...], "whole_kept": "<dir>"}` |
| `POST /v1/pairs/{name}/folders/disable` | turn a folder-mode pair back into a whole pair (FR-39, the reverse of `enable`). `409` unless the pair is in folder mode, linked, not paused and not blocked, and no unit is stopped by the delete guard or missing. Every folder that is `off` or `new` is not synced now and may differ between the sides: each must be named in `include_off`, otherwise `409` lists them and nothing changes (a name that is not such a folder is also `409`). The daemon holds back other syncs, runs one normal (not forced) folder-mode sync that must end OK, then a whole-pair link preview: it may show only differences inside the named folders (anything else is `409`). Then the whole-pair link is applied with that preview (I1: user-started): files that differ keep both versions (the local copy is renamed), files on one side are copied to the other, nothing is deleted. Only then is `<work>/units` (state and unit work dirs) moved to `units-old-<time>`, never deleted. Any failure before that leaves folder mode as it was. Folder markers inside folders stay (they exist on both sides, so the access check finds them) | `{"include_off": ["Photos"]}` | `{"included": [...], "units_kept": "<dir>"}` |
| `POST /v1/pairs/{name}/folders/{folder}/preview` | what switching a folder on would do (folder mode only; the folder is `off` or `new`; it may exist only in the cloud, only on this computer, or on both). It is always a fresh first link: any old work dir of that folder is moved aside first (D-040 (3)). Adds the markers on both sides and, for a cloud-only folder, creates the empty local folder. `409` if the pair is in whole mode, the folder is already on, ignored, or exists nowhere | | `LinkPreview` (`remote` is the cloud folder) |
| `POST /v1/pairs/{name}/folders/{folder}/apply` | switch the folder on: the engine re-runs the preview and refuses with `409` unless the token still matches (same rule as `link/apply`); then the fresh link, and the folder is recorded as on. Files that differ keep both versions, files deleted on one side while the folder was off come back from the other, nothing is deleted. User-started only (I1) | `{"token"}` of a preview that was shown | `200 Pair` |
| `POST /v1/pairs/{name}/folders/{folder}/off` | stop syncing a folder: it is marked off and its work dir moved aside. The cloud is never touched. With `remove_local` the local folder is moved by one rename into the pair's trash as a new run (`trash list/restore` show it as `<folder>/...`); if that is not possible (another file system) it is refused with `409` and nothing is changed. If the delete guard had blocked the pair because of this folder and no unit is blocked any more, the pair returns to a normal state (`unblocked`) and one normal sync, never forced (I4), follows. `409` if the folder is not on | `{"remove_local": false}` (optional) | `{"removed_local", "trash_run", "unblocked", "warning"}` |
| `GET /v1/pairs/{name}/home-folders` | home folders (D-046, FR-39 (g)): the direct, non-hidden, non-symlink folders of the user's home folder (for example `Documents`) with state `on` or `off`. For an `off` folder `reason` says why it cannot be switched on now (whole mode: enable folder mode first; the same name is already synced as a normal folder; a path check failed). Read-only. `mode` is `whole` or `units` | | `{"mode","home_mode","folders":[{"name","state","reason","note","outcome","where","size_bytes","suggested"}],"root_files"}` |
| `POST /v1/pairs/{name}/home-folders/{folder}/preview` | like `folders/{folder}/preview`, for `~/<folder>` ↔ `<remote>/<folder>` (synced in place, nothing is copied into the pair's local folder). `409` if the pair is in whole mode (nothing is migrated silently), the folder is hidden, a symlink, a mount point or has a mount inside, overlaps CloudFerry's dirs or any pair, or `<remote>/<folder>` is already synced as a normal folder; the checks are repeated before every run of the unit (a failing check stops only that unit: `AccessCheckFailed`, nothing is changed) | | `LinkPreview` |
| `POST /v1/pairs/{name}/home-folders/{folder}/apply` | switch the home folder on (token of the preview; same rules as `folders/{folder}/apply`). Never switched on automatically | `{"token"}` | `Pair` |
| *(home mode, D-048)* | For a home mode pair `GET home-folders` lists every visible top-level folder of `~` (never hidden ones or symlinks) plus folders that exist only in the cloud: `where` is `local`, `cloud` or `both` (old-style pairs: always `local`); `size_bytes` is the size on this computer, counted in the background with a time limit per folder and cached, `-1` while it is still being counted (ask again; never blocks), `0` for a cloud-only folder; `suggested` is true for Desktop, Documents, Pictures, Music, Videos, Downloads, Projects and the localized names of the XDG ones (`~/.config/user-dirs.dirs`); `home_mode` is true; `root_files` is `{"state":"on"\|"off","count","size_bytes","outcome"}` for the visible files directly in `~`. A cloud-only folder is created empty in `~` by its preview (so the marker has a place). A folder made on another device in the cloud folder after the first sync is created in `~` and switched on by itself (full runs, only if the first preview shows nothing to upload or compare); one that exists in `~` already stays `off` and its `note` (a soft hint; `reason` is only for hard refusals, the folder can still be switched on) asks the user; the cloud top-level listing behind this call is cached for about 30 s (dropped when a folder is switched on or off and after a sync); a preview that fails removes the empty `~/<name>` it made; the generic `folders*` endpoints (`folders`, `folders/enable`, `folders/disable`, `folders/{f}/preview|apply|off`) answer `409` "this pair syncs your home folder; use home-folders" for a home mode pair; a folder made in `~` is never switched on by itself. The first look at the cloud only records what is there, so folders that existed before are never created without the user. Works on a freshly signed-in pair with nothing linked yet; each call stands on its own | | `HomeFolderList` |
| `POST /v1/pairs/{name}/home-files/preview` | home mode only (`409` otherwise): the safe first link of the files directly in `~` ↔ the files directly in the cloud folder; read-only except the marker files. Its filters exclude every folder and every hidden entry (except its own marker), so nothing below the top level or hidden is read, listed or changed | | `LinkPreview` |
| `POST /v1/pairs/{name}/home-files/apply` | switch those files on (token of the preview; same rules as `link/apply`) | `{"token"}` | `Pair` |
| `POST /v1/pairs/{name}/home-files/off` | stop syncing them; nothing on either side is touched | | `FolderOffResult` |
| `POST /v1/pairs/{name}/home-folders/{folder}/off` | stop syncing the home folder. Neither `~/<folder>` nor the cloud copy is touched; there is no `remove_local` for a home folder (`folders/{folder}/off` with `remove_local` is refused for one too) | | `FolderOffResult` |
| `GET /v1/conflicts` | conflict copies that still exist, newest first; one resolved with "keep both" is no longer listed | `?pair=` | `[{"pair","path","copy","time","original_size","original_mtime","copy_size","copy_mtime"}]` (sizes in bytes; the two times are null if that file is gone) |
| `POST /v1/conflicts/resolve` | keep one version of a conflict. The discarded file is moved to the pair's trash (never deleted; `cloudferry trash list/restore` see it) and the next sync carries the change to the cloud. Waits (up to 50 s, then `503 unavailable`) for a running sync and holds back new ones meanwhile. `400` unless `path` and `copy` are clean relative paths inside the pair folder (no `..`, no symlink on the way) and `copy` is `<stem>.conflict<N><ext>` next to `path`; `404` if a file is missing; `409` if the pair fails its safety check. Recorded in the history as kind `conflict`, op `resolved`, path = the copy, message `kept original`, `kept copy` or `kept both` | `{"pair","path","copy","keep"}`; `keep` is `original` (trash the copy), `copy` (trash the original, the copy takes its name) or `both` (nothing changes on disk) | `200 {}` |
| `GET /v1/config` | the effective, validated config (read-only; no secrets, never the rclone config key). Editing is done in the file, then the daemon is restarted | | `{"config_path", "daemon": {"notifications", "rclone_mode": "own" or "advanced", "rclone_config_encrypted": true/false (own mode only, omitted in advanced mode; false = not created yet or not encrypted because there is no keyring)}, "pairs": [{"name","local","remote","provider","debounce","max_wait","poll_interval","max_delete_percent","trash_retention","ignore"}]}`; the three timings are seconds, `trash_retention` is `"forever"` or like `"30d"`, `ignore` is the built-in patterns plus the pair's own |
| `GET /v1/history` | past activity, newest first | `?pair=&kind=&q=&before=<id>&limit=50` (limit ≤ 500) | `{"entries": [HistoryEntry], "next_before": <id or null>}` |
| `GET /v1/events` | live stream (newline-delimited JSON, `Content-Type: application/x-ndjson`), starts with one `state` event per pair (its `seq` is the latest number, it is not replayed). A blank line every 15 s is a heartbeat: skip it. A client that falls more than 256 events behind is disconnected: reconnect with `since` | `?since=<seq>` replays the last 1000 events with a higher seq | stream of `Event` |
| `GET /v1/trash` | trash items | `?pair=` | `[{"pair","run_id","run_time","path","size"}]` |
| `POST /v1/trash/restore` | restore one item | `{"pair","run_id","path"}` | `{"restored_as": "…"}` |
| `GET /v1/files/status` | per-file state (FR-20; Nautilus emblems), from in-memory sets, no disk walk. More than 1000 paths or a relative path: `400 bad_request`. A folder shows the worst state below it | `?path=<abs>` (repeatable, ≤ 1000) | `[{"path","state"}]` in the order asked. state, highest first: `outside` (not in a pair, or in CloudFerry's own dirs), `ignored`, `off` (inside a top-level folder that is switched off; units mode; new folders count as off), `error` (named in the last run's errors), `conflict` (original or copy), `syncing` (pending and the pair is syncing), `pending` (in the journal, not acknowledged), `synced` |

Not in v1 (later): changing settings through the API.
