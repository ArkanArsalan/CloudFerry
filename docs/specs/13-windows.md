# #13 CloudFerry for Windows (FR-49)

Status: approved by Arkan, 2026-12-30 (D-079).

## Intent
Anyone with a Windows PC can download one file from the release page and get the same syncing as on Linux, with the same rclone underneath.

## Goals
- 64-bit Windows 10 (1809 or later) and Windows 11, one `CloudFerry-Setup-<version>.exe`, no administrator password.
- The same clouds, screens, trash, conflict handling and safety rules (PRD §4.1, I1 to I8) as on Linux.
- Right-click actions in File Explorer. On Windows 11 they are under "Show more options".

Non-goals now: status icons on files (a later version), the Microsoft Store, ARM PCs, winget, a real Windows service, a paid signature. Anti-goals: a protection that silently does nothing on Windows; a sync that fights with OneDrive's own; an update that leaves half of two versions.

## Constraints
- Nobody has run CloudFerry on Windows yet: the code only compiles. Automated tests run on GitHub's Windows machines, so the branch is pushed. Arkan tries the real app on a PC or virtual machine before the public release.
- v1.1.0 is released before the Windows work lands on `dev`. Until then it lives on the branch `feat/windows`.
- Linux behaviour does not change.

## Approaches
**Background sync.** (1) A program of the user, started at login by the tray app. **Chosen.** No administrator rights, and it sees the user's files, network and passwords. (2) A Windows service: needs an administrator and runs outside the user's login. (3) A scheduled task: a logon trigger can need administrator rights, and it adds a second place to switch off.

**Installer.** (1) Inno Setup, per user. **Chosen.** One script, silent updates, uninstall entry. (2) MSI: made for administrators and heavier to build. (3) MSIX or the Store: must be signed, and it redirects the app's data folders. The Store stays possible later.

**File Explorer.** (1) Right-click entries in the user's registry. **Chosen by Arkan (version A).** (2) An add-on inside Explorer with status icons: later.

## Design

### Folders and connection
Program: `%LOCALAPPDATA%\Programs\CloudFerry`. Data: `%LOCALAPPDATA%\CloudFerry\{config,state,data,run}`. Absolute `XDG_*` variables are honoured as on Linux, so that tests and the test copy stay separate. App and daemon keep talking through the Unix socket, which Windows supports; the folder's permissions keep other users out. This replaces the named pipe of FR-36.

### Safety pieces that are missing today
| Piece | Today on Windows | Design |
|---|---|---|
| One sync per pair (I5) | always an error | `LockFileEx` on one byte far behind the text, so that the PID stays readable |
| One writer of the journal | no lock at all | the same lock |
| Stopping rclone | killed | Ctrl+Break to rclone's own process group in a hidden console, then kill after the usual time |
| Daemon dies | rclone runs on alone | a job object ends rclone with the daemon; the next sync recovers as after a power cut |
| Stale bisync lock | never removed | removed only if its process is gone or is not rclone |
| Is this a drive or a mount? | unknown | volume id of each folder; junctions and mounted drives are never entered |
| "Sync now" from the terminal | not possible | a named event of the daemon |
| Moving to the trash on another drive | error | copy, check, then remove, as on Linux |

If the gentle stop or the lock cannot be made to work, the work stops and Arkan decides.

### Sync folders
- Allowed: folders on a fixed local drive with NTFS or ReFS. Refused: network, removable and virtual drives, a drive's root, anything inside a folder that another cloud program manages.
- **OneDrive.** Refused, with the reason in the folder list: every folder inside a OneDrive folder, and the OneDrive folder itself. Desktop, Documents, Pictures, Music, Videos and Downloads are also refused when Windows keeps them somewhere else than directly in the home folder.
- Paths are compared without regard to capital letters. `C:\Users\A\docs` and `c:\users\a\Docs` are one folder.
- **Home folder.** Hidden and system entries, junctions and `AppData` are never offered, never synced and never switched on because the cloud has a folder of that name. Files such as `NTUSER.DAT`, `desktop.ini` and `Thumbs.db` are never synced.
- Watching a folder must not stop the user from renaming or deleting folders in it: one watch on the top folder instead of one per folder.

### File names
rclone shows characters that Windows forbids as lookalikes and turns them back for the cloud. Two cloud items whose names differ only in capital letters stop that folder with the message of FR-46 (d), before anything is overwritten. A file that another program keeps open is skipped and tried again. (Changed by D-084: a changed file that is held open keeps its whole folder waiting until it is closed.)

### Start at login
One entry `CloudFerry` in the user's `Run` key starts `cloudferry-app.exe --background`; the app starts the daemon without a window. The Settings switch writes and removes it. Switched off in Windows' own startup settings (`StartupApproved`) counts as off and is respected. "Quit" in the tray ends the app; syncing goes on, as on Linux. If the daemon ends unexpectedly the app starts it again, at most three times in ten minutes.

### Passwords and notifications
The key of the encrypted rclone config is kept in Windows Credential Manager. A missing key behaves as in FR-41. Notifications are normal Windows notifications.

### Right-click menu
Entries "CloudFerry" on files and folders (one selected item; not on the background of a folder, D-082), shown only inside synced folders: Sync now, Show conflict versions, Open in cloud, Pause or resume syncing. Written by the daemon in the user's registry when the synced folders change, and removed by the uninstaller. Unlike on Linux, "Show conflict versions" cannot be limited to files with conflicts; without one it opens the conflict page.

### Installer and updates
The installer carries the app, the daemon, rclone and Microsoft's small WebView2 installer, which runs only if WebView2 is missing. An update stops the daemon gently, waits for the app to close, replaces the files and starts the app. The Update button (FR-48) downloads this file, checks it against `SHA256SUMS`, runs it silently and checks the version after the restart; a mismatch says that the update was not installed. Waiting for running work stays as it is. Start-at-login, settings and sign-ins are kept.

Uninstalling removes the program, the `Run` entry and the menu. Synced files, settings and the trash stay; the uninstaller says where they are.

### Texts
Windows words where they differ: "Windows Credential Manager" for the keyring, "sign out of Windows" for log out, `C:\Users\…` paths, no `systemctl`. The screens stay the same.

### Publisher warning
The first version is not signed. README and release notes say that Windows warns about an unknown publisher and that Smart App Control may block the installer. A free signature through SignPath needs an application by Arkan and can be added later without a change for users.

## Tests
- On GitHub's Windows machines: the daemon's packages, the app's packages, the end-to-end and fault tests with the real rclone and a local folder as the cloud, never a real cloud. A test that needs a Unix shell script may be skipped by name; the tests of locks, journal, trash, delete guard, conflicts, folder rules and recovery may not.
- Release workflow: silent install, the versions of all three programs, daemon answers, silent update over it, uninstall, a file in a synced folder still there.
- By Arkan: `v1.2.0-rc1` on a PC or virtual machine, then `rc2` through the Update button.

## Left to the builder
Names, file layout, and how test fakes run on Windows.
