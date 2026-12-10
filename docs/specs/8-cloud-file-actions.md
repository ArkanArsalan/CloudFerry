# #8 Cloud tab as a file manager (FR-45, D-070)

Agreed by Arkan 2026-12-10, all three phases. Supersedes the read-only rule of D-056(b).

## Rules for every phase
- All cloud work runs in the daemon via `rclonecmd.Runner`, isolated config, `signInOr`/`signInResult` (auth → `auth_required`, existing SignInPrompt). A failed listing or action never empties the view (I2); after an action the tab re-lists from the cloud.
- The user may act anywhere in the drive, only by their own action. Sync still never touches anything outside its folder.
- Never overwrite: check the name first, ignoring case → 409 `exists` ("Keep both" adds " (1)", or "Skip"). Uploads pass `--immutable` (except the explicit upload-back of phase 3).
- Transfers (open, download, upload, copy) are jobs: one running per pair, cancellable, progress on `/v1/events` (`progress`, `phase:"transfer"`, `job`). Downloads go to `<name>.part`, renamed when complete; cancel leaves nothing; leftovers removed at daemon start.
- New folder, rename, move, delete run inside `d.s.RunIdle` when they touch the synced area (never during bisync, I5).
- Locked entries (`locked` = `cloud_folder` | `synced_folder` | `marker`): the pair's cloud folder (and its parents), a switched-on folder (switch it off first), `.cloudferry-*`. No rename/move/delete (all or nothing for a selection); open/download work. This covers the folders of every pair that may use the same cloud (all, unless two own-config pairs differ in provider or in known account), and so does the wait for syncs.
- Sync then does the rest: local deletes/replacements go to CloudFerry's trash (I3), the delete guard stays (I4). A move out of the synced folder is a delete on the computer: confirm and say so.
- Folder rename/move needs `CanDirMove`, else 501 `rename_unsupported`.

## Phase 1 (no cloud writes)
Open, download/save to computer (files and folders), open the local synced copy and "Show in Files", properties, multi-select, context menu, keys (Enter, Backspace/Alt+Up, Ctrl+A, F5), transfers tray.
Open: inside a switched-on synced folder with a local copy → the local copy; else a **read-only (0444)** copy in `$XDG_DATA_HOME/cloudferry/open/<pair>/<hash>/` (not the cache, so a cleaner cannot remove unsent changes), `xdg-open`; pruned after 7 days. Over 500 MB asks first.

## Phase 2 (writes)
New folder, upload (button; drag and drop via Wails file drop if the WebKitGTK spike works), rename, move ("Move to…" picker, drag onto folder), copy (iCloud has no server-side copy: rclone downloads and re-uploads), delete.
Delete: preview (files, folders, bytes, local copies affected, bin name) with a token, then delete by token. `Provider.Bin()`: iCloud "iCloud trash (Recently Deleted)" (rclone 1.75.2 uses `moveItemsToTrash`; Arkan confirms on a scratch file), OneDrive "OneDrive recycle bin" (never `hard_delete`), "" otherwise → delete not offered.

## Phase 3
- Opened unsynced copies become writable and tracked (cloud size+modtime at download, local hash). A changed copy is listed as "edited" with "Upload changes" / "Discard". If the cloud file changed meanwhile, the upload goes beside it as `name (conflicted copy <date>)`; nothing is lost. Upload is refused if CloudFerry signs the pair in and the copy's or the current account is unknown (a configured rclone remote has no account; its name and provider are compared). Pruning never removes a changed, not uploaded copy.
- Cut/copy/paste in the tab (Ctrl+X/C/V) using move/copy.
- CLI: `cloudferry cloud ls|get|put|mkdir|mv|cp|rm` (rm shows the preview and asks; mv out of the synced folder asks too).

## API
- `GET /v1/pairs/{name}/cloud/list` adds `local_dir`, `bin`, per entry `locked`.
- `POST .../cloud/jobs {kind:"open"|"download"|"upload"|"copy", paths, dest, conflict:""|"keep_both"|"skip"}` → 202 `CloudJob {id,kind,state,bytes_done,bytes_total,files_done,files_total,current,error,results}`. `upload.paths` absolute local; `download.dest` absolute local folder. `GET .../cloud/jobs`; `DELETE .../cloud/jobs/{id}` cancels.
- `POST .../cloud/mkdir {path}`, `.../cloud/rename {path,new_name}` → `CloudEntry`; `.../cloud/move {paths,dest_dir,conflict}` → `{moved}`; `.../cloud/delete/preview {paths}` → `{files,folders,bytes,local_files,bin,token}`; `.../cloud/delete {token}` → `{deleted}`.
- Phase 3: `GET .../cloud/edits` → `[{id,path,local,state:"unchanged"|"modified"|"conflict"}]`; `POST .../cloud/edits/{id}/upload` → `CloudJob`; `DELETE .../cloud/edits/{id}`.
- Errors: 400 `bad_request`, 404 `not_found`, 409 `exists`/`protected`/`conflict`/`auth_required`, 501 `rename_unsupported`.
- Bridge: `CloudOpen` (only paths under the open cache or a pair's local folder), pick folder/files dialogs, `ShowLocal`, plus one method per route.

## Tests
Local dir / fake rclone only. Protected items (also in a selection), case-only collisions, no overwrite, stale/replayed delete token, RunIdle, cancel leaves no `.part`, auth/network errors, path traversal in names and open paths, move out of sync, edited copy never pruned, cloud-changed-while-editing.

## Risks
Slow copy/move without server-side support; job list lost on restart; iCloud trash visibility unconfirmed; drag and drop on WebKitGTK unproven.
