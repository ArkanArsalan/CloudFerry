# CloudFerry 1.0.0

CloudFerry carries your files between iCloud Drive and your Linux desktop, both ways. It is made of a background sync service with a `cloudferry` command, a desktop app with a tray icon, and a Nautilus extension.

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
- **Private by design.** CloudFerry keeps its own rclone configuration, encrypted, with the key in the GNOME keyring. It never touches your own rclone setup. No telemetry. It uses rclone's `iclouddrive` backend underneath; the tested rclone 1.75.2 comes inside every download.

## Install

Download one file below and install it (full steps in the [README](https://github.com/ArkanArsalan/CloudFerry#download)):

| System | File | Command |
|---|---|---|
| Fedora, openSUSE Tumbleweed | `.rpm` | `sudo dnf install ./cloudferry-*.rpm` (openSUSE: `sudo zypper install --allow-unsigned-rpm ./cloudferry-*.rpm`) |
| Ubuntu 24.04+, Debian 12+, Linux Mint 22+, Pop!_OS | `.deb` | `sudo apt install ./cloudferry_*.deb` |
| Arch, Manjaro, EndeavourOS | `.pkg.tar.zst` | `sudo pacman -U ./cloudferry-*.pkg.tar.zst` |
| Any other distribution, no sudo | `.tar.gz` | `tar -xzf cloudferry-*.tar.gz && cd cloudferry-*/ && ./install.sh` |

No separate rclone install is needed. Needs x86_64, GTK 4 and WebKitGTK 6.0, and systemd.

## Known limits

- iCloud only. Tested most on Fedora with GNOME; the packages for other distributions are install-tested in clean containers. x86_64 only.
- Every synced file is downloaded in full. Download-on-click is planned for v2.0.
- Accounts with Advanced Data Protection are not supported by rclone.
- Apple's sign-in expires about every 30 days; the app asks you to sign in again.
- Changes from your iPhone arrive by polling (every 2 minutes by default).
- Testing against real iCloud accounts is still limited. Try a test folder first and keep a backup of anything you cannot lose.
- On GNOME the tray icon needs the AppIndicator extension.
