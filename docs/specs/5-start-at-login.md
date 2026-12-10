# #5 Start at login (FR-42, D-066)

## Goal
A Settings switch for starting the sync daemon (`cloudferry.service`, systemd user unit) at login. On by default. The tray app is not started at login. Not related to `auto_start` (D-052); everything here is named `start_at_login`.

## Design
- Choice: `<Dirs.State>/startup.json` `{"start_at_login": bool}` (atomic write, 0600). No file or a broken file = true (log a broken one).
- Applied by the daemon through `platform.ServiceManager` (new `SetEnabled(bool) error`, `IsEnabled() (bool, error)`, `Managed() bool`): `systemctl --user enable|disable cloudferry.service`, never `--now`. Applied once after the API is up, and on PUT.
- `Managed()`: `/proc/self/cgroup` has a last path element `cloudferry.service` (reader injectable). Not managed (test copy, `cloudferry run`): systemctl is never called.
- `packaging/nfpm/postinstall.sh`: replace `systemctl --global enable` with `--global disable`. Fix "Enable with…" comments (unit, spec file).
- `cloudferry service install` removes `startup.json` (choice back to on); `uninstall` leaves it.
- Linux only; the unsupported stub returns "not supported" (`GOOS=windows go vet` must pass).

## API
- `GET /v1/startup` → `{"start_at_login","enabled","managed","note"}`. `managed:false` → `enabled:false`, note "Applies when CloudFerry runs as the background service". `note` empty when systemd matches the choice.
- `PUT /v1/startup {"start_at_login": bool}` → same shape. Saved first, then applied; a systemctl failure is 200 with the error in `note`. Bad body 400; write failure 500.
- `api.Startup`, `api.StartupRequest`; bridge `GetStartup()`, `SetStartup(on)`.

## UI
Settings card "Startup": switch "Start CloudFerry when I log in", helper "Keeps your files syncing in the background after you sign in to your computer." States: loading, saving (disabled), failure (toast, switch reverts), muted `note`.

## Tests
Fake systemctl only: no file → enable; off survives restart; never `--now`; unmanaged → no call; failing PUT → 200 + note, saved; broken file → on; `service install` resets; cgroup v1/v2 and `is-enabled` parsing; route 200/400.

## Risks
A `.deb` upgrader has no daemon at the next login until the app is opened once. A user who disabled the service by hand gets it enabled once.
