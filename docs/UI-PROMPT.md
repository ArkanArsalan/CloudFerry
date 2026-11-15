# Prompt: design the CloudFerry desktop app UI

Copy everything below the line into a UI generator (Claude, v0, Figma Make, etc.).

---

Design the desktop app UI for **CloudFerry**, a Linux app that keeps folders on a Fedora laptop in two-way sync with iCloud Drive. Tagline: "Carries your files between your cloud and your desktop, both ways."

## Who uses it
An iPhone user who works on a Fedora (GNOME) laptop. Apple has no iCloud app for Linux. They want their Documents, Pictures, etc. to sync both ways in the background without touching a terminal. They are not a sysadmin. Plain words only: never show "rclone", "bisync", "resync", "unit", "pair" or other technical terms in the UI.

## Technical frame
- React 18 + TypeScript, plain CSS (no UI framework, no Tailwind). It runs inside a Wails v3 webview (WebKitGTK), so no browser chrome, no routing library, no web fonts. Use `system-ui`.
- Window: about 720 px wide, 560–800 px tall, resizable. It must also work at 480 px wide.
- Look native on GNOME (libadwaita feel): rounded cards, soft borders, generous spacing, a header bar with the title and a few tabs, no heavy shadows.
- Light and dark mode through CSS variables and `prefers-color-scheme`. Status colors: green = synced, blue = syncing, amber = paused/offline/waiting, red = needs you.
- Accessible: real buttons, visible focus, labels on inputs, color never the only signal (always an icon or word too).
- Use mock data in a `mock.ts` so every screen and state can be viewed. Put a small hidden "state switcher" in dev mode to flip between states.

## How syncing works (what the UI must show)
- The user's **home folder** (`~`) is the Fedora side. In iCloud, CloudFerry uses **one dedicated folder** (default name **"Fedora Link"**). Nothing outside it is touched.
- The user switches on top-level folders of their home: `~/Documents` ↔ `iCloud Drive/Fedora Link/Documents`. Everything inside an "on" folder syncs. Visible files directly in `~` also sync with files directly in "Fedora Link".
- Folders that are "off" never leave the laptop. Hidden folders (`.something`) are never listed.
- A folder made on the iPhone inside "Fedora Link" appears on the laptop and is switched on automatically. A new folder made on the laptop is listed as "off" until the user switches it on.
- **Data safety is the core promise. The UI must make it visible:**
  - When the same file changed on both sides, **both versions are kept** (the older one is renamed, e.g. `notes.conflict1.txt`). This is a "conflict" the user can resolve later.
  - Deleted files go to **CloudFerry's trash** on the laptop (kept 30 days) and to iCloud's "Recently Deleted" in the cloud. Never say "deleted permanently".
  - If a sync would delete many files at once, the **delete guard** stops it and asks the user first. Nothing is deleted until they confirm.
  - Switching a folder on always shows a **preview** first (what will upload, download, and which files will be kept twice). Nothing happens until the user confirms.

## Screens

### 1. First run (onboarding), a step-by-step flow with a step indicator
1. **Welcome:** app name, tagline, one sentence on what it does, a big "Connect to iCloud" button.
2. **Sign in:** Apple ID (email) and password fields, "Sign in" button. Small note: "Your password is sent only to Apple and is not stored by CloudFerry." Error state: "Apple did not accept this password."
3. **Two-factor code:** 6-digit code input (one field per digit or one wide field), "Check your iPhone or other Apple device for the code." Error state for a wrong code, and a "Send again" link.
4. **Cloud folder:** text field prefilled with "Fedora Link". Explain: "CloudFerry only uses this folder in your iCloud Drive. Nothing else in your iCloud is touched."
5. **Choose folders:** a list of the folders directly in the home folder, each row with an icon, name, size (e.g. "4.2 GB") and a toggle. Pre-selected: Desktop, Documents, Pictures, Music, Videos, Downloads, Projects (when they exist). Others listed off. Show the total size of the selected folders and a short "You can change this any time" note.
6. **Preview:** per folder, counts of "Upload to iCloud", "Download to this computer", "Kept twice (both versions saved)", with an expandable list of file names (show at most 200, then "…and N more"). A warning variant: "Your iCloud could not tell whether some files are the same; CloudFerry will compare them by downloading them first. This can take a while."
7. **Start:** a single "Start syncing" button. Before it is pressed, nothing syncs.

### 2. Main screen (Status tab)
- **Top banner** with the overall state in one line, an icon and a color, plus the main actions "Sync now" and "Pause"/"Resume". States and example copy:
  - Up to date: "Everything is up to date. Last sync 2 minutes ago."
  - Syncing: "Syncing 12 files…" with an overall progress bar, current file name, direction arrow (↑ upload, ↓ download), speed and percent.
  - Pending: "3 changes waiting to sync."
  - Paused: "Paused. Changes are remembered and sync when you resume."
  - Offline: "Offline. CloudFerry will sync when you are back online."
  - Retrying: "Something went wrong. Trying again in 2 minutes." (show the reason in smaller text)
  - Keyring locked: "Unlock your keyring so CloudFerry can reach iCloud."
  - Sign-in expired: "Your iCloud sign-in expired." with a "Sign in again" button (opens the sign-in + 2FA steps as a dialog).
  - Needs you: "Documents needs you: 40 files would be deleted." with a "Review" button.
- **Folder list:** one row per home folder, with icon, name, size, state chip (Synced, Syncing, Waiting, Off, Needs you, Missing), and a toggle. Switching on opens the preview dialog. Switching off asks a confirmation ("Stop syncing Pictures? Your files stay on this computer and in iCloud.").
- **Recent activity:** the last ~10 events (↑ uploaded `report.pdf` · 1 min ago, ↓ downloaded, moved to trash, conflict, error), with a "Show all" link to the Activity tab.
- Footer actions: "Open folder", "Open iCloud in browser". Show "Signed in 3 days ago" in small text.

### 3. Delete guard panel (dialog or inline card)
"CloudFerry stopped a sync because 40 files in Documents would be deleted." Then "Nothing has been deleted." List the first 20 names, then "…and 20 more". Explain where deleted files would go (trash on this computer, Recently Deleted in iCloud). Buttons: "Review in Files", "Delete these files" (danger style, needs a second confirm), "Not now".

### 4. Activity tab
A full history list with paging ("Load more"), a filter by type (All, Uploads, Downloads, Deletes, Conflicts, Errors) and a search field for file names. Each row: icon, file path, short message, time.

### 5. Conflicts tab
One card per conflict: file path, then the two versions side by side ("This computer" vs "Other version"), each with size and modified time ("2.1 MB · today 14:02"). Buttons: "Keep this one", "Keep the other", "Keep both". Note under the buttons: "The version you don't keep goes to the trash." Empty state: "No conflicts. When a file changes in two places, both versions are kept and shown here."

### 6. Trash tab (or a section in Settings)
A list of trashed items grouped by date, with path, size, and a "Restore" button each. Note: "Items are removed after 30 days."

### 7. Settings tab
- Account: Apple ID, "Signed in 3 days ago", "Sign in again", "Disconnect".
- Cloud folder name (with a note that changing it re-checks everything first).
- Notifications on/off.
- Delete guard: "Ask before deleting more than 25% of a folder" (slider 1–99%).
- Trash: keep for 7 / 30 / 90 days / forever.
- Advanced (collapsed): config file path with "Open", "Keyring: encrypted" status.
- About: version, link to GitHub.

### 8. Other states
- Daemon not running: "CloudFerry is not running." with a "Start CloudFerry" button.
- Loading skeletons for lists.
- Empty states for every list.

## Tone of copy
Short, calm, specific. Always say what happened and what the user can do. When something is stopped for safety, say clearly that nothing was lost.

## Deliverables
1. The React + TypeScript components (one file per screen), `style.css` with the color tokens for light and dark, and `mock.ts`.
2. All the states above reachable through the mock data.
3. No real network calls. Put the data access behind one `api.ts` module with typed functions (`getStatus`, `syncNow`, `pause`, `resume`, `listFolders`, `previewFolder`, `applyFolder`, `folderOff`, `listConflicts`, `resolveConflict`, `listHistory`, `listTrash`, `restoreTrash`, `loginStart`, `loginContinue`, `confirmDeletes`), so it can later be wired to the real app.
