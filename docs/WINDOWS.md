# CloudFerry on Windows

CloudFerry 1.2.0 and later runs on 64-bit Windows 10 (version 1809 or later) and Windows 11. It syncs the same clouds, with the same rclone and the same safety rules, as on Linux. This page tells what is different.

**Try it on a folder you can afford to lose first, and keep a backup.**

## Install

1. Download `CloudFerry-Setup-<version>.exe` from the [latest release](https://github.com/ArkanArsalan/CloudFerry/releases/latest).
2. Open it. It installs for your user only and asks for no administrator password.
3. **Windows warns about an unknown publisher**, because the setup is not signed yet. If you downloaded it from the page above, choose **More info**, then **Run anyway**. Smart App Control, which is on in some Windows 11 installations, may block it with no way around. Do not switch Smart App Control off only for CloudFerry: on many PCs it cannot be switched on again.
4. To check the download first, compare the result of `Get-FileHash .\CloudFerry-Setup-<version>.exe` in PowerShell with the line in `SHA256SUMS` on the release page.

The setup contains everything, also rclone. If Microsoft's WebView2 is missing, it installs that too, which needs the internet. PCs with an ARM processor are not supported.

**Update:** the **Update** button in the app, or run the newer setup. It replaces all programs or none. An older version is never installed over a newer one.

**Uninstall:** Windows Settings → Apps → CloudFerry. Your synced files, the settings, the sign-ins and the trash stay; the last window says where.

## What is different from Linux

| | On Windows |
|---|---|
| Start | With your sign-in to Windows. The switch in Settings → Startup and the one in Windows' own startup list both count. "Quit" in the tray closes the app; syncing goes on. `cloudferry service stop` stops syncing too. |
| File Explorer | Right-click one file or folder inside a synced folder → **CloudFerry**. On Windows 11 it is under **Show more options**. There is no entry for several selected items or on the empty background of a folder, and there are no status icons on files yet. |
| Sign-in key | In Windows Credential Manager (entry "CloudFerry") instead of the keyring. |
| Command line | `%LOCALAPPDATA%\Programs\CloudFerry\cloudferry.exe` |
| Settings | `%LOCALAPPDATA%\CloudFerry\config` |
| History and logs | `%LOCALAPPDATA%\CloudFerry\state` (`app.log`, `daemon.log`) |
| Trash | `%LOCALAPPDATA%\CloudFerry\data\trash` |

## Which folders can sync

- Folders on a fixed drive inside the PC, with NTFS or ReFS. Network, USB and virtual drives are refused, and so is the root of a drive.
- **Folders that OneDrive or another cloud program manages are refused.** Windows often keeps Desktop, Documents and Pictures inside OneDrive. Then CloudFerry cannot sync them until you end that backup in OneDrive's settings. Two sync programs on one folder can destroy files.
- CloudFerry finds such folders through the list that Windows keeps, and looks for iCloud Drive and Dropbox itself. A program that registers nothing, such as Google Drive when it mirrors files, may not be recognised. **Do not switch on a folder that another program syncs.**
- Hidden and system items, `AppData`, and the hidden links in Documents (`My Music`, `My Pictures`, `My Videos`) are never synced.

## When a folder waits or stops

- **Names that differ only in capital letters** (`Report.txt` and `report.txt`) are one file for Windows. If the cloud has both, or the PC and the cloud spell a name differently, the folder stops and CloudFerry names both items. Give them different names, or the same spelling on both sides, and it goes on.
- **A file is open in another program.** If a file changed and a program keeps it locked, its whole folder waits until you close it. Outlook does this with its data files (`.pst`, `.ost`) the whole time it is open.
- **An update was interrupted.** After a power cut in the middle of an update nothing syncs until you run the setup again.

## Known limits

- **Names that look alike.** This is about folders with names that look the same but are not (two forms of `é`, or the Turkish `İ` beside `i`), or with two cloud items of exactly the same name.
  - If a name gets other capital letters while a sync is running, CloudFerry stops the sync. rclone does not wait for that stop. If rclone were faster, one of two versions of that file could be lost. It never was in our tests of a sync, which used local folders, not a real cloud.
  - On Google Drive, if you rename a file on the PC and the cloud changes it during the same sync, the version from before both changes is not in the trash. The newest one is kept.
- A folder that holds both `İ` and `i` versions of one name (`İ.txt` beside `i.txt`) cannot be set up until one of them is renamed.
- **After such a name clash while a folder is linked,** the older version can be in the trash although the link was stopped.
- A folder that lies above a synced folder cannot be renamed while CloudFerry runs.
- If you give a pair another name in the settings file, its trash and history stay under the old name, and files that you deleted while syncing was stopped come back.
- Short names (`LONGNA~1`) that somebody set by hand are not recognised.
- If you close the setup without "Start CloudFerry", syncing starts at your next sign-in or when you open the app.
- When an update from the app fails, the details are only in `%TEMP%\Setup Log <date>.txt`.

## Problems

- **The app says that CloudFerry is not running:** it starts the background program again by itself, at most three times in ten minutes. If it still does not run after that, choose **Quit** in the tray icon's menu and open CloudFerry from the Start menu. Opening it without quitting first only shows the window.
- **Logs:** see the table above. Remove personal file names before you share one.
