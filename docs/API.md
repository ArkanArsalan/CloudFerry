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
  "paused": false,
  "state": "idle",          // unlinked | idle | pending | syncing | backoff | offline | auth-required | blocked | error | paused
  "reason": "",             // plain English, empty when nothing to say
  "outcome": "OK",          // last engine outcome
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
  "auth_age_days": 3        // whole days since the sign-in was last confirmed (sync, link or login); null if unknown
}

// Event (one per line on the event stream)
{ "seq": 42, "time": "…", "pair": "test", "kind": "state" | "progress" | "transfer" | "conflict" | "error" | "notice", "data": { … } }
//   state:    data = Pair
//   progress: data = { "bytes": 1200, "total_bytes": 5000, "transfers": 1, "file": "notes.txt" }   (at most 1 per second per pair, not stored)
//   transfer: data = { "op": "upload" | "download" | "delete-local" | "delete-remote" | "conflict", "path": "notes.txt" }  (stored in history)
//   conflict: data = { "path": "notes.txt", "copy": "notes.conflict1.txt" }  (stored in history as kind "conflict": path = original, message = copy)
//   error:    data = { "message": "…" }

// HistoryEntry
{ "id": 17, "time": "…", "pair": "test", "kind": "transfer" | "conflict" | "error" | "sync", "op": "upload", "path": "notes.txt", "message": "" }
```

## Endpoints

| Method and path | Purpose | Body / query | Response |
|---|---|---|---|
| `GET /v1/health` | is the daemon up | | `{"version": "…", "pid": 123}` |
| `GET /v1/status` | everything at once | | `{"daemon": {"version", "pid", "started"}, "pairs": [Pair]}` |
| `GET /v1/pairs/{name}` | one pair | | `Pair` |
| `POST /v1/pairs/{name}/sync` | sync now (user action) | | `202 {}` |
| `POST /v1/sync` | sync now, all pairs | | `202 {}` |
| `POST /v1/pairs/{name}/pause` | pause; a running sync finishes; changes keep being recorded; survives restart | | `200 Pair` |
| `POST /v1/pairs/{name}/resume` | resume; triggers a sync | | `200 Pair` |
| `POST /v1/pairs/{name}/confirm-deletes` | allow ONE forced sync after a delete-guard stop (I4); `409 conflict` unless blocked by the guard | | `202 {}` |
| `GET /v1/conflicts` | conflict copies that still exist, newest first; one resolved with "keep both" is no longer listed | `?pair=` | `[{"pair","path","copy","time","original_size","original_mtime","copy_size","copy_mtime"}]` (sizes in bytes; the two times are null if that file is gone) |
| `POST /v1/conflicts/resolve` | keep one version of a conflict. The discarded file is moved to the pair's trash (never deleted; `cloudferry trash list/restore` see it) and the next sync carries the change to the cloud. Waits (up to 50 s, then `503 unavailable`) for a running sync and holds back new ones meanwhile. `400` unless `path` and `copy` are clean relative paths inside the pair folder (no `..`, no symlink on the way) and `copy` is `<stem>.conflict<N><ext>` next to `path`; `404` if a file is missing; `409` if the pair fails its safety check. Recorded in the history as kind `conflict`, op `resolved`, path = the copy, message `kept original`, `kept copy` or `kept both` | `{"pair","path","copy","keep"}`; `keep` is `original` (trash the copy), `copy` (trash the original, the copy takes its name) or `both` (nothing changes on disk) | `200 {}` |
| `GET /v1/config` | the effective, validated config (read-only; no secrets). Editing is done in the file, then the daemon is restarted | | `{"config_path", "daemon": {"notifications", "rclone_mode": "own" or "advanced"}, "pairs": [{"name","local","remote","provider","debounce","max_wait","poll_interval","max_delete_percent","trash_retention","ignore"}]}`; the three timings are seconds, `trash_retention` is `"forever"` or like `"30d"`, `ignore` is the built-in patterns plus the pair's own |
| `GET /v1/history` | past activity, newest first | `?pair=&kind=&q=&before=<id>&limit=50` (limit ≤ 500) | `{"entries": [HistoryEntry], "next_before": <id or null>}` |
| `GET /v1/events` | live stream (newline-delimited JSON, `Content-Type: application/x-ndjson`), starts with one `state` event per pair (its `seq` is the latest number, it is not replayed). A blank line every 15 s is a heartbeat: skip it. A client that falls more than 256 events behind is disconnected: reconnect with `since` | `?since=<seq>` replays the last 1000 events with a higher seq | stream of `Event` |
| `GET /v1/trash` | trash items | `?pair=` | `[{"pair","run_id","run_time","path","size"}]` |
| `POST /v1/trash/restore` | restore one item | `{"pair","run_id","path"}` | `{"restored_as": "…"}` |
| `GET /v1/files/status` | **v0.4, not implemented yet** (answers `501 unavailable`, "not available until v0.4"); per-file state for paths (later: Nautilus) | `?path=<abs>` (repeatable, ≤ 1000) | `[{"path","state"}]` state: synced, syncing, pending, conflict, error, ignored, outside |

Not in v1 (later): link from the API, changing settings through the API, login. Until then the app runs `cloudferry link` / `cloudferry login` itself or tells the user to.
