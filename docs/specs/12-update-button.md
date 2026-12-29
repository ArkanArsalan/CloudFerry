# #12 Update button (FR-48)

Status: approved by Arkan, 2026-12-29 (D-078).

## Intent
Today an update means finding the new file on GitHub and installing it in a terminal. With the button, the user sees that a new version exists, clicks once, and is soon back in the updated app.

## Goals
- An "Update" button appears only when a newer final release exists.
- One click: download, check, install, restart. A window shows the progress.
- If anything fails or the password is cancelled, the current version keeps running and the window says why.

Non-goals: updating without a click; offering pre-releases to users of a final version; updating the system or rclone on its own; package repositories; a signature beside the checksum. Anti-goals: a half-installed CloudFerry; a sync killed halfway; a changed setting after an update; a test copy that updates the real installation.

## Constraints
- `.deb`, `.rpm` and Arch packages are installed system-wide: the system asks for the password (`pkexec`).
- It works from the first version that has the button; that one is installed by hand.
- Files come only from the releases of `ArkanArsalan/CloudFerry` over HTTPS. The checksum finds broken downloads; it does not protect against a hacked GitHub account. That is the same trust as a manual download.

## Approaches
1. **The app downloads the release file and has the system's package manager install it.** Uses today's downloads; needs a password. **Chosen by Arkan (2026-12-28).**
2. Own package repositories: the usual Linux way, but one to set up, sign and maintain per package type.
3. Everyone moves to an install in the home folder: no password, but every package user must switch and may end up with two copies.

## Design
**Where.** In the desktop app (Go side, `app/internal/`), not in the daemon: the password window needs the user's desktop session, and the daemon restarts during the update.

**Finding a new version.** The app asks `api.github.com` for the releases of `ArkanArsalan/CloudFerry` shortly after the app starts and every 24 hours, plus "Check for updates" next to the version in Settings. The request carries no data about the user (User-Agent `CloudFerry`). A failed automatic check stays silent; a failed manual check says so. A final version (`1.2.0` or `v1.2.0`) is offered newer final versions only. A pre-release (`1.2.0-rc1`) is offered newer pre-releases and final versions; this is how the real update is tested before a release. Any other version (a build from source, such as `v1.2.0-5-gabc123`) never offers an update.

**How it was installed.** Decided from the path of the running app:

| Installed as | Recognised by | Install command |
|---|---|---|
| `.deb` | `dpkg` owns the app file | `pkexec apt-get install -y <file>` |
| `.rpm`, Fedora | `rpm` owns it, `dnf` exists | `pkexec dnf install -y <file>` |
| `.rpm`, openSUSE | `rpm` owns it, `zypper` exists | `pkexec zypper --non-interactive install --allow-unsigned-rpm <file>` |
| Arch | `pacman` owns it | `pkexec pacman -U --noconfirm <file>` |
| `.tar.gz` | `~/.local/bin/cloudferry-app` | `install.sh` from the unpacked file, no password |

The owning package must be called `cloudferry`. For anything else (the split COPR packages, no `pkexec`), the button opens the release page in the browser instead.

**Steps.** Download into a new private folder in the user's cache (0700), at most 200 MB. Compare with `SHA256SUMS` from the same release; no match, no install. Install without a shell. Then restart the service cleanly (`systemctl --user daemon-reload`, `restart`), so that the new version runs; the service also starts if it was stopped, as with every start of the app. Then the app starts again and shows its window. The download is deleted, also after a failure.

**Work in progress.** The restart would stop a sync, a first check, a transfer in the Cloud tab or an open sign-in. If one is running when the user clicks, the window says so and waits for it to finish before it installs. "Update now" skips the wait: a sync continues after the restart, a Cloud tab transfer has to be started again. While it waits, "Cancel" is possible.

**Results of the package managers.** apt prints a warning about a file it cannot read as `_apt`; that is not a failure. zypper can return 102, 103 or 106 after a successful install. After every install the version of the new `cloudferry` program is read: only the expected version counts as installed.

**Keeping settings.** `install.sh` calls `cloudferry service install`, which sets "start at login" back to on. An update must keep the user's choice, so the update path needs a way to refresh the service without that reset. `service install` also does not restart a running daemon; the update does that itself.

**What the user sees.**

```
Main page, at the top:
  CloudFerry 1.2.0 is available.   [What's new]  [Update]

After the click:
  Updating to CloudFerry 1.2.0
  ✓ Downloaded and checked
  ◌ Waiting for the current sync to finish   [Update now]   (only if busy)
  ◌ Installing…   (your computer may ask for your password)
  ○ Restarting
  Your files are safe. Syncing continues after the restart.
  [Cancel]        while downloading or waiting

Failure:
  The update was not installed. <reason>
  CloudFerry 1.1.0 is still running.
  [Try again]  [Open the download page]  [Close]

After the restart:
  CloudFerry was updated to 1.2.0.
```
"What's new" opens the release page. The tray menu gets "Update to 1.2.0…" while an update is available; it opens the app on this window. Existing look, light and dark.

If the install worked but the restart did not, the window says that the update is installed and asks the user to log out and in again; it does not say that the old version is still in place.

**Test copies.** `make app-dev` never contacts GitHub or runs an installer; it uses a built-in fake.

**Privacy text.** README "Privacy" gets a line: about once a day the app asks GitHub for the newest version; GitHub sees the computer's IP address, nothing else is sent.

## Tests
Fakes for the web server and every command; no test runs `pkexec` or a package manager. Version comparison; each install type and the fallback; wrong or missing checksum; too large or broken download; cancel; password refused (pkexec 126/127); package manager error and busy; restart failure; busy, waiting and "Update now"; installed version differs from the expected one; settings kept after a `.tar.gz` update; one update at a time. The real install steps are tried by Arkan in a virtual machine: install one pre-release by hand, publish a second one, click Update.

## Left to the builder
How the app starts itself again while it allows only one copy; names and file layout; progress reporting.
