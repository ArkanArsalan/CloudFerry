# #7 "Sign in again" wherever a sign-in or key error appears (FR-44, D-068)

## Goal
Any sign-in caused error puts the pair in `auth-required`, and every page, banner, Settings and the tray offer a working "Sign in again". A locked keyring is the exception: unlock, then "Try again". Same account keeps files, folder choices and sync records (D-053); another or unknown account goes through the new-account reset. Nothing is deleted.

## Design
- A. `engine.AuthError{Outcome, Msg}` with `errors.Is` for `engine.ErrAuth` / `engine.ErrKeyLocked`. `rclonecmd.ClassifyFailure(exit, stderr)` reuses the pattern table and returns KeyMissing, KeyUnavailable, AuthRequired or Fatal. Every non-bisync rclone error site wraps with it (`listdirs.go`, `cloudfolder.go`, `link.go`; keep the type with `%w`). Auth is matched before Offline. New patterns: `maybe token expired`, `empty token found`, `invalid_grant`, `couldn't fetch token`, `invalidauthenticationtoken`, `aadsts`, `didn't find section in config file`, `status code 421`, `421 misdirected`. A bare 403 is not auth.
- B. Daemon pair flag `authFail{outcome, reason}`, overlaid in `pairOf` like `SignedOut`, with the one-time "auth" notification. Cleared by a finished sign-in, an OK sync or a successful cloud listing. KeyUnavailable sets no flag.
- C. A check or first sync failing with AuthError cancels the pair's queue ("Sign in again, then check again") and does not turn the folder off.
- D. Account check on EVERY successful sign-in (app and CLI): new state field `AccountID` (hash). Previous account = `AccountID`, else `SignedOutID`, else hash of the account key read from the old config before editing. Different or unknown: home pair → existing `finishSignIn` reset, finished before any `SyncNow`. Whole-folder pair: known different → refused and the new session removed (as today); unknown → move the sync listings aside so it is set up again through the normal preview.
- E. Locked keyring during sign-in/out → `keyring_locked` with unlock guidance.

## API
- `Pair.can_sign_in` (own remote and a provider with in-app sign-in).
- `state=auth-required` → `outcome` `AuthRequired|KeyMissing|""` ("" = signed out).
- Errors `auth_required` (401, `api.ErrAuthRequired`), `keyring_locked` (503, `api.ErrKeyringLocked`); message ends "Nothing was changed." Used by cloud list, home folders, check/apply, link preview/apply, rename/switch, add pair, login, sign-out.

## UI
Banner text by outcome (expired / saved sign-in could not be opened / signed out) + "Nothing was lost"; button only if `can_sign_in`, else `auth_help` with Copy. Failed page calls refresh the store and show the same button, then retry after sign-in. Settings uses the provider label. Locked keyring: "Try again" button, never sign-in. Dialog shows `keyring_locked` inline. Tray item "Sign in again…" when a pair is `auth-required` with `can_sign_in`; opens the window and dialog (`?view=signin`).

## Tests
Fakes only. Each pattern; Auth beats Offline; 403 alone is not auth; non-sync calls return 401 and flag the pair with one notification; flag clears; queue cancel keeps folders on; account check cases, no `SyncNow` before reset, CLI too; locked keyring leaves the config unchanged; banner/button unit tests.

## Risks
Patterns are unverified against real accounts (a false match costs one extra prompt). An unknown account means one re-check of the folders (time, not data).
