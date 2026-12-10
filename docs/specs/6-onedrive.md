# #6 OneDrive next to iCloud Drive (FR-43, D-067)

## Goal
Choose OneDrive instead of iCloud at setup; switch later in Settings. One cloud at a time per pair. Folder toggles, checks, conflicts, trash, delete guard, sign-out, cloud-folder rename/switch and the Cloud tab work the same. Existing iCloud users see no change and no re-link. Personal and work/school accounts (own OneDrive; no SharePoint). Cloud folder name stays "Fedora Link".

## Design
- `provider.Provider` gains `Label()` ("iCloud Drive"/"OneDrive"), `AuthFlow()` ("apple_id"/"browser"/""), `BackendType()`, `SessionMaxAge()` (30 d / 0), `AccountKey()` ("apple_id"/"drive_id"), `ExtraIgnores()`. New `internal/provider/onedrive` embeds the generic rclone provider, like `icloud`. `WebURL` `https://onedrive.live.com/`. Session-age warnings use `SessionMaxAge`, not `== "icloud"`.
- Remote name: iCloud keeps `cf-<pair>`; others `cf-<pair>.<provider>`, so bisync listings of two clouds never mix.
- Extra ignores (OneDrive only, matched in any capitals as `[Cc][Oo][Nn]` classes; iCloud filters stay byte-identical): `.lock`, `CON`, `PRN`, `AUX`, `NUL`, `COM0`-`COM9`, `LPT0`-`LPT9`, `desktop.ini`, `~$*`, `*_vti_*`, via `config` `Env.ProviderIgnores`.
- Browser sign-in, run by rclone: `config create cf-x.onedrive onedrive --non-interactive`; answer `config_is_local=true` with `--continue` and `config_auth_no_browser=true` (rclone must not open a browser itself; the app or the user opens the page); rclone serves OAuth on 127.0.0.1:53682. Stream stderr, take only a URL matching `^http://127\.0\.0\.1:53682/auth\?state=[A-Za-z0-9_-]+$`. Then answer `config_type=onedrive`, `config_driveid`=default, `config_drive_ok=true`. Tokens never in argv or logs. 10 min limit, one browser sign-in per daemon, cancellable (SIGTERM), inside `RunIdle`, encrypted config handled as in `editConfig`.
- Account identity: see `7-sign-in-again.md` (iCloud: existing `appleIDHash`; others `sha256("<provider>:"+drive_id)`).
- Switch cloud (home pairs only): sign out first (keeps everything, D-053), rewrite only the `provider` line of `config.toml` atomically, update memory. The next sign-in is always "another account" → records moved aside, folders off, checks queued. Nothing is deleted on either side. Switching back before signing in resumes.
- Errors: `invalid_grant`, `couldn't fetch token`, `maybe token expired`, `invalidauthenticationtoken`, `aadsts` → AuthRequired. 429 stays on the backoff path.
- Never pass `--onedrive-hard-delete` or `--ignore-size`.

## API
- `Pair` + `provider_label`, `auth_flow`.
- `POST /v1/pairs` optional `provider` `icloud|onedrive` (default icloud, else 400).
- `login/start` for `browser`: body `{}` (apple_id/password → 400); answer within 20 s `{"done":false,"state":"browser","waiting":true,"browser_url":…}`. Same pair again returns the same step; another pair → 409.
- `login/continue {"state":"browser","answer":""}` long-polls ≤ 50 s: waiting step, `{"done":true}` or an error.
- `POST /v1/pairs/{name}/login/cancel` → 200 `Pair`.
- Error codes `browser_timeout` (500), `browser_denied` (400), `port_busy` (409), `cancelled` (409). Plain-English messages, never rclone text.
- `POST /v1/pairs/{name}/provider {"provider"}` → 200 `Pair` (`signed_out:true`). 409 non-home/advanced pair, check or first sync queued or running, rename/switch in progress; 400 unknown; same provider → 200 unchanged.
- Bridge: `OpenAuthURL(url)` (only the 127.0.0.1:53682 URL), `LoginCancel`, `SwitchProvider`, `AddPair` with provider. Refresh `app/vendor` (`go mod vendor` in `app/`).

## UI
Setup step "Choose your cloud"; OneDrive sign-in screen ("Sign in with Microsoft", waiting state, "Open the page again", Cancel, error states); sign-in dialog picks its flow from `auth_flow`; Settings "Cloud" section with switch + confirmation ("Your files stay on this computer and in <old>. CloudFerry signs out, you sign in to <new>, and every folder that was on is checked again; nothing is deleted."); replace hard-coded "iCloud" with `provider_label`; OneDrive mock.

## Tests
Fake rclone and temp dirs only (never `icloud:`, `icloudphotos:`, `onedrive:`): URL extraction, token never in argv, timeout/cancel/port busy/denied; identity cases; upgrade golden test (same remote, dest, filter bytes; no check queued); classify; switch 409 cases and one-line config change.

## Risks
rclone's non-interactive OAuth behaviour and URL line are verified only up to `config_is_local` (spike first); real-account test is Arkan's. OneDrive Business rewrites Office files on upload (can block a unit; documented). Phase 2 (both at once) would be a second, non-home folder pair.
