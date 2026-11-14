# CloudFerry 1.0.0

CloudFerry carries your files between your cloud and your desktop, both ways. It is a two-way sync app for Fedora (iCloud Drive first), made of a sync daemon with a `cloudferry` command, a desktop app with tray icon, and a Nautilus extension.

Licensed under Apache-2.0.

## What it does

- Syncs a dedicated iCloud Drive folder (default `Fedora Link`) with a local folder (default `~/Fedora Link`), in both directions. Nothing outside it is touched.
- Home folders: switch on top-level folders of your home folder (Documents, Pictures, ...) and they sync in place with `Fedora Link/<name>`. Folders you do not switch on never leave the laptop.
- Safety first: a preview before the first link, a max-delete guard, conflict copies instead of overwrites, a journal, and a local trash (30 days) for anything sync removes.
- Desktop app (window and tray), systemd user service, Nautilus emblems, column and right-click actions.
- Installs from COPR as three packages: `cloudferry`, `cloudferry-app`, `cloudferry-nautilus`.

## New in 1.0.0

- Apache-2.0 license, offline-buildable source tarball with vendored dependencies, COPR packaging.
- `Fedora Link` default folder names and the home folders feature (`cloudferry folders home ...`, and a Home folders screen in the app).
- A new top-level folder that exists on one side only is switched on automatically; one that exists on both sides asks first.
- The delete guard no longer trips on fewer than 5 deletes.

## Known limits

- Download-on-click (placeholder files) is planned for v2.0. For now, synced folders hold full local copies.
- Testing against a real iCloud account is still pending. Use a throwaway folder first, and keep a backup of anything you cannot lose.
- iCloud only; other providers are future work.
- On GNOME the tray icon needs the AppIndicator extension.
- Target is Fedora 45 x86_64.
