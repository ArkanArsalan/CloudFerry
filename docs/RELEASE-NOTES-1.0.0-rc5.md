# CloudFerry 1.0.0-rc5 (test release)

> **This is a test release.** It has been tested in a sandbox and with a small real iCloud folder. Large folders on real iCloud are still being tried. Start with a test folder and keep a backup of anything you cannot lose.

## Download and install

- **Fedora:** download the `.rpm` below, then in a terminal: `cd ~/Downloads && sudo dnf install ./cloudferry-*.rpm` (the Software app cannot open downloaded `.rpm` files on recent Fedora).
- **Ubuntu / Debian:** download the `.deb`, then `sudo apt install ./cloudferry_*.deb`. Install rclone 1.69+ from rclone.org first (the distribution's rclone is too old for iCloud). Less tested than Fedora.
- **Other:** the `.tar.gz` with `./install.sh` (for your user only).

Then open **CloudFerry** from your apps (Super, type "CloudFerry"). The background sync starts by itself at every login.

## Fixed in rc5

- **CloudFerry could hang on another mounted drive in your home folder** (for example an rclone mount of OneDrive or iCloud). It never synced such a folder, but it walked through it to show its size; when that mount stopped answering, the background service could not stop or restart and the app said "not running". Mounted drives are now recognised from the system's mount list alone and never looked into.

## Fixed in rc4

- **Start did nothing while the files directly in your home folder were synced.** With those files switched on, pressing Start on any folder (or the automatic start after a clean check) was refused as "already switched on". Fixed; covered by a new sandbox test.

## New in rc3

- **Starts by itself when the check is clean.** After a folder is checked against iCloud, its first sync starts without your Start when there is nothing to decide (only uploads and downloads). If a file would be replaced by a newer version, kept twice, or was only compared by size, it waits for you as before. Setting: `auto_start` (on by default).
- **Sign out of iCloud** (Settings → Account, or `cloudferry signout`). Syncing stops; every file and folder stays on both sides, and your folder choices stay. Sign in again to continue. With a different Apple ID each folder is checked again first.
- **Change the iCloud folder** (Settings → iCloud folder, or `cloudferry cloud-folder`): **Rename** it in iCloud (only when iCloud can do it in one step; safe if the computer turns off midway), or **Use another folder** (new or existing; the old one is left untouched, each folder is checked again).

## New in rc2

- `.rpm` and `.deb` packages, built and install-tested on clean Fedora and Ubuntu for every release.
- The background service starts at every login, right after installing. Opening the app starts it if it isn't running yet.

CloudFerry carries your files between iCloud Drive and your Fedora desktop, both ways. It is made of a background sync service with a `cloudferry` command, a desktop app with a tray icon, and a Nautilus extension.

Licensed under Apache-2.0. Not affiliated with Apple; iCloud is a trademark of Apple Inc.

## What it does

- **Home mode.** Your home folder is synced with one iCloud Drive folder (default `Fedora Link`, chosen at setup). Switch on top-level folders (Documents, Pictures, ...) and they sync in place: `~/Documents` with `Fedora Link/Documents`. Visible files directly in your home folder sync too. Hidden folders never do. Folders you do not switch on never leave your computer.
- **Folders from other devices.** A folder created in `Fedora Link` on another device appears in your home folder (at most 3 at a time automatically).
- **Background check first.** Every folder is compared with iCloud in the background before its first sync, with live progress and Cancel. It then waits for your Start. For folders over 5 GB a quick check runs on both sides first.
- **Newest version wins.** If a file changed on both sides, the newer one stays and the older one goes to CloudFerry's trash (restorable for 30 days). With equal times both are kept. `conflicts = "keep-both"` gives the old behaviour (both versions side by side).
- **Delete guard.** A sync that would delete more than 25% of a folder asks first. It never asks for fewer than 5 deletes, unless they would empty the folder.
- **Trash.** Everything a sync removes or replaces on your computer is kept 30 days and can be restored from the app or `cloudferry trash restore`.
- **New desktop app.** Status, activity, conflicts, trash and settings, plus a five-step setup with iCloud sign-in and 2FA inside the app. Tray icon.
- **Everyday tools.** Command line, systemd user service, Nautilus emblems and right-click menu.
- **Private by design.** CloudFerry keeps its own rclone configuration, encrypted, with the key in the GNOME keyring. It never touches your own rclone setup. No telemetry. It uses rclone's `iclouddrive` backend underneath (rclone 1.69 or newer).

## Known limits

- Fedora with GNOME only for now. iCloud only.
- Every synced file is downloaded in full. Download-on-click is planned for v2.0.
- Accounts with Advanced Data Protection are not supported by rclone.
- Apple's sign-in expires about every 30 days; the app asks you to sign in again.
- Changes from your iPhone arrive by polling (every 2 minutes by default).
- Testing against real iCloud accounts is still limited. Try a test folder first and keep a backup of anything you cannot lose.
- On GNOME the tray icon needs the AppIndicator extension.
