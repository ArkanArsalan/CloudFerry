# CloudFerry

[![CI](https://github.com/ArkanArsalan/CloudFerry/actions/workflows/ci.yml/badge.svg)](https://github.com/ArkanArsalan/CloudFerry/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**Carries your files between iCloud Drive, OneDrive or Google Drive and your Linux or Windows PC, both ways.**

![CloudFerry status window](docs/screenshots/10-status-ok-light.png)

Apple has no iCloud app for Linux. CloudFerry keeps the folders you choose in your home folder (Documents, Pictures, ...) in step with iCloud Drive, in the background, and never loses a file quietly. It can use **OneDrive** (personal, work or school account; your own OneDrive, no SharePoint) or **Google Drive** (your own My Drive, no shared drives) instead: you pick one cloud at setup and can switch in Settings. Where this page says iCloud, the same holds for OneDrive and Google Drive unless noted.

> **Version 1.0.0** ([download](#download)). Works on Fedora, Ubuntu, Debian, Linux Mint, Arch, openSUSE and other current distributions; tested most on Fedora with GNOME. From version 1.2.0 on also on 64-bit Windows 10 and 11. Try it on a test folder first, and keep a backup of anything you cannot lose.

## What it does

- **Two-way sync.** Edit a file on your laptop and it shows up on your iPhone. Edit it on your iPhone and it shows up on your laptop.
- **You choose the folders.** Switch on the folders you want (Documents, Pictures, ...). Everything inside syncs, in place. Folders you leave off never leave your computer.
- **Checks first.** Before a folder syncs for the first time, CloudFerry compares it with iCloud in the background and shows you what would happen. Nothing moves until you press Start.
- **Safe by design.** Older versions go to a trash you can restore from. Big deletions are stopped and you are asked first.
- **Runs by itself.** Syncing starts when you log in. The desktop app shows the status, the activity and anything that needs you. A command line is there too.
- **Shows up in Files.** Small emblems on files and folders show if they are synced, and the right-click menu has CloudFerry actions (needs `nautilus-python`). On Windows the right-click menu has the actions; there are no emblems yet.

## How it works in detail

### The folder model

CloudFerry syncs your **home folder** with **one folder in iCloud Drive**. That cloud folder is called `Fedora Link` by default; you pick the name during setup.

```
  Fedora (your home folder)          iCloud Drive
  ~                           <-->   Fedora Link
  ├── Documents   (switched on) <-->   ├── Documents
  ├── Pictures    (switched on) <-->   ├── Pictures
  ├── Downloads   (off)                │
  ├── notes.txt   (visible file)<-->   ├── notes.txt
  └── .ssh        (hidden)             └── (never synced)
```

- Switch on a top-level folder of your home folder and everything inside it syncs both ways, in place: `~/Documents` is `Fedora Link/Documents`.
- Visible files lying directly in your home folder sync too.
- **Hidden folders (`.ssh`, `.config`, ...) never sync.**
- Nothing outside `Fedora Link` in iCloud is touched.
- A folder you create on another device in `Fedora Link` appears in your home folder (at most 3 at a time automatically, so a large cloud cannot flood your disk).

### The first check

When you switch a folder on, CloudFerry checks it against iCloud in the background and shows how many files would be uploaded, downloaded, replaced or left as they are. You can cancel at any time. **Every folder waits for your Start** after its check. For folders over 5 GB there is a quick check on both sides first, so you see the size before the full check.

### When the same file changed on both sides

The **newest version wins**: the file with the newer modification time replaces the other one. The older version is never lost: whichever side it was on, it goes to CloudFerry's trash on your computer, and you can get it back from the **Trash** tab or with `cloudferry trash restore`. If the two times are equal (within about 1 second), CloudFerry cannot tell which is newer and keeps both side by side. If you prefer the old behaviour for everything, set `conflicts = "keep-both"` in the settings file (`~/.config/cloudferry/config.toml`).

### Deletes, the trash and the delete guard

- A file removed or replaced on your computer *by a sync* goes to CloudFerry's trash first, and stays there 30 days. Restore it from the app (Trash) or with `cloudferry trash restore`.
- A file you delete yourself is deleted in iCloud too. iCloud keeps it in Recently Deleted for a while.
- **Delete guard:** if one sync would delete more than 25% of a folder, it stops and asks you first. It never asks for fewer than 5 deletes, unless they would empty the whole folder.

### What is never touched

- Folders you did not switch on, and hidden folders.
- Anything in iCloud outside your `Fedora Link` folder.
- Your own rclone setup. CloudFerry has a private one (see Privacy).

## Install

### Download

Go to the [**latest release**](https://github.com/ArkanArsalan/CloudFerry/releases/latest) and download the one file for your system:

| Your system | Download | Install it (in a terminal, in your Downloads folder) |
|---|---|---|
| **Fedora**, **openSUSE** Tumbleweed | `cloudferry-1.0.0-1.x86_64.rpm` | Fedora: `sudo dnf install ./cloudferry-*.rpm`<br>openSUSE: `sudo zypper install --allow-unsigned-rpm ./cloudferry-*.rpm` |
| **Ubuntu** 24.04+, **Debian** 12+, **Linux Mint** 22+, **Pop!_OS**, Zorin, elementary | `cloudferry_1.0.0_amd64.deb` | `sudo apt install ./cloudferry_*.deb` |
| **Arch**, **Manjaro**, EndeavourOS | `cloudferry-1.0.0-1-x86_64.pkg.tar.zst` | `sudo pacman -U ./cloudferry-*.pkg.tar.zst` |
| **Windows** 10 (1809 or later) and 11, 64-bit, from version 1.2.0 on | `CloudFerry-Setup-1.2.0.exe` | Open it. Windows warns about an unknown publisher, because the file is not signed yet: read [CloudFerry on Windows](docs/WINDOWS.md) first. |
| **Any other distribution**, or no admin rights | `cloudferry-1.0.0-linux-x86_64.tar.gz` | `tar -xzf cloudferry-*.tar.gz && cd cloudferry-*/ && ./install.sh` (installs for your user only, no sudo) |

Then open **CloudFerry** from your app menu (press **Super** and type "CloudFerry") and follow the [First start](#first-start).

**On Windows** some things differ: which folders can sync, where settings and logs are, and a few limits. They are in [docs/WINDOWS.md](docs/WINDOWS.md). The notes below are about Linux.

**Good to know**

- **Everything is included.** Each download carries the tested version of [rclone](https://rclone.org) that CloudFerry uses for iCloud, so you do not install rclone yourself (the one in Ubuntu and Debian is too old for iCloud anyway). The packages pull in the rest (GTK 4 and WebKitGTK 6.0) by themselves. The `.tar.gz` checks for them and prints the exact install command if one is missing (`./install.sh --deps` runs it for you).
- **Computer:** 64-bit Intel or AMD (x86_64), a current distribution with GTK 4 and WebKitGTK 6.0, and systemd. Older systems such as Ubuntu 22.04 or Debian 11 do not have WebKitGTK 6.0.
- **Starts by itself.** The background sync service and the tray icon start every time you log in; Settings → Startup turns this off. Right after installing, opening the app starts it for you.
- **Desktop:** made for GNOME. On other desktops the app and syncing work the same; the emblems in the file manager need GNOME Files (Nautilus) with `nautilus-python` (Fedora), `python3-nautilus` (Ubuntu, Debian, openSUSE) or `python-nautilus` (Arch). On GNOME the tray icon needs the AppIndicator extension.
- **Double-click does not work?** Software centers often refuse downloaded packages ("could not load the .rpm file"). The file is fine: use the command in the table.
- **Check the download (optional):** download `SHA256SUMS` from the same release and run `sha256sum -c SHA256SUMS --ignore-missing` in the folder.
- **Update:** when a newer release is out, the app offers it at the top of the Status page; **Check for updates** in Settings → About looks right away. **Update** installs it: CloudFerry downloads the file, checks it against `SHA256SUMS`, installs it (a package asks for your password, the `.tar.gz` does not) and starts again. Your settings and synced folders stay. Where the app cannot install it itself, it offers the download page, and installing the newer file by hand still works. From version 1.1.0 on; a copy built from source does not update itself.
- **Remove:** `sudo dnf remove cloudferry`, `sudo zypper remove cloudferry`, `sudo apt remove cloudferry`, `sudo pacman -R cloudferry`, or `./uninstall.sh` from the unpacked `.tar.gz`. Your files, settings and CloudFerry's trash stay.

### From COPR (coming soon)

> Not published yet. `<fas-user>` will be replaced with the owner of the COPR project when it is.

```
sudo dnf copr enable <fas-user>/cloudferry
sudo dnf install cloudferry cloudferry-app cloudferry-nautilus
systemctl --user enable --now cloudferry.service
```

### From source (one command)

Requirements: a distribution with GTK 4 and WebKitGTK 6.0, `rclone` 1.69 or newer (from [rclone.org](https://rclone.org/install/) if your distribution's is older), and to build: Go and Node.js with npm. `nautilus-python` is optional (emblems and right-click menu).

```
git clone https://github.com/ArkanArsalan/CloudFerry.git
cd CloudFerry
scripts/install.sh            # or: make install
```

The script needs no sudo. If something is missing it prints the exact install command for your distribution (dnf, apt, pacman or zypper) (or run it with `--deps` to let it run that line, after showing it). It builds CloudFerry, installs it into `~/.local/bin` and your app menu, and starts the background service. More options and manual steps: [docs/INSTALL.md](docs/INSTALL.md).

## First start

1. Open **CloudFerry** from the app menu.
2. **Welcome**, then choose your cloud (iCloud Drive, OneDrive or Google Drive) and the cloud folder name (the default `Fedora Link` is fine).
3. **Sign in**. iCloud: your Apple ID and password, then the code Apple sends to your devices. OneDrive and Google Drive: **Sign in with Microsoft** or **Sign in with Google** in your web browser (CloudFerry never sees the password).
4. **Choose folders**: switch on the home folders you want to sync. Nothing moves yet.
5. Each folder is checked against iCloud. Read the summary and press **Start**. The first sync begins.

Start with a small folder you can afford to experiment with.

## Everyday use

- **Status:** the main page and the tray icon say whether everything is up to date, syncing, paused or needs you.
- **Sync now:** do not wait for the next automatic check (every 2 minutes).
- **Pause / resume:** stops syncing; your changes are still noticed and sent later.
- **Folders on/off:** switching a folder off stops syncing it. Both copies stay as they are.
- **First sync of a folder:** switching a folder on first checks it against iCloud in the background. If there is nothing to decide (only uploads and downloads), it starts by itself. If a file would be replaced by a newer version or kept twice, it waits for your **Start** (setting `auto_start`).
- **Sign out:** Settings → Account → **Sign out**. Syncing stops; every file and folder stays on this computer and in iCloud, and your folder choices are kept. **Sign in** continues where it stopped. (A different Apple ID checks every folder again first.)
- **Change the iCloud folder:** Settings → iCloud folder. **Rename…** renames it in iCloud with your files inside (only when iCloud can do that in one step). **Use another folder…** switches to a new or existing folder; the old one stays in iCloud untouched and each folder is checked again.
- **Conflicts:** lists only the ties, files kept twice because the times were equal. A file where the newest version replaced the older one shows in Activity and in the history (`cloudferry log`); the older version is in the Trash tab.
- **Trash:** list what sync removed, restore a file, or empty the trash.
- **Settings:** shows your sign-in age, the cloud folder, the delete guard and trash settings. The rest (check interval, `conflicts = "keep-both"`) lives in the settings file `~/.config/cloudferry/config.toml`; see `packaging/config.example.toml`.

## Command line

The app and the command line talk to the same background service.

| Command | What it does |
|---|---|
| `cloudferry status` | State of every pair |
| `cloudferry sync` | Sync now |
| `cloudferry pause <pair>` / `resume <pair>` | Pause or resume |
| `cloudferry folders home <pair>` | List home folders and which ones sync |
| `cloudferry folders home on <pair> Documents` | Switch a folder on (`off` to stop) |
| `cloudferry log` | What was synced, deleted, in conflict or failed |
| `cloudferry trash list` / `restore` / `empty` | Work with the local trash |
| `cloudferry login <pair>` | Sign in to the cloud again |
| `cloudferry signout <pair>` | Sign out of the cloud (files stay) |
| `cloudferry cloud-folder rename <pair> "New name"` / `switch` | Rename the iCloud folder, or use another one |
| `cloudferry auth status` | Sign-in state and age |
| `cloudferry service install` / `uninstall` | Background service (systemd user) |
| `cloudferry integration install` / `uninstall` | Nautilus extension |

`cloudferry help` lists everything; `cloudferry <command> --help` has the details.

## Safety promises

These are tested and are not switched off by any setting. On Windows, rules 1 and 2 have rare exceptions in folders with names that look alike: see [its known limits](docs/WINDOWS.md#known-limits).

1. A file is never silently lost. When a file changed on both sides, the older version is kept in the trash (or beside it, with `keep-both`).
2. Everything a sync removes or overwrites on your computer goes to the trash first (30 days).
3. A sync that would delete a lot asks you first (delete guard).
4. A sign-in problem, a network error or an unreadable listing is never read as "the other side is empty", so it can never delete your files.
5. CloudFerry never starts a first sync by itself. Every folder waits for your Start.
6. At most one sync runs per folder at a time.
7. Changes made while the app was off, offline or crashed are noticed and sent later.
8. CloudFerry deletes nothing outside the folders you switched on and its own state and trash folders.

## Limits and known issues

- Made for GNOME first; on Windows see [its own limits](docs/WINDOWS.md#known-limits). One cloud at a time.
- OneDrive refuses some names (for example `CON`, `desktop.ini`, `~$...`); they are not synced. OneDrive for work or school may rewrite Office files on upload.
- Google Docs, Sheets and Slides stay in Google Drive: they are not synced, and the Cloud tab only offers to open Google Drive.
- Google Drive allows two files with the same name in one folder. CloudFerry stops that folder until you rename one.
- Google Drive needs your own free Google key (a client ID and secret). Setup asks for it once and links to [rclone's guide](https://rclone.org/drive/#making-your-own-client-id).
- **Every synced file is downloaded in full.** Download-on-click is planned for v2.0. Mind your disk space.
- **Advanced Data Protection** accounts are not supported (rclone's iCloud backend cannot read them).
- Apple's sign-in expires about every 30 days. CloudFerry notices and asks you to sign in again.
- Changes made on your iPhone arrive by polling, so allow a couple of minutes.
- Apple has no public API for this. It can change or break without notice.
- The tray icon needs the AppIndicator extension on GNOME.

## Uninstall

On Windows: Settings → Apps → CloudFerry. On Linux:

```
./uninstall.sh                # in the unpacked download folder
scripts/uninstall.sh          # or, in a source checkout: make uninstall
```

It stops the service and removes the programs, menu entry and Nautilus extension. **Your synced files, settings and trash stay.** Add `--purge-settings` to also delete settings and the trash (it asks first; your synced folders are never deleted). If you installed the RPM, see [docs/INSTALL.md](docs/INSTALL.md#uninstall).

## Troubleshooting

- **Sign-in fails with 503 or "Apple is busy":** Apple is rate-limiting you. Wait about 30 minutes and try once, not many times.
- **"Sign in again":** the Apple session expired (about every 30 days). Open the app and sign in; your folders keep their settings. Or run `cloudferry login <pair>`.
- **Nothing syncs, the app says the service is not running:** run `systemctl --user status cloudferry`, and `systemctl --user restart cloudferry`.
- **Logs:** `journalctl --user -u cloudferry -n 50`. Raw errors and details are only here, never in notifications. Remove personal file names before you share a log.
- **Sync stopped with "too many deletes":** the delete guard. Look at what is going to be deleted, then allow it in the app or run `cloudferry sync --confirm-deletes`.
- **No emblems in Files:** install `nautilus-python`, run `cloudferry integration install`, then `nautilus -q`.

## Privacy

- **No telemetry.** CloudFerry sends nothing about you or your files anywhere.
- **Update check.** The app asks GitHub for the newest version shortly after it starts, about once a day while it runs, and when you press **Check for updates**. GitHub sees the computer's IP address, nothing else is sent.
- Your Apple ID password goes only to Apple's servers. CloudFerry does not store it; only the session that Apple returns is kept.
- CloudFerry keeps its own rclone configuration, encrypted, in `~/.config/cloudferry/`. The key is in the GNOME keyring (login keyring, entry "CloudFerry"). It never reads or writes your own rclone config.
- On Windows the key is in Windows Credential Manager, and everything else is in `%LOCALAPPDATA%\CloudFerry`.
- Settings: `~/.config/cloudferry/`. State and history: `~/.local/state/cloudferry/`. Trash: `~/.local/share/cloudferry/trash/`.
- Your files go to the cloud you chose (iCloud, OneDrive or Google Drive) and nowhere else. This tool uses rclone's `iclouddrive`, `onedrive` and `drive` backends.

## Contributing, building and tests

Pull requests are welcome; see [CONTRIBUTING.md](CONTRIBUTING.md). The design is in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) and the requirements in [docs/PRD.md](docs/PRD.md).

```
make build        # bin/cloudferry
make app          # the desktop app (needs: make app-deps)
make test         # unit tests (no cloud account needed)
make selftest     # sandboxed end-to-end run: fake HOME, a local folder plays iCloud
make lint         # gofmt and go vet
```

Tests never use a real cloud account. Security issues: [SECURITY.md](SECURITY.md).

## License

Apache-2.0, see [LICENSE](LICENSE). CloudFerry is not affiliated with, endorsed by or sponsored by Apple. iCloud is a trademark of Apple Inc.; OneDrive is a trademark of Microsoft Corporation and Google Drive is a trademark of Google LLC; neither endorses CloudFerry. CloudFerry uses [rclone](https://rclone.org) (MIT license) to talk to iCloud.
