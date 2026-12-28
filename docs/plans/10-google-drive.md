# Google Drive Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task, with the project's own agents (CLAUDE.md "Dispatch rules"). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Google Drive as a third cloud next to iCloud Drive and OneDrive (#10).

**Architecture:** A new `internal/provider/gdrive` provider like `onedrive`, reusing the browser sign-in. Google specifics live in the remote's rclone config section (`skip_gdocs`, `use_trash`, `root_folder_id`, optional own `client_id`/`client_secret`), so bisync arguments (golden test, D-024) do not change. Same-name files become a new blocked outcome handled like the delete guard.

**Tech Stack:** Go (daemon `cmd/cloudferry`, `internal/…`), bundled rclone 1.75.2, Wails v3 app with React/TS (`app/frontend`).

**Spec:** `docs/specs/10-google-drive.md`

## Global Constraints
- Data-safety invariants `docs/PRD.md` §4.1 unchanged; nothing deletes permanently; no `rclone dedupe`.
- Tests: fake rclone and temp dirs only. Never `icloud:`, `icloudphotos:`, `onedrive:` or any real Google remote.
- No new Go or npm dependency. `bisync` args golden test stays byte-identical.
- Remote name `cf-<pair>.drive`; provider name `gdrive`; label `Google Drive`; backend type `drive`; web URL `https://drive.google.com/`; bin `Google Drive bin`.
- Secrets (tokens, own client secret) never in argv, logs or API answers.
- Existing iCloud/OneDrive pairs: same remote, filters bytes, no check queued after upgrade.
- Checks per task: `gofmt -l .`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test ./...`; app: `cd app && CGO_ENABLED=0 go test -tags purego ./...`; frontend: the UI build and tests.
- Commits: Conventional Commits, scope from CLAUDE.md, body `Refs #10`.

## Review Focus
1. A user switches iCloud → Google Drive → iCloud before signing in: the iCloud pair resumes unchanged (existing switch rule) — pinned in Task 1.
2. A Google Doc in a synced folder: sync never downloads or deletes it, and a local file with the same base name plus `.docx` is not uploaded over it — pinned in Task 4 (Cloud tab refuses) and Task 2 (`skip_gdocs = true` is written).
3. Two same-name files where rclone exits 0: the folder still stops — pinned in Task 3.
4. Own key set before any sign-in exists: saved, used at the next sign-in, no crash — pinned in Task 5.
5. Sign-in with a different Google account: folders reset per D-068 because `root_folder_id` differs; missing root line → identity unknown, not "same account" — pinned in Task 2.

---

### Task 1: gdrive provider and choosing it  `backend`, not small
**Files:**
- Create: `internal/provider/gdrive/doc.go`, `internal/provider/gdrive/gdrive.go`
- Modify: `internal/provider/provider.go` (register), `cmd/cloudferry/onboarding.go:106`, `cmd/cloudferry/switchcloud.go:31` (accept `gdrive`; messages "icloud, onedrive or gdrive"), `cmd/cloudferry/loginerr.go` (`classifyBrowser`), `internal/engine/rclonecmd/classify.go` (auth patterns)
- Test: `internal/provider/provider_test.go`, existing onboarding/switch tests, `internal/engine/rclonecmd/classify_test.go`

**Interfaces:**
- Produces: `gdrive.New() *gdrive.Provider` implementing `provider.Provider`: `Name()="gdrive"`, `Label()="Google Drive"`, `AuthFlow()=provider.AuthBrowser`, `BackendType()="drive"`, `WebURL(string)="https://drive.google.com/"`, `SessionMaxAge()=0`, `AccountKey()="root_folder_id"`, `ExtraIgnores()=nil`, `Bin()="Google Drive bin"`, `DeleteArgs()=[]string{"--drive-use-trash=true"}`, `AuthHelp()` plain Google text.

- [x] Step 1: tests — `TestGdriveProvider` asserts every value above; onboarding/switch tests: `provider:"gdrive"` accepted (remote `cf-<pair>.drive`), unknown still 400; switching icloud→gdrive→icloud before sign-in restores the iCloud pair unchanged; classify: `invalid_grant`, `unauthorized_client`, `invalid_client` → `engine.AuthRequired`; `rateLimitExceeded`/`userRateLimitExceeded` → `Retryable`, not Fatal.
- [x] Step 2: run, expect FAIL (package missing).
- [x] Step 3: implement, embedding `rclone.Provider` as `onedrive` does.
- [x] Step 4: run the tests and the full checks, expect PASS.
- [x] Step 5: commit `feat(sync): add google drive as a cloud provider`.

### Task 2: Google sign-in answers, remote settings and account identity  `backend`, not small (auth)
**Files:**
- Modify: `cmd/cloudferry/login_browser.go` (`answerQuestions`, after-sign-in step), `cmd/cloudferry/account.go` if needed
- Test: `cmd/cloudferry/login_browser_test.go` (or the existing browser sign-in test file), fake rclone

**Interfaces:**
- Consumes: Task 1 provider.
- Produces: `func (req browserRequest) finishGdrive(ctx context.Context) error` — runs after a successful Google sign-in.

- [x] Step 1: tests (fake rclone answering the state sequence from the spec):
  - `config_shared_client_id` → answers `true` when the section has no `client_id`; if a `client_id` is set and the question still comes → error, nothing written.
  - `config_change_team_drive` → `false`.
  - after sign-in the section contains `skip_gdocs = true`, `use_trash = true`, and `root_folder_id = <id>` taken from a fake `-vv` line `'root_folder_id = 0AFakeRootId' - save this in the config to speed up startup`.
  - missing root line → no `root_folder_id`; `configAccount` returns "" (unknown) → D-068 reset path, never "same account".
  - two sign-ins with different root IDs → different `accountID("gdrive", …)` → folders reset (existing D-068 test pattern).
  - no secret or token in any recorded argv.
- [x] Step 2: run, expect FAIL.
- [x] Step 3: implement. Settings are written with `withPlainConfig` + `readSection`/`writeSection` (no argv). The root listing is `lsf --max-depth 1 -vv cf-<pair>.drive:`; scan stderr for the line with regexp `'root_folder_id = ([A-Za-z0-9_-]+)'`.
- [x] Step 4: run, expect PASS; full checks.
- [x] Step 5: commit `feat(sync): sign in to google drive and record the account`.

### Task 3: same-name files stop the folder  `backend`, not small (sync safety)
**Files:**
- Modify: `internal/engine/engine.go` (new outcome), `internal/engine/rclonecmd/classify.go` (signal + classify, also when exit is 0), `internal/engine/units/units.go` (`isBlockedOutcome`, `severity`), `internal/syncer/syncer.go` (default branch already covers blocked; check message)
- Test: `internal/engine/rclonecmd/classify_test.go`, `internal/engine/units/*_test.go`, `internal/engine/engine_test.go`

**Interfaces:**
- Produces: `engine.DuplicateNames` appended **after** `KeyMissing` (persisted names must not shift), name `"DuplicateNames"`; `rclonecmd.DuplicateNamesMessage(file string) string`.

- [x] Step 1: tests:
  - log line `Duplicate object found in source - ignoring` (any level, also `directory`, also `destination`) with exit 0 → `DuplicateNames`, message names the object from the JSON log's `object` field: `two items named "<name>" are in the same Google Drive folder; rename one there, then press Sync now. Nothing was deleted.`
  - with exit 0 and no such line → OK (unchanged).
  - delete guard / auth signals still win over duplicates (order: KeyMissing, Key, DeleteGuard, … Auth, Offline, then Duplicate before the generic cases).
  - units: a `DuplicateNames` folder is listed in `Blocked`, pair state `attention`, other folders keep running; automatic runs skip it; a user-started run retries it.
- [x] Step 2: run, expect FAIL.
- [x] Step 3: implement; `severity(DuplicateNames)` = same as `AccessCheckFailed`.
- [x] Step 4: run, expect PASS; full checks.
- [x] Step 5: commit `feat(engine): stop a folder that has two files with the same name`.

### Task 4: Google Docs in the Cloud tab  `backend`, not small
**Files:**
- Modify: `internal/engine/rclonecmd/listdirs.go` (`ListEntries` takes extra args), `cmd/cloudferry/cloudlist.go`, `cmd/cloudferry/cloudfiles.go`, `cmd/cloudferry/cloudwrite.go` (refuse), `api/types.go` (`CloudEntry.GoogleDoc bool json:"google_doc"`, `LockedGoogleDoc = "google_doc"`), `docs/API.md`
- Test: `cmd/cloudferry/cloudlist_fake_test.go`, cloud write tests

**Interfaces:**
- Consumes: Task 1 (`pr.Name()=="gdrive"`).
- Produces: `func (r *Runner) ListEntries(ctx context.Context, dest string, extra ...string) ([]Entry, error)`; for gdrive pairs the Cloud tab passes `--drive-skip-gdocs=false`.

- [x] Step 1: tests: gdrive listing with an entry `{"Name":"Plan.docx","Size":-1,"IsDir":false}` → `CloudEntry{Name:"Plan", GoogleDoc:true, Locked:"google_doc"}`; a normal file with size ≥ 0 unchanged; iCloud/OneDrive listings get no extra flag; open/download/rename/move/delete/upload-over on a Google Doc → 409 with `Google Docs, Sheets and Slides stay in Google Drive; open them there.`; sync listings (checks) do not pass `--drive-skip-gdocs=false`.
- [x] Step 2: run, expect FAIL.
- [x] Step 3: implement.
- [x] Step 4: run, expect PASS; full checks.
- [x] Step 5: commit `feat(api): show google docs in the cloud tab without syncing them`.

### Task 5: optional own Google key  `backend`, not small (auth)
**Files:**
- Create: `cmd/cloudferry/providerkey.go`
- Modify: daemon routes (where `POST /v1/pairs/{name}/provider` is routed), `api/types.go` (`Pair.OwnKey bool json:"own_key,omitempty"`, request type), api client, `app/internal/bridge/bridge.go` (`SetProviderKey`), `docs/API.md`; `go mod vendor` in `app/`
- Test: `cmd/cloudferry/providerkey_test.go`, bridge test if the pattern exists

**Interfaces:**
- Produces: `PUT /v1/pairs/{name}/provider-key {"client_id","client_secret"}` → 200 `Pair` (`signed_out:true`, `own_key`); both empty = remove. 400 if the pair is not gdrive or only one value given; same 409 rules as `SwitchProvider` (`hasWork`). Bridge `SetProviderKey(pair, clientID, clientSecret string) (Pair, error)`.

- [x] Step 1: tests: set key with no section yet → section created with both values, pair signed out, `own_key:true`; remove → values gone, `own_key:false`; secret never in argv, logs or any JSON answer; non-gdrive → 400; check running → 409; encrypted config handled (existing encrypt test helpers).
- [x] Step 2: run, expect FAIL.
- [x] Step 3: implement with `withPlainConfig` + section helpers; sign out through the existing sign-out path (D-053: nothing else removed).
- [x] Step 4: run, expect PASS; full checks incl. app tests.
- [x] Step 5: commit `feat(api): let users set their own google key`.

### Task 6: app UI  `frontend`, not small
**Files:**
- Modify: `app/frontend/src/cloud.ts` (provider list: `{ id: "gdrive", label: "Google Drive", how: "Sign in with Google in your web browser. Your own My Drive." }`), `api.ts`, `model.ts` (`own_key`, `google_doc`), `SignIn.tsx` ("Sign in with Google"), `SwitchCloud.tsx`, `Onboarding.tsx`, Settings Cloud section (own key form, Google only), Cloud tab (Google Docs: marked, only "Open in Google Drive"), needs-you copy for `DuplicateNames`, `real.ts`, `mock.ts` (gdrive pair + scenarios: setup, sign-in, own key, Google Doc in Cloud tab, duplicate stop)
- Test: existing `cloud.test.ts`, `view.test.ts` patterns

**Interfaces:**
- Consumes: Tasks 1, 4, 5 API shapes (`provider:"gdrive"`, `CloudEntry.google_doc`, `Pair.own_key`, `SetProviderKey`).

- [x] Step 1: tests: provider list has three entries; `authFlow` for gdrive is browser; Google Doc entries expose only the web action; own-key form hidden for non-gdrive and never shows a saved secret.
- [x] Step 2: run, expect FAIL.
- [x] Step 3: implement with impeccable, in the current UI world.
- [x] Step 4: UI build and tests PASS; check the mock scenarios.
- [x] Step 5: commit `feat(ui): google drive in setup, settings and the cloud tab`.

### Task 7: the own Google key is required  `backend`, not small
Spec: "Own Google key required (2026-12-28, D-077)".
**Files:** `cmd/cloudferry/login_browser.go`, `login_gdrive.go`, `login_daemon.go`, `login_cli.go`, `loginerr.go`, `providerkey.go`, `internal/engine/rclonecmd/classify.go` (rate-limit text), `app/internal/bridge/bridge.go` (`OpenGoogleKeyGuide`), `api/`, `docs/API.md`
- [x] Step 1: tests: sign-in without a key is refused before any rclone call, in the daemon and the CLI; the shared-key question never gets "true"; a key for a pair that is not the home pair; CLI asks, hides the secret, replaces with `--new-key`; a refused key names the key; values never in argv, logs or answers.
- [x] Step 2: run, expect FAIL.
- [x] Step 3: implement.
- [x] Step 4: run, expect PASS; full checks incl. app tests.
- [x] Step 5: commit `feat(sync): require the user's own google key`.

### Task 8: key step in the app  `frontend`, not small, design approved by Arkan first
**Files:** `app/frontend/src/Onboarding.tsx`, `SignIn.tsx`, `OwnKey.tsx`, `Settings.tsx`, `cloud.ts`, `mock.ts`, bindings
- [x] Step 1: tests: the key step comes first for a Google Drive pair without a key and for no other pair; texts no longer call the key optional.
- [x] Step 2: run, expect FAIL.
- [x] Step 3: implement with impeccable, in the current UI world.
- [x] Step 4: UI build and tests PASS; check the mock scenarios.
- [x] Step 5: commit `feat(ui): ask for the google key before signing in`.

### Finish
- `superpowers:requesting-code-review` on the whole branch, fix real issues once.
- Docs: `docs/API.md` (done in tasks), `docs/ARCHITECTURE.md` provider list, `docs/reports/M-1.1.md` addendum with the scratch-account check from the spec.
- Squash-merge `feat/google-drive` into `dev`, push, Task report.
