---
version: 1
slug: "app-frontend-src-app-tsx"
primary_target: "app/frontend/src/App.tsx"
related_targets: ["app/frontend/src/style.css","app/frontend/src/Status.tsx"]
---

## Scope

Whole desktop app UI (Wails webview, React): Status, Activity, Conflicts, Trash, Settings, onboarding, dialogs, toasts. Mode: Operate. Replacement world for the old libadwaita look (Arkan, 2026-11-25: "too generic"; looks like any settings app, colour and type bland, status does not stand out; keep the calm tone). Arkan allowed: one bundled typeface family, a stronger brand colour, richer surface treatment.

## Constraints

Keep layout model, tabs, controls, copy and behaviour. Status tones (green/blue/amber/red) stay meaning-only and always paired with an icon or word. Light and dark both follow the system. 480 px works. Reduced motion honoured. Fonts are bundled locally (no CDN).

## Direction contract

THESIS: Sync is a ferry crossing between two terminals, This computer and iCloud Drive. Refuses the category default of a status pill on a settings card.

OWN-WORLD: Harbour-navy top rail (#13324a) with a ferry-yellow (#f2c230) mark, yellow only on the rail. Cool harbour-mist ground, white cards, 6 px corners, signage-plate chips with 4 px corners. Overpass for all text (transit-signage lettering), Overpass Mono for every figure: sizes, counts and times.

STORY: The visitor sees the two terminals and where the ferry is, and knows within one glance whether files are safe. They act only when the line shows a break.

FIRST VIEWPORT: Navy rail with the wordmark and tabs (active tab has a yellow underline). Route board card: THIS COMPUTER ●━━━━⛴━━━━● ICLOUD DRIVE. The line takes the status tone. Headline 20 px below the line, actions at the right. Folder timetable below: column heads FOLDER · SIZE · SYNC (no per-folder time exists in the API), even 52 px rows with mono figures right-aligned.

FORM: Ferry Timetable, position 1 on own list (chosen as pick), seed:f438cd29b41e0adf. Signature move: the ferry marker rides the route line at sync progress, docks at iCloud when up to date, stops at a red break when the delete guard holds, and the line goes dashed grey when offline or paused.

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance
