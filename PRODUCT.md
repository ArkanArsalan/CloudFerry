# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

The UI is a React/TypeScript web app (Vite, plain CSS) that runs inside a Wails v3 webview (WebKitGTK) and ships as a Linux desktop app. It is meant to run on Fedora, Ubuntu and other Linux distributions, not only Fedora. It is web design language in a desktop window, not a native toolkit UI.

## Stack

Existing codebase: Go backend/daemon (`cloudferry`), Wails v3 shell in `app/`, React + TypeScript frontend in `app/frontend/src`, plain CSS (`style.css`), one bundled type family (Overpass + Overpass Mono via @fontsource, no CDN), no routing library, no UI framework. A mock layer (`mock.ts`) and a dev state switcher exist.

## Users

An iPhone user who works on a Linux desktop or laptop. Apple has no iCloud app for Linux. They want Documents, Pictures and similar folders to stay in step with iCloud Drive in the background. They are comfortable with a terminal during setup but are not sysadmins, and expect sync to be invisible afterwards.

## Product Purpose

CloudFerry carries files between iCloud Drive and the Linux desktop, both ways, and never loses a file quietly. The desktop app shows sync status, activity and anything that needs the user. Success means the user forgets it is running, and trusts it when it does ask for attention.

## Positioning

Two-way iCloud sync on Linux with data safety as the core promise: conflicts keep both versions, deletes go to a restorable trash, mass deletes are stopped by a delete guard, and a first sync always shows a preview before anything moves.

## Operating Context

- The Linux home folder is the local side. iCloud uses one dedicated folder (default name "Fedora Link"). Nothing outside it is touched.
- The user switches on top-level home folders. Everything inside an "on" folder syncs. Folders left "off" never leave the computer. Hidden folders are never listed.
- A folder created on the iPhone appears locally and is switched on automatically. A new local folder is listed as "off" until switched on.
- A background service starts at login. The app window, a tray icon, a CLI and file-manager emblems and right-click actions (Nautilus, via nautilus-python) are the other surfaces.
- Window about 720 px wide, 560 to 800 px tall, resizable, and must work at 480 px wide.

## Capabilities and Constraints

- Sign-in with Apple ID including 2FA; login expires after about 30 days and sync pauses (never treats "cannot log in" as "cloud is empty").
- States to show: synced, syncing, paused/offline/waiting, needs you.
- Screens: welcome and sign-in, choose folders, preview, progress, status, activity, conflicts, trash, delete guard, settings.
- Users never see technical terms such as rclone, bisync, resync, unit or pair. Plain words only.
- Never say "deleted permanently". Deleted files go to CloudFerry's trash (kept 30 days) and iCloud's Recently Deleted.
- Every synced file is fully downloaded (no on-demand files yet). iCloud Photos and Advanced Data Protection accounts are unsupported.
- Currently tested only on Fedora with GNOME. Other distros are an intended target and not yet verified (open decision: which are supported at release).

## Brand Commitments

- Name: CloudFerry. Tagline: "Carries your files between your cloud and your desktop, both ways."
- Voice: plain, calm, reassuring about data safety.
- Light and dark mode via CSS variables and `prefers-color-scheme`.
- Status colors: green synced, blue syncing, amber paused/offline/waiting, red needs you.
- Has its own identity, "The Ferry Timetable" (Arkan 2026-11-25 replaced the earlier libadwaita look as too generic): harbour-navy rail, signage-plate corners, a route line between This computer and iCloud Drive. Calm and flat, no heavy shadows; must look right on GNOME, Ubuntu and other desktops.

## Evidence on Hand

Real product screens exist in `docs/screenshots/` (welcome, 2FA, choose folders, preview, progress, status in light and dark, needs-you, activity, conflicts). Requirements are in `docs/PRD.md`. There are no testimonials, user counts or benchmarks; do not invent any.

## Product Principles

1. Data safety is visible: conflicts, trash, the delete guard and previews are first-class, not buried.
2. Quiet by default, clear when it needs you. Status is understood at a glance, and attention is requested only when action is required.
3. Plain words. No sync jargon in the interface.
4. Nothing happens without consent on first contact with real files: preview first, then Start.
5. Honest state. Never show "synced" when paused, offline or logged out.

## Accessibility & Inclusion

Real buttons, visible focus, labels on every input, and color never the only signal (always an icon or word as well). Must work at 480 px wide.
