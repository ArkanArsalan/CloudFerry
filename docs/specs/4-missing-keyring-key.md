# Spec #4: recover when the keyring key of the rclone config is missing

Issue: https://github.com/ArkanArsalan/CloudFerry/issues/4 · Decision: D-064 · FR-41 · Ships in v1.0.1
Agreed with Arkan on 2026-12-05 (architect proposal plus Arkan's answers).

## Problem

In own-config mode, CloudFerry encrypts `~/.config/cloudferry/rclone.conf`. The key lives in the Secret Service under `application=cloudferry kind=rclone-config-key` (`rclonecmd.KeyName`, `internal/platform/linux/secrets_linux.go` `attrs`). rclone reads it through `--password-command "<cloudferry> internal rclone-config-pass"`.

When the key is **missing** while the keyring works:
- every sync ends as `KeyUnavailable` (state `backoff`, retried every 30 min) with a "unlock your keyring" message that cannot help;
- sign-in (`cmd_login.go` `editConfig`) and sign-out (`signout.go` `signOutConfig`) first run `Crypt.Remove`, which needs the key, so both fail forever.

**Likely root cause (not proven):** every CloudFerry instance on a desktop shares the one keyring entry. `scripts/uninstall.sh --purge-settings` runs `secret-tool clear application cloudferry kind rclone-config-key`; run from a sandbox HOME (as when the script was tested on 2026-11-17), it clears the real install's key. Ruled out: `make app-dev` (starts its daemon with `env -i`, no D-Bus), `selftest.sh` (not own-config mode), `selftest-features.sh` (no bus), Go tests (fake store).

## Design

### A. Key check: `rclonecmd.CheckKey(ctx, store, name) KeyStatus`
Returns `KeyOK`, `KeyMissing`, `KeyLocked` or `KeyError`.
- `KeyMissing` only if all three hold: (1) the key lookup says not found; (2) a probe secret (`keyring-probe`) can be written and read back with the same value; (3) a second key lookup still says not found.
- `ErrSecretsUnavailable`, a failed probe write or read-back, or any other error gives `KeyLocked` or `KeyError`, **never** `KeyMissing`. (A dismissed unlock prompt can look like "not found" to `secret-tool`; the probe guards against that.)

### B. Classification and state
- `rcloneConfigPass` (`cmd/cloudferry/keyring.go`): on not found, runs `CheckKey`. On `KeyMissing` it prints a fixed marker on stderr: `cloudferry: rclone config key missing (keyring works)`. Otherwise it prints today's text.
- `internal/engine/rclonecmd/classify.go`: a new signal for that marker, checked **before** the existing key signal, maps to a new outcome `engine.KeyMissing`. It is appended to the enum and `outcomeNames`, with message `KeyMissingMessage`:
  > CloudFerry's saved sign-in can no longer be opened because its key was removed from your keyring. Sign in again to continue. Nothing was changed or deleted.
- `internal/syncer/syncer.go` and `cmd/cloudferry/cmd_sync.go`: `KeyMissing` maps to the existing `StateAuthRequired` with the outcome's reason, with no backoff retries. This reuses the needs-you state, the one-time "auth" desktop notification (`notify.go` fires on a change of kind) and the app's **Sign in** button.
- `describeOutcome` (`cmd/cloudferry/app.go`): add the `KeyMissing` case.
- `KeyUnavailable` (locked keyring) is unchanged: same message, waits and retries.
- `cloudferry keyring status` uses `CheckKey`. When the key is missing it prints: `key: missing although the keyring works; sign in again`.

### C. Recovery in sign-in and sign-out
In `editConfig` and `signOutConfig`, when `Crypt.Remove` fails:
1. Run `CheckKey`. Only on `KeyMissing`, call `setAsideUnreadable(path) (string, error)`.
2. `setAsideUnreadable` renames with `os.Rename` to `rclone.conf.unreadable-<UTC timestamp>`, format `20061102T150405Z`, in the same directory. It fails if the target exists. Nothing is deleted. The set-aside path is logged (log only; the app does not show it).
3. **Sign-in** continues with no config: `upsertRemote` creates it, and `Ensure` makes a new per-config key (D) and encrypts.
4. **Sign-out** succeeds and says plainly: *"Your saved sign-in could not be opened, so it was put aside. You are signed out."*
5. On `KeyLocked`, `KeyError` or a failed rename: return today's error and leave the file untouched.

### D. One key per config file
- Key name: `rclonecmd.KeyNameFor(cfgPath)` = `"rclone-config-key-" + first 16 hex chars of sha256(filepath.Clean(absolute path))`.
- The password command gets `--rclone-config <path>`. `rcloneConfigPass` reads the per-config name first, then the old `rclone-config-key`.
- `Ensure` on a plain config only reads or creates the per-config name. It never reuses the old shared entry.
- **Migration** at daemon start (`ensureEncrypted`): if the config is encrypted, the per-config entry is not found and the old entry is found, copy the old value to the new name (Set, then read back). **Never delete the old entry**: another install may still use it.
- Old encrypted configs and old password-command strings keep working through the fallback.
- `scripts/uninstall.sh --purge-settings` clears only the entry for `$CONF/cloudferry/rclone.conf`, using the same hash (`sha256sum`, no trailing newline). It never clears the old shared entry; it prints how to remove that one by hand.

### E. Retention of set-aside files (Arkan: delete after 30 days)
The hourly purge loop (`cmd_run.go`, next to `purgeTrashes`) removes `rclone.conf.unreadable-<timestamp>` files in the CloudFerry config directory once the timestamp **in the name** is more than 30 days old.
- Only regular files whose name matches the exact pattern and parses as a timestamp are removed.
- Files with any other name, or a timestamp in the future or not parseable, are left alone.
- Each removal is logged.

## Safety (PRD §4.1)
- A missing or locked key still stops syncing and is never read as an empty side.
- A config is renamed, never deleted, at the moment of recovery. Only CloudFerry's own set-aside copies are removed, 30 days later (E).
- Nothing in the synced folders or in iCloud is touched.

## API (docs/API.md)
- New `last_result` / outcome value `KeyMissing`, which comes with state `auth-required` and the reason above.
- The note on the locked keyring stays; add a note for the missing key.

## Tests (written first by qa; fakes only: test secrets store, `SecretTool.Run` stubs, script password command or stubbed Crypt, temp dirs; never the real keyring or a real remote)
1. `CheckKey` returns `KeyMissing` only when the probe works. It returns `KeyLocked` when the lookup says unavailable, when the probe Set fails, and when the probe is written but cannot be read back.
2. classify: stderr with the marker gives `KeyMissing`; "secret not found" without the marker gives `KeyUnavailable`; a locked text gives `KeyUnavailable`.
3. syncer: `KeyMissing` gives state `auth-required` with the new reason and no backoff. The notifier sends one "auth" notification and does not repeat it on the next result.
4. `editConfig` with the key really missing: the config is renamed to `.unreadable-<ts>` with its bytes unchanged, then a new config is written and encrypted under the per-config key name.
5. `editConfig` and `signOutConfig` with a locked keyring or another error: they return an error, the file is untouched and nothing is renamed.
6. `signOutConfig` with the key missing: success with the plain message, and the old file is set aside, not deleted. If the rename target exists: an error, and both files are unchanged.
7. Migration: an encrypted config with only the old entry is readable (password-command fallback). After `ensureEncrypted` both entries exist and the old one was not deleted. `Ensure` on a plain config never uses the old key.
8. uninstall hash: the shell hash of a fixed path equals `KeyNameFor`. The test is skipped if `sha256sum` is missing.
9. Retention: a set-aside file 31 days old is removed; a 29-day-old one, one with a bad or future timestamp, and `rclone.conf` itself are kept.

## As built (2026-12-05)
Small choices made while building, within the spec (told to Arkan):
- The plain sign-out message is kept in memory only. It replaces the signed-out reason until the next sign-in; after a daemon restart the normal signed-out reason shows. `cloudferry signout` prints it.
- The 30-day purge runs only in own-config mode, and only for files next to `rclone.conf` named `rclone.conf.unreadable-<timestamp>`. A file set aside by hand without a timestamp is never removed.
- Recovery (set-aside and the `KeyMissing` marker) needs both the per-config name and the old shared name to be missing, so an upgraded install with only the old key is never set aside (test `TestOldSharedKeyOnlyNeverSetsAside`).
- `cloudferry keyring status` shows the key state only (OK, missing, locked), without the raw keyring error text.
- The probe secret `keyring-probe` stays in the keyring after a check; it holds a random value and nothing reads it.
- Not tested against a real Secret Service (fakes only), e.g. a dismissed unlock prompt.
