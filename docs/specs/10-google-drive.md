# #10 Google Drive as a third cloud (FR-46, D-074)

## Intent
Arkan wants Google Drive as a cloud CloudFerry can sync with, next to iCloud Drive and OneDrive, in the next release (v1.1.0, before it is tagged). Someone who keeps files in Google Drive should get the same experience as the other two clouds: pick it at setup or switch to it in Settings, sign in through the browser, and use folders, checks, conflicts, trash, the delete guard and the Cloud tab as today.

## Goals
- Google Drive is a third option on the existing cloud choice: the setup step "Choose your cloud" and the Settings "Cloud" switch (#6, D-067).
- One cloud at a time per pair, exactly as with OneDrive. Switching to or from Google Drive works like the existing switch: sign out, nothing deleted on either side, folders checked again.
- Browser sign-in through rclone, reusing the OneDrive browser flow (`cmd/cloudferry/login_browser.go`).
- Sign-in uses **rclone's built-in Google key** (Arkan chose option A). Settings offers an optional "Use my own Google key" (client ID and secret) for users who hit Google's speed limits.
- Existing iCloud and OneDrive users see no change and no re-link.

## Non-goals
- Two clouds at the same time for one pair (still "phase 2" of D-067).
- Shared drives (team drives) and "Shared with me". Only the user's own My Drive.
- Syncing Google Docs, Sheets, Slides, Forms, Drawings, Sites or Maps.
- A CloudFerry-owned Google key or Google app verification (option B, later if wanted).

## Anti-goals (a failure even if it works)
- Any delete that bypasses the Google Drive bin.
- Sync deleting, overwriting or merging the wrong file when a folder holds two files with the same name.
- Google Docs turning into broken or empty files on the computer, or a local copy being uploaded over a Google Doc.
- The user's own client secret, or any token, showing up in argv, logs or API answers.
- A Google sign-in being silently treated as "the same account" when it is not (D-068).

## Constraints
- Data-safety invariants in `docs/PRD.md` §4.1 hold unchanged.
- Tests use a fake rclone and temp dirs only; never real remotes (`icloud:`, `icloudphotos:`, `onedrive:`, or any Google remote).
- rclone 1.75.2 (bundled) is the only engine; no new Go dependency.
- Remote name follows #6: `cf-<pair>.drive`.

## Approaches considered (sign-in key)
- **A. rclone's built-in key (chosen).** Works at once, no setup. Shared by all rclone users, so big first syncs can be slowed by Google's rate limits (slower, never lossy). Optional own key in Settings.
- **B. CloudFerry's own Google key.** Fastest, Google shows "CloudFerry". Needs a Google Cloud project owned by Arkan, and the full-Drive scope is "restricted": a paid security assessment and weeks of review; until then only listed test users can sign in. Would block the release.
- **C. Every user brings a key.** Free and fast, but too hard for a normal user.

## Decided (by Arkan, or tech lead calls Arkan accepted)
1. **Provider:** new `internal/provider/gdrive` embedding the generic rclone provider, like `onedrive`. Name `gdrive`, label "Google Drive", auth flow `browser`, backend type `drive`, web URL `https://drive.google.com/`, session max age 0, bin "Google Drive bin".
2. **Deletes go to the bin:** `DeleteArgs` force `--drive-use-trash=true`; never pass anything that deletes permanently.
3. **Google Docs and friends are skipped by sync** (rclone `--drive-skip-gdocs` on every sync, check and listing used by sync). The Cloud tab still lists them, marked as Google files, with "Open in Google Drive" (web) as their only action: no download, rename, delete or upload over them.
4. **Same-name files:** rclone logs `Duplicate object found in source - ignoring` / `... in destination - ignoring` (fs/march, NOTICE level) and then acts on only one of the two. When a sync or check log of a folder contains that line, the folder stops exactly like a delete-guard stop: the existing per-folder stop and pair state `attention` ("folder X needs you: two files named Y in Google Drive; rename one there"). Other folders keep syncing. No extra listing per sync. Like a delete-guard stop, automatic runs skip the folder and "Sync now" retries it; the stop clears when that run finds no duplicate. rclone has already acted on one of the two by the time the line appears; it never deletes the other. Nothing is deleted or renamed automatically (no `rclone dedupe`). _(Tech lead call.)_
5. **Scope:** full Drive scope (`drive`), My Drive only: answer "no" to the shared-drive question; never pass shared-with-me flags.
6. **Own key (optional):** Settings → Cloud → "Use my own Google key" with client ID and secret. Saving it signs out and asks to sign in again (the key is part of the sign-in). The key is written into the remote's section of CloudFerry's own rclone config with the existing `editConfig` path (direct config write, encrypted config handled), creating the section if there is none yet; it is used at the next sign-in. It is never passed in argv and never returned by the API (the API returns only whether an own key is set). Removing it clears both values and signs out. _(Tech lead call.)_
7. **Error classification:** Google token errors (`invalid_grant`, `couldn't fetch token`, `token expired`, `unauthorized_client`, `invalid_client`) → auth required; `rateLimitExceeded`, `userRateLimitExceeded`, 403 rate errors and 429 → existing backoff path, with a plain message that Google is slowing things down and the own-key option exists.
8. **Account identity (D-068):** the My Drive root folder ID. Drive IDs are unique, so it is one value per account. rclone looks it up on every start and logs it at debug level (`'root_folder_id = <id>' - save this in the config to speed up startup`) but does not save it. After a successful sign-in CloudFerry runs one cheap listing with `-vv`, takes the ID from that line, and saves it as `root_folder_id` in the remote section (as rclone suggests). `AccountKey()` is `root_folder_id`, so the existing `sha256("gdrive:"+id)` code applies. If the line is missing, identity is "unknown" and D-068's reset applies. _(Tech lead call.)_

## rclone behavior this relies on (read from rclone v1.75.2 source)
- Config questions after `config create cf-<pair>.drive drive --non-interactive`: `config_shared_client_id` (answer `true` = rclone's key; with an own key the client ID is already in the section, so this is skipped), the OAuth states with `config_is_local` (as OneDrive) and the URL `http://127.0.0.1:53682/auth?state=…`, then `config_change_team_drive` (answer `false`). If an own key is set but the shared-key question still comes, answer `true` only when no own key is set; otherwise fail with a clear error.
- `use_trash` defaults to true; CloudFerry still forces it.
- `skip_gdocs` makes Google Docs invisible to rclone, so sync never sees them.
- Without `skip_gdocs`, Google Docs are listed with an export extension (`.docx`, `.xlsx`, `.pptx`, `.svg`) and size `-1`. The Cloud tab lists **without** `skip_gdocs` and treats size `-1` as a Google file, shown without the export extension.
- Rate limits (`rateLimitExceeded`, `userRateLimitExceeded`) are retried inside rclone first.
- Not read: `cmd/bisync`. The builder confirms bisync's listing goes through `fs/march` (duplicate line); if not, the duplicate check also matches bisync's own duplicate message.

**Real-account check (Arkan, before release, scratch Google account only):** sign in, sync a test folder, a Google Doc stays in the cloud only, two same-name files stop the folder, a delete lands in the Drive bin, signing in with another account resets the folders.

## API
- `provider` accepts `gdrive` wherever it accepts `icloud|onedrive` (`POST /v1/pairs`, `POST /v1/pairs/{name}/provider`).
- Browser login endpoints unchanged; Google uses the existing `browser` flow.
- New `PUT /v1/pairs/{name}/provider-key {"client_id","client_secret"}` (empty both = remove own key) → 200 `Pair` with `signed_out:true`; only for `gdrive` (else 400); same 409 rules as the provider switch. `Pair` gains `own_key: bool` for gdrive.
- Cloud list entries gain `google_doc: bool` and `locked: "google_doc"` for Google-native files.
- New engine outcome `DuplicateNames` (a blocked outcome like `DeleteGuard`): the folder is listed as blocked, pair state `attention`, message names the file.
- Bridge methods to match; refresh `app/vendor`.

## UI
- "Choose your cloud" and the Settings switch gain Google Drive (with the Google Drive icon style of the current UI world).
- Sign-in screen copy: "Sign in with Google"; otherwise the OneDrive browser screen.
- Settings → Cloud: "Use my own Google key" (fields, help line linking to rclone's guide, Save/Remove), only for Google Drive.
- Cloud tab: Google Docs marked, only "Open in Google Drive".
- Needs-you panel for duplicate names.
- Mock data for Google Drive.

## Tests
Fake rclone and temp dirs only: provider values and flags (`--drive-use-trash=true`, `--drive-skip-gdocs`, no shared-drive flags); config answers incl. own key, secret never in argv or logs or API; error classification; identity; duplicate detection stops the pair and deletes nothing; Cloud tab marks Google Docs and refuses actions on them; upgrade test: iCloud and OneDrive pairs unchanged (same remote, filters, no check queued).

## Left to the builder
File layout inside the packages, exact UI copy beyond what is quoted, how the duplicate check hooks into the existing check/sync paths, mock content.

## Risks
- rclone's built-in key can be slow on large Drives; documented, own-key escape hatch.
- The duplicate and identity lines come from rclone's log text; a future rclone could change them (rclone is bundled and pinned).
- The real-account check is Arkan's.
